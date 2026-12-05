package agentsd

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's loop for leads (#5899, epic #5897). While a folder's mode is on or high, the daemon
// reads forge/next with level epic and starts a lead for the top epic with no lead, as Start lead
// does (suggestionOf's form: the lead prompt, the labels #<n> and lead, no worktree), within the
// folder's helper limits, its open-PR limit and the machine's capacity. At most one lead starts a
// run. Each epic that waits says why in autopilot/status (autopilotNote).

var (
	// autopilotEvery is the longest between two runs; autopilotLeast the shortest.
	autopilotEvery = 10 * time.Minute
	autopilotLeast = time.Minute
)

// autopilotWakes are the events that start a run (forge changes are the poll's).
var autopilotWakes = map[string]bool{
	"forge.changed": true, "agent.ended": true, "machine.ok": true, "pr.merged": true, epicEstimateChanged: true,
}

// These are the Reason of a row that waits, in the words of AutopilotRow.reason.
const (
	autopilotLimitRunning = "limit running"
	autopilotLimitPRs     = "limit open-prs"
	autopilotOnHold       = "on hold"
	autopilotModeHigh     = "mode high"
	autopilotLeadStopping = "lead keeps stopping"
	autopilotMainRedWait  = "main red"
	autopilotLeadConflict = "lead to confirm"
)

// A lead of an open epic that stops or ends is replaced after autopilotStalledFor, at most
// autopilotMostRestarts times for an epic in autopilotRestartDay (#5901).
const (
	autopilotStalledFor   = 10 * time.Minute
	autopilotMostRestarts = 2
	autopilotRestartDay   = 24 * time.Hour
)

// startAutopilot runs the loop until the daemon stops: on an event of autopilotWakes and every
// autopilotEvery, never twice within autopilotLeast.
func (d *Daemon) startAutopilot() {
	d.autopilotKick = make(chan struct{}, 1)
	d.goLoop("autopilot", func(ctx context.Context) {
		tick := time.NewTicker(autopilotEvery)
		defer tick.Stop()
		last := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-d.autopilotKick:
			}
			if wait := autopilotLeast - time.Since(last); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			last = time.Now()
			d.autopilotRun(ctx)
		}
	})
}

// autopilotHear wakes the loop for an event of autopilotWakes.
func (d *Daemon) autopilotHear(e wire.Event) {
	if d.autopilotKick == nil || !autopilotWakes[e.Name] {
		return
	}
	select {
	case d.autopilotKick <- struct{}{}:
	default:
	}
}

// autopilotRun is one run: each folder whose mode is not off.
func (d *Daemon) autopilotRun(ctx context.Context) {
	for _, p := range d.Store.Folders() {
		mode := autopilotModeOf(p)
		if mode == wire.AutopilotModeOff || ctx.Err() != nil {
			continue
		}
		folder := store.FolderPath(p.Folder)
		d.autopilotBegin(folder)
		d.autopilotLeads(ctx, folder, mode)
		d.autopilotLanes(ctx, folder, mode)
		d.autopilotFinish(folder)
	}
}

