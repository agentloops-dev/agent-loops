package agentsd

import (
	"context"
	"encoding/json"
	"log"
	goruntime "runtime"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's loop for lanes (#5900, epic #5897). After the leads, a folder's run reads forge/next
// and starts a Software Engineer lane for the top ready issue that no epic and no standing epic
// takes: no parent, and no standing epic's query matches it (the standing epics' leads start
// those, #3659; two starters of one issue would race). It starts in the same room as a lead:
// the folder's helper limits and the machine's capacity; at most one lane a
// run; a ready child can run when its epic needs no lead (#5944). Only issues at or above the minimum priority run. An os: label requires that OS. The linux-ok label gives Linux preference.
// While the folder's main pause stands (the paused
// "main" row that autopilotLeads writes, #5902), it starts no lane and waits with "main red"; a
// stray child of an epic whose row is paused (over budget, or its lead keeps stopping) gets none
// (#8111).

// autopilotLanePersona is the persona of a lane (.agents/personas/software-engineer.md).
const autopilotLanePersona = "software-engineer"

// autopilotLanes is a run's part for lanes in one folder.
func (d *Daemon) autopilotLanes(ctx context.Context, folder string, mode wire.AutopilotMode) {
	d.autopilotRepair(folder)
	ranks := make(map[wire.LineageNode]int)
	next, err := d.forgeNextWithRanks(ctx, wire.ForgeNextRequest{Folder: folder}, ranks)
	if err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
		d.autopilotSetQuiet(folder, true, "forge/next could not be read")
		return
	}
	var cands []wire.ForgeNextRow
	for i := range next.Rows {
		r := &next.Rows[i]
		if !r.OnHold && autopilotAllows(mode, ranks[r.Item.Node]) {
			cands = append(cands, *r)
		}
	}
	if len(cands) == 0 {
		d.autopilotSetQuiet(folder, true, "")
		return
	}
	standing := d.autopilotStanding(ctx, folder)
	var top *wire.ForgeNextRow
	why := ""
	for _, r := range cands { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if r.Item.Parent == nil {
			if !slicesAny(standing, func(q wire.ForgeStanding) bool { return standingMatches(&q, r.Item) }) {
				top = &r
				break
			}
			continue
		}
		if epic, ok := d.autopilotStray(ctx, folder, &r.Item); ok {
			top, why = &r, "child of "+epic+", which has no lead"
			break
		}
	}
	if top == nil {
		d.autopilotSetQuiet(folder, true, "")
		return
	}
	// The recorded pause, not a fresh read of CI: it holds across a restart, as the leads read it.
	room := autopilotRoom{limit: d.autopilotLimitRefusal(folder) != "", capacity: d.capacityLevel(),
		mainRed: d.autopilotRowState(folder, autopilotMainRef) == wire.AutopilotRowStatePaused}
	if os, _ := laneOS(top.Item.Labels); os != "" && d.askControl.Load() != nil {
		// The destination makes the capacity decision for an OS-bound lane.
		room.capacity = wire.CapacityLevelOk
	}
	row := wire.AutopilotRow{Ref: top.Item.Node.Ref, Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateWaiting, Reason: room.wait()}
	if row.Reason != "" && why != "" {
		row.Reason += "; " + why
	}
	quiet := ""
	if row.Reason != "" {
		quiet = room.wait()
	} else {
		id, machine, err := d.autopilotStartLane(ctx, folder, top.Item)
		if err != nil {
			_, row.Reason = errMessage(err)
			row.Reason = "start failed: " + row.Reason
			quiet = row.Reason
		} else {
			row.State, row.Reason, row.Session = wire.AutopilotRowStateStarted, why, id
			if id != nil {
				d.autopilotRecordStart(folder, wire.AutopilotLogKindStartedLane, top.Item.Node.Ref, wire.AutopilotRowKindLane, *id, top.Place, machine)
			}
		}
	}
	if err := d.autopilotNote(folder, row); err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
	}
	d.autopilotSetQuiet(folder, true, quiet)
}

