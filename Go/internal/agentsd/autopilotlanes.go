package agentsd

import (
	"context"
	"encoding/json"
	"log"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's lanes (#5900, #10152). A folder's run reads forge/next and starts a Software
// Engineer lane for the top ready issue that has no session (forge/next leaves out an issue a
// session or an open PR takes), at or above the minimum priority and with any one of the folder's
// labels (none: every issue). It starts in the folder's helper limits and the machine's capacity,
// at most one lane a run. An issue's parent changes nothing: sub-issues are only a group in the
// forge. An os: label requires that OS; linux-ok prefers Linux. While the folder's main pause
// stands (#5902), it starts no lane and each issue waits with "main red". Each issue it passes
// gets one row in autopilot/status that says why it waits.

// autopilotLanePersona is the persona of a lane (.agents/personas/software-engineer.md).
const autopilotLanePersona = "software-engineer"

// autopilotLabelsOf is the folder's label filter: any one of them, none for every issue.
func autopilotLabelsOf(p *wire.Folder) []string {
	if p.Autopilot == nil {
		return nil
	}
	return p.Autopilot.Labels
}

// autopilotLabelled says the issue has one of labels, or labels is empty.
func autopilotLabelled(i *wire.ForgeItem, labels []string) bool {
	return len(labels) == 0 || slices.ContainsFunc(labels, func(l string) bool { return hasLabel(i, l) })
}

// autopilotLaneWhy is why an issue Autopilot may take waits, "" when it starts: it is on hold, it
// is under the minimum priority, a lane started or was tried this run, or the room's wait.
func autopilotLaneWhy(r *wire.ForgeNextRow, mode wire.AutopilotMode, rank int, tried bool, wait string) string {
	switch {
	case r.OnHold:
		return autopilotOnHold
	case !autopilotAllows(mode, rank):
		return "mode " + string(mode)
	case tried:
		return autopilotOneARun
	}
	return wait
}

// autopilotLanes is a run's part for lanes in one folder.
func (d *Daemon) autopilotLanes(ctx context.Context, folder string, mode wire.AutopilotMode, labels []string) {
	d.autopilotRepair(folder)
	ranks := make(map[wire.LineageNode]int)
	next, err := d.forgeNextWithRanks(ctx, wire.ForgeNextRequest{Folder: folder}, ranks)
	if err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
		d.autopilotSetQuiet(folder, "forge/next could not be read")
		return
	}
	var room *autopilotRoom
	tried, started := false, false
	quiet, failed := "", ""
	rows := make([]wire.AutopilotRow, 0, len(next.Rows))
	for i := range next.Rows {
		r := &next.Rows[i]
		if !autopilotLabelled(&r.Item, labels) {
			continue
		}
		if room == nil {
			// The recorded pause, not a fresh read of CI: it holds across a restart.
			room = &autopilotRoom{limit: d.autopilotLimitRefusal(folder) != "", capacity: d.capacityLevel(),
				mainRed: d.autopilotRowState(folder, autopilotMainRef) == wire.AutopilotRowStatePaused}
		}
		wait := room.wait()
		if os, _ := laneOS(r.Item.Labels); os != "" && d.askControl.Load() != nil {
			// The destination makes the capacity decision for an OS-bound lane.
			bound := *room
			bound.capacity = wire.CapacityLevelOk
			wait = bound.wait()
		}
		row := wire.AutopilotRow{Ref: r.Item.Node.Ref, Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateWaiting,
			Reason: autopilotLaneWhy(r, mode, ranks[r.Item.Node], tried, wait)}
		if row.Reason == "" {
			tried = true
			id, machine, err := d.autopilotStartLane(ctx, folder, r.Item)
			if err != nil {
				_, why := errMessage(err)
				row.Reason = "start failed: " + why
				failed = row.Reason
			} else {
				started = true
				row.State, row.Session = wire.AutopilotRowStateStarted, id
				if id != nil {
					d.autopilotRecordStart(folder, wire.AutopilotLogKindStartedLane, r.Item.Node.Ref, wire.AutopilotRowKindLane, *id, r.Place, machine)
				}
			}
		} else if quiet == "" && row.Reason != autopilotOneARun {
			quiet = row.Reason
		}
		rows = append(rows, row)
	}
	if err := d.autopilotNoteRun(folder, rows); err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
	}
	switch {
	case started:
		quiet = ""
	case failed != "":
		quiet = failed
	}
	d.autopilotSetQuiet(folder, quiet)
}

// autopilotLaneRequest starts a lane on Auto in Approve for me. The lane gets the forge's
// prompt, its issue's work ref and the Software Engineer persona, which says it is a lane
// (#9857). It moves into its own worktree.
func autopilotLaneRequest(folder string, issue *wire.ForgeItem, start *wire.ForgeStart) wire.StartRequest {
	prompt := issue.Title
	if _, n, ok := nodeOfRepo(issue.Node); ok {
		prompt = "#" + strconv.Itoa(n) + ": " + issue.Title
	}
	if start != nil && strings.TrimSpace(start.Prompt) != "" {
		prompt = start.Prompt
	}
	r := helperRequest(autoRuntimeID, folder, prompt, "", new("approve-for-me"), nil)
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