// autopilotLeads is a run's part for leads in one folder.
func (d *Daemon) autopilotLeads(ctx context.Context, folder string, mode wire.AutopilotMode) {
	next, err := d.forgeNext(ctx, wire.ForgeNextRequest{Folder: folder, Level: new("epic")})
	if err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
		d.autopilotSetQuiet(folder, false, "forge/next could not be read")
		return
	}
	// Once the folder's scope has cut over (#8108), the leads are the target records', and
	// Autopilot leads only the issues it may: the old scheduler's work brought in at the
	// cutover, and the ones a person chose since. A label alone adds or takes none.
	targets, cut, err := d.autopilotTargets(folder, next.Rows)
	if err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
		d.autopilotSetQuiet(folder, false, "the project's leads could not be read")
		return
	}
	// A lead on another machine of the project leads its epic too (#8572): this machine reads
	// the other machines' sessions, and starts no lead while it cannot.
	elsewhere, heard := d.autopilotLeadsElsewhere(folder)
	if !heard {
		d.autopilotSetQuiet(folder, false, "the project's other machines could not be read")
		return
	}
	red := d.autopilotMainCheck(folder)
	ledger := d.autopilotLedger()
	var epics []autopilotEpic
	at := now()
	restarts := d.autopilotRestarts(folder, at)
	for _, r := range next.Rows {
		if e, ok := d.autopilotEpicFor(folder, r, targets, cut, ledger, restarts, at); ok {
			if l := leadElsewhereOf(r.Item, elsewhere); !e.led && l != nil {
				e.led, e.lead = true, l
			}
			epics = append(epics, e)
		}
	}
	room := autopilotRoom{limit: d.helperLimitRefusal(folder) != "", capacity: d.capacityLevel(), mainRed: red}
	// The open-PR count is read only when an epic could start.
	if !red && autopilotCanStart(epics, mode) {
		room.openPRs, room.prLimit = d.autopilotOpenPRs(ctx, folder)
	}
	plan := autopilotLeadPlan(epics, mode, room)
	started := false
	failed := ""
	for _, o := range plan {
		if o.over {
			d.autopilotPause(folder, o.epic.Node.Ref, wire.AutopilotRowKindLead, o.why, o.lead)
			continue
		}
		row := wire.AutopilotRow{Ref: o.epic.Node.Ref, Kind: wire.AutopilotRowKindLead, State: wire.AutopilotRowStateWaiting, Reason: o.why}
		if o.paused {
			autopilotPausedRow(&row, o.prev)
		}
		// The first time this epic is paused for a lead that keeps stopping. autopilotPause is
		// the other pause path, and it records its own line.
		pausing := o.paused && d.autopilotRowState(folder, o.epic.Node.Ref) != wire.AutopilotRowStatePaused
		if o.start {
			switch d.autopilotStartRow(folder, o, cut, at, &row) {
			case autopilotLedFirst:
				continue
			case autopilotLeadStarted:
				started = true
			default:
				failed = row.Reason
			}
		}
		d.autopilotNoteLead(folder, row, pausing)
	}
	// An epic that has a lead and is not over budget now is resumed.
	for _, e := range epics {
		if e.over == "" && e.led {
			d.autopilotResume(folder, e.row.Item.Node.Ref, wire.AutopilotRowKindLead, "back under its estimate")
		}
	}
	d.autopilotSetQuiet(folder, false, autopilotLeadQuiet(plan, started, failed, room))
}

// The outcomes of autopilotStartRow.
const (
	autopilotLeadStarted = iota
	autopilotStartFailed
	autopilotLedFirst
)

// autopilotStartRow starts the outcome's lead and writes the row: started, start failed, or
// led first by another start (Work, a lane lead, another machine), which leaves no row.
func (d *Daemon) autopilotStartRow(folder string, o autopilotOutcome, cut bool, at wire.Date, row *wire.AutopilotRow) int {
	// The restart is counted before the start (#8113): a crash between them then spends one
	// restart for nothing, and never lets the cap of autopilotMostRestarts be passed.
	if o.prev != "" {
		d.autopilotRestarted(folder, o.epic.Node.Ref, at, true)
	}
	id, fresh, err := d.autopilotStartLead(folder, o.epic, o.prev, cut)
	if (err != nil || !fresh) && o.prev != "" {
		d.autopilotRestarted(folder, o.epic.Node.Ref, at, false)
	}
	switch {
	case err != nil:
		_, row.Reason = errMessage(err)
		row.Reason = "start failed: " + row.Reason
		return autopilotStartFailed
	case !fresh:
		return autopilotLedFirst
	}
	row.State, row.Reason, row.Session = wire.AutopilotRowStateStarted, "", &id
	d.autopilotRecordStart(folder, wire.AutopilotLogKindStartedLead, o.epic.Node.Ref, wire.AutopilotRowKindLead, id, o.place, "")
	return autopilotLeadStarted
}