// autopilotStray says whether a ready child of an open epic gets a lane with no lead (#5944): the
// epic has no lead and does not need one, because the child is its only ready child and no other
// open child waits for it. An epic whose row is paused (over budget, or its lead keeps stopping)
// gets no lane (#8111). It returns the epic's ref.
func (d *Daemon) autopilotStray(ctx context.Context, folder string, child *wire.ForgeItem) (string, bool) {
	if child.Parent == nil || d.leadOf(wire.ForgeItem{Node: *child.Parent}) != nil ||
		d.autopilotRowState(folder, child.Parent.Ref) == wire.AutopilotRowStatePaused {
		return "", false
	}
	epic, children, standing, err := d.forgePlanRead(ctx, "autopilot", *child.Parent)
	if err != nil || standing != nil || epic.State != "open" || !hasLabel(&epic, "epic") || d.leadOf(epic) != nil {
		return "", false
	}
	if !strayOf(children, child.Node) {
		return "", false
	}
	return epic.Node.Ref, true
}

// strayOf is true when child is the epic's only ready open child and blocks no other open child.
func strayOf(children []planChild, child wire.LineageNode) bool {
	ready, found := 0, false
	for i := range children {
		c := &children[i]
		if c.item.State != "open" {
			continue
		}
		if c.item.Node == child {
			found = true
		}
		blocked := false
		for _, b := range c.blockedBy {
			if b.node == child && b.open {
				return false
			}
			blocked = blocked || b.open
		}
		if !blocked {
			ready++
		}
	}
	return found && ready == 1
}

func slicesAny[T any](s []T, f func(T) bool) bool {
	for _, x := range s {
		if f(x) {
			return true
		}
	}
	return false
}

// autopilotStanding is the queries of the folder's open standing epics. One whose body does not
// read takes nothing.
func (d *Daemon) autopilotStanding(ctx context.Context, folder string) []wire.ForgeStanding {
	page, err := d.forgeList(ctx, false, &wire.ForgeListRequest{Folder: &folder, State: new("open"), Label: new(standingLabel), Limit: new(int64(forgeListMost))})
	if err != nil {
		return nil
	}
	var out []wire.ForgeStanding
	for i := range page.Items {
		e := &page.Items[i]
		if !hasLabel(e, "epic") {
			continue
		}
		detail, err := d.forgeItem(ctx, e.Node.Kind, wire.ForgeItemRequest{Node: e.Node})
		if err != nil {
			continue
		}
		if q := standingOf(detail.Body); q.Error == nil {
			out = append(out, q)
		}
	}
	return out
}

// autopilotLaneLabel is the label a lane still gets besides its issue's number. The daemon
// never reads it: the Software Engineer persona says a session is a lane (#9857). #9848 drops it.
const autopilotLaneLabel = "lane"

// autopilotLaneRequest starts a lane on Auto in Approve for me. The lane gets the forge's
// prompt, the labels #<n> and lane, the issue's work ref and the Software Engineer persona,
// which says it is a lane (#9857). It moves into its own worktree.
func autopilotLaneRequest(folder string, issue *wire.ForgeItem, start *wire.ForgeStart) wire.StartRequest {
	prompt, labels := issue.Title, []string{autopilotLaneLabel}
	if _, n, ok := nodeOfRepo(issue.Node); ok {
		prompt = "#" + strconv.Itoa(n) + ": " + issue.Title
		labels = []string{"#" + strconv.Itoa(n), autopilotLaneLabel}
	}
	if start != nil && strings.TrimSpace(start.Prompt) != "" {
		prompt = start.Prompt
	}
	r := helperRequest(autoRuntimeID, folder, prompt, "", new("approve-for-me"), nil, labels)
	r.Persona = new(autopilotLanePersona)
	r.WorksOn = forgeWorkRefs(issue)
	return r
}

// autopilotStartLane starts the lane on the machine its issue calls for, else here.
func (d *Daemon) autopilotStartLane(ctx context.Context, folder string, issue wire.ForgeItem) (*wire.UUID, string, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	var start *wire.ForgeStart
	if detail, err := d.forgeItem(ctx, issue.Node.Kind, wire.ForgeItemRequest{Node: issue.Node}); err == nil {
		start = detail.Start
	}
	r := autopilotLaneRequest(folder, &issue, start)
	os, err := laneOS(issue.Labels)
	if err != nil {
		return nil, "", err
	}
	if os != "" {
		if d.askControl.Load() == nil {
			if err := d.checkLocalStartOS(os); err != nil {
				return nil, "", err
			}
		} else {
			machine, _, err := d.autoMachineIn(projectOfFolder(folder), "", r.RuntimeID, os)
			if err != nil {
				return nil, "", err
			}
			if !d.isLaneMachineHere(machine) {
				there, err := d.findProjectFolderOn(folder, "", machine)
				if err != nil {
					return nil, "", err
				}
				return d.startLaneThere(machine, there, &r)
			}
		}
	} else if machine, there, ok := d.autopilotMachineFor(folder, hasLabel(&issue, "linux-ok"), r.RuntimeID); ok {
		id, _, err := d.startLaneThere(machine, there, &r)
		if err == nil {
			return id, machine, nil
		}
		log.Printf("autopilot: %s: start on %s: %v", folder, machine, err)
	}
	id, err := d.startWithinLimits(folder, r)
	if err != nil {
		return nil, "", err
	}
	return &id, "", nil
}

// laneOS reads the single required OS from the issue. Conflicting labels stop its start.
func laneOS(labels []wire.ForgeLabel) (string, error) {
	var os string
	for _, label := range labels {
		value, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(label.Name)), "os:")
		if !ok {
			continue
		}
		required := wire.NormalOS(value)
		if required == "" {
			return "", Invalid("Use os:macos, os:linux or os:windows on this issue.")
		}
		if os != "" && os != required {
			return "", Invalid("Use one os: label on this issue.")
		}
		os = required
	}
	return os, nil
}

func (d *Daemon) isLaneMachineHere(machine string) bool {
	return strings.EqualFold(machine, d.ownName()) || strings.EqualFold(machine, d.serverName())
}

func (d *Daemon) startLaneThere(machine, folder string, r *wire.StartRequest) (*wire.UUID, string, error) {
	start := *r
	start.Cwd = store.PathURL(folder)
	out, err := d.askWorkspaces("", sessionOnMachine, wire.MachineSessionStart{Host: machine, Start: start})
	if err != nil {
		return nil, "", err
	}
	var id wire.UUID
	if err := json.Unmarshal(out, &id); err != nil || id == "" {
		return nil, "", Invalid("The control plane did not return the session ID from %s.", machine)
	}
	return &id, machine, nil
}

// autopilotMachineFor is the other machine a lane goes to, and the folder there: for a linux-ok
// issue, an online Linux machine with the project's one folder and room; else, when the project
// is on more than one machine, the one Auto picks, unless it is this one. ok is false for this machine.
func (d *Daemon) autopilotMachineFor(folder string, linux bool, runtimeID string) (machine, there string, ok bool) {
	project := projectOfFolder(folder)
	if project == "" || d.askControl.Load() == nil || (!linux && goruntime.GOOS == wire.OSDarwin) {
		return "", "", false
	}
	out, err := d.askWorkspaces("", projectFoldersMethod, wire.ProjectFoldersRequest{Project: project})
	if err != nil {
		return "", "", false
	}
	var listed wire.ProjectFolders
	if json.Unmarshal(out, &listed) != nil {
		return "", "", false
	}
	folders := map[string]string{}
	for _, m := range listed.Machines {
		if len(m.Folders) == 1 {
			folders[strings.ToLower(m.MachineName)] = m.Folders[0]
		}
	}
	pick := ""
	if linux {
		pick, _, _ = d.autoMachineIn(project, "", runtimeID, wire.OSLinux)
	}
	if pick == "" {
		if goruntime.GOOS == wire.OSDarwin {
			return "", "", false
		}
		if len(listed.Machines) > 1 {
			pick, _, _ = d.autoMachineIn(project, "", runtimeID, wire.OSDarwin)
		}
	}
	if pick == "" && len(listed.Machines) > 1 {
		if name, _, err := d.autoMachineIn(project, "", runtimeID, ""); err == nil {
			pick = name
		}
	}
	if pick == "" || d.isLaneMachineHere(pick) || folders[strings.ToLower(pick)] == "" {
		return "", "", false
	}
	return pick, folders[strings.ToLower(pick)], true
}