// autopilotEpicFor is the row's epic: before the cutover every epic of forge/next, after it
// only those whose target Autopilot may lead (#8108).
func (d *Daemon) autopilotEpicFor(folder string, r wire.ForgeNextRow, targets map[string]leadtargets.Lead, cut bool,
	ledger []wire.LineageCostNode, restarts map[string][]wire.Date, at wire.Date) (autopilotEpic, bool) {
	if !cut {
		return d.autopilotEpicOf(folder, r, ledger, restarts, at), true
	}
	rec, ok := targets[r.Item.Node.Ref]
	if !ok || !rec.Autopilot {
		return autopilotEpic{}, false
	}
	return d.autopilotTargetEpicOf(folder, r, rec, ledger, restarts, at), true
}

// autopilotStartLead starts the epic's lead: through its target after the cutover (fresh is
// false when another start led it first), as before until then.
func (d *Daemon) autopilotStartLead(folder string, epic wire.ForgeItem, before wire.UUID, cut bool) (id wire.UUID, fresh bool, err error) {
	if cut {
		return d.autopilotStartTarget(folder, epic, before)
	}
	id, err = d.startWithinLimits(folder, autopilotLeadRequest(folder, epic, before))
	return id, true, err
}

// autopilotPausedRow marks a row paused, with its last lead, so Next can open it beside Resume (#8278).
func autopilotPausedRow(row *wire.AutopilotRow, prev wire.UUID) {
	row.State = wire.AutopilotRowStatePaused
	if prev != "" {
		row.Session = &prev
	}
}

// autopilotNoteLead records a pause in the activity log after the status write succeeds.
func (d *Daemon) autopilotNoteLead(folder string, row wire.AutopilotRow, pausing bool) {
	if err := d.autopilotNote(folder, row); err != nil {
		log.Printf("autopilot: %s: %v", folder, err)
	} else if pausing {
		d.autopilotRecordPause(folder, row.Ref, row.Kind, row.Reason)
	}
}

// autopilotMainCheck pauses the folder when its main has been red too long (#5902), and resumes
// it when main is green; it says whether the folder is paused.
func (d *Daemon) autopilotMainCheck(folder string) bool {
	since, red := d.autopilotMainRed(folder)
	if red {
		d.autopilotPause(folder, autopilotMainRef, wire.AutopilotRowKindLead, autopilotMainWords(since), nil)
	} else {
		d.autopilotResume(folder, autopilotMainRef, wire.AutopilotRowKindLead, "main is green")
	}
	return red
}

// autopilotEpicOf is an epic of forge/next with its lead, its spend and its last lead (#5899,
// #5901, #5902). A lead that stopped or ended is archived, to be replaced, unless the epic is
// capped (the person looks) or over budget.
func (d *Daemon) autopilotEpicOf(folder string, r wire.ForgeNextRow, ledger []wire.LineageCostNode,
	restarts map[string][]wire.Date, at wire.Date) autopilotEpic {
	e := autopilotEpic{row: r}
	prev := d.autopilotLastLead(r.Item)
	lead := d.leadOf(r.Item)
	e.led, e.lead = lead != nil, lead
	e.over = autopilotOverBudget(ledger, r.Item.Node)
	if prev != nil {
		e.prev = prev.ID
		e.capped = len(restarts[r.Item.Node.Ref]) >= autopilotMostRestarts
		if e.led && !e.capped && e.over == "" && autopilotStalled(*prev, at) {
			if err := d.archiveBy(prev.ID, wire.AgentArchivedReasonByAgent); err != nil {
				log.Printf("autopilot: %s: lead %s not archived: %v", folder, prev.ID, err)
			} else {
				e.led = false
			}
		}
	}
	return e
}

// autopilotLeadsElsewhere is the leads not archived on the project's other machines, asked again
// when the last count is old (#8572). heard is false when the folder is in a project on a control
// plane that did not answer: who leads what there is not known. A machine that did not answer is
// left out, as in the helper limits: an offline machine must not hold Autopilot back.
func (d *Daemon) autopilotLeadsElsewhere(folder string) (leads []wire.ProjectSession, heard bool) {
	d.countProject(folder)
	c, ok := d.projectCountOf(folder)
	switch {
	case !ok:
		return nil, projectOfFolder(folder) == "" || d.askControl.Load() == nil
	case !c.counted:
		return nil, false
	}
	return c.leads, true
}

// leadElsewhereOf is the first of leads, another machine's, that leads epic: a work ref of it
// names the epic, or it has the epic's label #<n> beside lead, as Start lead gives (#8572).
func leadElsewhereOf(epic wire.ForgeItem, leads []wire.ProjectSession) *wire.ForgeLead {
	refs := forgeWorkRefs(epic)
	label := ""
	if _, n, ok := nodeOfRepo(epic.Node); ok {
		label = "#" + strconv.Itoa(n)
	}
	for _, s := range leads {
		a := s.Session
		named := label != "" && hasSessionLabel(&a, label)
		for _, w := range a.WorksOn {
			named = named || slices.ContainsFunc(refs, func(r wire.SessionRefInput) bool { return sameRefKey(r.Key, w.Ref.Key) })
		}
		if !named {
			continue
		}
		title := "Untitled"
		if a.Title != nil {
			title = *a.Title
		}
		title += " (on " + s.MachineName + ")"
		return &wire.ForgeLead{Session: a.ID, Title: &title, State: a.State}
	}
	return nil
}

// sameRefKey says two work refs name the same item; the forge's names are not case sensitive.
func sameRefKey(a, b wire.SessionRefKey) bool {
	return strings.EqualFold(a.Provider, b.Provider) && strings.EqualFold(a.Instance, b.Instance) &&
		strings.EqualFold(a.ScopeKind, b.ScopeKind) && strings.EqualFold(a.ScopeID, b.ScopeID) &&
		strings.EqualFold(a.ItemKind, b.ItemKind) && strings.EqualFold(a.ItemID, b.ItemID)
}

// autopilotLeadRequest is Start lead's request for an epic: Auto runtime, the lead prompt, the
// labels #<n> and lead, no worktree. The session's priority follows its issue's (#5846). A lead
// that replaces one (before is its id) is told to read the last summary of the one before.
func autopilotLeadRequest(folder string, epic wire.ForgeItem, before wire.UUID) wire.StartRequest {
	s := leadStartOf(epic)
	if before != "" {
		s.Prompt += "\n\nA lead of this epic stopped before you: session " + string(before) +
			". Read its last summary with read_session first, then carry on its plan."
	}
	r := helperRequest(autoRuntimeID, folder, s.Prompt, "", nil, nil, s.Labels)
	r.WorksOn = s.WorksOn
	return r
}

// autopilotOpenPRs is the folder's open pull requests and its limit: the folder's most sessions
// not archived (helpers.mostNotArchived), which the open PRs of its lanes follow. -1 for a count
// that could not be read, which holds nothing back: the helper limits still hold.
func (d *Daemon) autopilotOpenPRs(ctx context.Context, folder string) (open, limit int) {
	_, limit64, _ := d.helperLimitsIn(folder)
	limit = int(limit64)
	list, err := d.forgeList(ctx, true, wire.ForgeListRequest{Folder: &folder, State: new("open"), Limit: new(int64(forgeListMost))})
	if err != nil {
		return -1, limit
	}
	for _, i := range list.Items {
		if i.Draft == nil || !*i.Draft {
			open++
		}
	}
	return open, limit
}

// autopilotEpic is an open epic of forge/next with what the plan needs of it.
type autopilotEpic struct {
	row  wire.ForgeNextRow
	led  bool
	lead *wire.ForgeLead
	// over is why the epic is paused for its spend, "" when it is not (#5902).
	over string
	// conflict: two sessions claim the epic's target; a person confirms one (#8108).
	conflict bool
	prev     wire.UUID // the newest lead the epic had, in any state ("" for none)
	capped   bool      // it has been restarted autopilotMostRestarts times in a day
}

// autopilotRoom is what the folder and the machine allow.
type autopilotRoom struct {
	limit    bool // the helper limits have no place for a lane
	openPRs  int
	prLimit  int
	capacity wire.CapacityLevel
	mainRed  bool // main has been red for too long (#5902)
}

// wait is why the room has no place for a start: main's pause, the helper limits, the open-PR
// limit or the machine's capacity; "" when it has one.
func (r autopilotRoom) wait() string {
	switch {
	case r.mainRed:
		return autopilotMainRedWait
	case r.limit:
		return autopilotLimitRunning
	case r.prLimit > 0 && r.openPRs >= r.prLimit:
		return autopilotLimitPRs
	case r.capacity == wire.CapacityLevelNear:
		return "capacity near"
	case r.capacity == wire.CapacityLevelFull:
		return "capacity full"
	}
	return ""
}

// autopilotOutcome is what a run does for one epic: start it, or wait with a reason.
type autopilotOutcome struct {
	epic   wire.ForgeItem
	start  bool
	paused bool
	why    string
	prev   wire.UUID
	// over: the epic is over budget (#5902); lead is its lead, which is told.
	over bool
	lead *wire.ForgeLead
	// place is its place in forge/next, 1 at the top (#8185).
	place int64
}

func isHigh(i wire.ForgeItem) bool {
	return strings.EqualFold(strings.TrimSpace(deref(i.Priority)), "high")
}

// autopilotCanStart is whether some epic could start before the limits are looked at.
func autopilotCanStart(epics []autopilotEpic, mode wire.AutopilotMode) bool {
	for _, e := range epics {
		if !e.led && e.over == "" && !e.row.OnHold && (mode != wire.AutopilotModeHigh || isHigh(e.row.Item)) {
			return true
		}
	}
	return false
}

// autopilotLeadPlan is one run's outcome for each epic with no lead, in
// the order of forge/next: the first that may start does, when the room allows; every other
// waits with its reason. An epic with a lead has no row.
func autopilotLeadPlan(epics []autopilotEpic, mode wire.AutopilotMode, room autopilotRoom) []autopilotOutcome {
	var out []autopilotOutcome
	started := false
	for _, e := range epics {
		if e.over != "" {
			out = append(out, autopilotOutcome{epic: e.row.Item, over: true, why: e.over, lead: e.lead, place: e.row.Place})
			continue
		}
		if e.led && !e.conflict {
			continue
		}
		o := autopilotOutcome{epic: e.row.Item, prev: e.prev, place: e.row.Place}
		switch {
		case room.mainRed:
			o.why = autopilotMainRedWait
		case e.conflict:
			o.why = autopilotLeadConflict
		case e.prev != "" && e.capped && !e.row.OnHold:
			o.why, o.paused = autopilotLeadStopping, true
		case e.row.OnHold:
			o.why = autopilotOnHold
		case mode == wire.AutopilotModeHigh && !isHigh(e.row.Item):
			o.why = autopilotModeHigh
		case started:
			o.why = "one lead a run"
		case room.wait() != "":
			o.why = room.wait()
		default:
			o.start, started = true, true
		}
		out = append(out, o)
	}
	return out
}

// autopilotLastLead is the newest lead session the epic had, archived or not.
func (d *Daemon) autopilotLastLead(epic wire.ForgeItem) *wire.Agent {
	var best *wire.Agent
	for _, a := range d.epicLeads(epic, true) {
		if best == nil || a.CreatedAt > best.CreatedAt {
			best = a
		}
	}
	return best
}

// autopilotStalled is whether a lead that is not archived has stopped or ended for
// autopilotStalledFor. One a person stopped (EndedReasonCancelled) is not: the person meant it.
func autopilotStalled(a wire.Agent, at wire.Date) bool {
	switch a.State {
	case wire.AgentStateStopped:
		if a.EndedReason != nil && *a.EndedReason == wire.EndedReasonCancelled {
			return false
		}
	case wire.AgentStateFinished:
	default:
		return false
	}
	return float64(at-a.LastActivityAt) >= autopilotStalledFor.Seconds()
}

// autopilotRestarts is, for each epic of the folder, when Autopilot started a lead again within
// the last autopilotRestartDay.
func (d *Daemon) autopilotRestarts(folder string, at wire.Date) map[string][]wire.Date {
	out := map[string][]wire.Date{}
	m, err := d.autopilotFile.Read()
	if err != nil {
		return out
	}
	for ref, ts := range m[folder].Restarts {
		for _, t := range ts {
			if float64(at-t) < autopilotRestartDay.Seconds() {
				out[ref] = append(out[ref], t)
			}
		}
	}
	return out
}

// autopilotRestarted keeps one restart of an epic's lead at at (keep), or takes it back when
// the start failed (!keep), and drops those older than a day.
func (d *Daemon) autopilotRestarted(folder, ref string, at wire.Date, keep bool) {
	err := d.autopilotFile.Update(func(m map[string]autopilotRecord) error {
		e := m[folder]
		kept := map[string][]wire.Date{}
		for r, ts := range e.Restarts {
			for _, t := range ts {
				if float64(at-t) < autopilotRestartDay.Seconds() {
					kept[r] = append(kept[r], t)
				}
			}
		}
		if keep {
			kept[ref] = append(kept[ref], at)
		} else if i := slices.Index(kept[ref], at); i >= 0 {
			kept[ref] = slices.Delete(kept[ref], i, i+1)
		}
		e.Restarts = kept
		if e.Updated == 0 {
			e.Updated = at
		}
		m[folder] = e
		return nil
	})
	if err != nil {
		log.Printf("autopilot: %s: restart not kept: %v", folder, err)
	}
}

// autopilotRepair writes the started row of each live lane that Autopilot started and whose row
// says nothing of it (#8113, the model's RepairRow). startFor saves the session before
// autopilotNote writes the row: a crash between them leaves the lane running with no started row
// and no autopilot.started event, and no later run picks its issue again, because the session
// takes it. The note raises the event once, as the row was not started.
func (d *Daemon) autopilotRepair(folder string) {
	m, err := d.autopilotFile.Read()
	if err != nil {
		return
	}
	noted := map[string]bool{}
	for _, r := range m[folder].Rows {
		if r.State == wire.AutopilotRowStateStarted && r.Session != nil {
			noted[string(*r.Session)] = true
		}
	}
	for _, a := range d.Store.LiveAgentsIn(folder) {
		if !isAutopilotLane(&a) || noted[string(a.ID)] {
			continue
		}
		ref := autopilotLaneRef(&a)
		if ref == "" {
			continue
		}
		id := a.ID
		row := wire.AutopilotRow{Ref: ref, Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateStarted, Session: &id}
		if err := d.autopilotNote(folder, row); err != nil {
			log.Printf("autopilot: %s: %v", folder, err)
			continue
		}
		d.autopilotRecordRepair(folder, ref, id)
	}
}

// autopilotLaneRef is the ref of the issue a lane works on, as its row names it; "" for none.
func autopilotLaneRef(a *wire.Agent) string {
	for _, ref := range a.WorksOn {
		if ref.Ref.Key.ItemKind == "issue" {
			return refNode(ref.Ref).Ref
		}
	}
	return ""
}
