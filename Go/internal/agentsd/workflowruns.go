package agentsd

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Running workflows, as DaemonCore+Workflows fires them on the Swift host: on the clock
// (every 15 seconds, a schedule due since the last tick), on an event that matches a
// trigger, or by hand with Run now. Each fire is weighed first (archived, off, unreadable,
// waiting for approval, a cooldown, a run still going, a chain too deep) and either starts
// a run or is recorded as a refusal, with workflow.ran or workflow.refused on the log and
// what came of it on the event that caused it. A run ends with its agent's turn.

const (
	workflowTick       = 15 * time.Second
	workflowAway       = 120 * time.Second
	workflowChainLimit = 3
	workflowQueueLimit = 10
	workflowRunsKept   = 7 * 24 * time.Hour
)

type fireRequest struct {
	folder, id      string
	trigger         wire.WorkflowTrigger
	byHand          bool
	byAgent         *wire.UUID // the agent whose manage_workflows run this is (#1562)
	dueAt           *time.Time // the schedule's run this is (#1562)
	triggeringAgent *wire.UUID
	depth           int64
	causingEvent    *int64
	fromQueue       bool
	event           *wire.Event // the event that fired it, for a bot's claim (#1761)
	fromControl     bool        // sent by the control plane, which took it once (#2011)
	projectRun      *projectRunStart
	burst           string // what a debounce held, said in the prompt (#4730)
}

// refusalWords is WorkflowRefusal.message.
func refusalWords(r *wire.WorkflowRefusal) string {
	switch {
	case r.ChainTooDeep != nil:
		return fmt.Sprintf("this chain is already %d deep", r.ChainTooDeep.Depth)
	case r.RunInFlight != nil:
		return "a run is still going"
	case r.Queued != nil:
		return "a run is still going, and it runs when that ends"
	case r.QueueFull != nil:
		return fmt.Sprintf("%d triggers are already queued for it", r.QueueFull.Limit)
	case r.Archived != nil:
		return "it is archived"
	case r.Disabled != nil:
		return "it is turned off"
	case r.OverLimit != nil:
		n := int64(0)
		if r.OverLimit.Allowed != nil {
			n = *r.OverLimit.Allowed
		}
		return fmt.Sprintf("%d workflows are already running in this folder", n)
	case r.Unreadable != nil:
		return r.Unreadable.Value
	case r.TriggerNotSupported != nil:
		return "\"" + r.TriggerNotSupported.Name + "\" is not something this version can watch for"
	case r.AgentUnavailable != nil:
		return "the agent it would have resumed is gone"
	case r.NoTriggeringAgent != nil:
		return "nothing triggered it, so there was no agent to resume"
	case r.MissedWhileClosed != nil:
		return "the app was closed"
	case r.FolderGone != nil:
		return "the folder is not there"
	case r.DayLimitReached != nil:
		return "the day's spending limit has been reached"
	case r.SettingRefused != nil:
		return r.SettingRefused.Detail
	case r.AwaitingApproval != nil:
		return "it is waiting for your OK"
	case r.DeniedHere != nil:
		return "it is denied on this machine"
	case r.CoolingDown != nil:
		if r.CoolingDown.Until != nil {
			return "it is cooling down until " + clock(*r.CoolingDown.Until) + ", and runs once then"
		}
		return "a run is still going, and it runs once more when that ends"
	case r.OutsideHours != nil:
		if r.OutsideHours.Until != nil {
			return "it is outside its hours until " + clock(*r.OutsideHours.Until) + ", and runs once then"
		}
		return "it is outside its hours, and its hours name no day"
	}
	return ""
}

// refusalCode is WorkflowRefusal.code, the reason workflow.refused carries.
func refusalCode(r *wire.WorkflowRefusal) string {
	for code, set := range map[string]bool{"chain_too_deep": r.ChainTooDeep != nil, "run_in_flight": r.RunInFlight != nil,
		"queued": r.Queued != nil, "queue_full": r.QueueFull != nil, "archived": r.Archived != nil, "disabled": r.Disabled != nil,
		"over_limit": r.OverLimit != nil, "unreadable": r.Unreadable != nil, "trigger_not_supported": r.TriggerNotSupported != nil,
		"agent_unavailable": r.AgentUnavailable != nil, "no_triggering_agent": r.NoTriggeringAgent != nil,
		"missed_while_closed": r.MissedWhileClosed != nil, "folder_gone": r.FolderGone != nil, "day_limit_reached": r.DayLimitReached != nil,
		"setting_refused": r.SettingRefused != nil, "awaiting_approval": r.AwaitingApproval != nil, "denied_here": r.DeniedHere != nil,
		"cooling_down": r.CoolingDown != nil, "outside_hours": r.OutsideHours != nil} {
		if set {
			return code
		}
	}
	return "unreadable"
}

func sameReason(a, b wire.WorkflowRefusal) bool { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if refusalCode(&a) != refusalCode(&b) {
		return false
	}
	switch {
	case a.OverLimit != nil:
		return a.OverLimit.Value == b.OverLimit.Value
	case a.SettingRefused != nil:
		return a.SettingRefused.Setting == b.SettingRefused.Setting
	}
	return true
}

func workflowKey(folder, id string) string { return folder + "/" + id }

const (
	diskLowEvent         = "machine.disk_low"
	diskRecoveryWorkflow = "free-disk-space"
)

// The disk monitor persists the volume's threshold before it calls this path.
// A reported machine event cannot start this recovery workflow.
func (d *Daemon) fireDiskRecovery(event *wire.Event) {
	d.workflowMu.Lock()
	if d.workflowFiles == nil {
		d.scanLocked()
	}
	var fires []fireRequest
	for _, folder := range d.workflowEventFoldersLocked(event) {
		file := d.workflowFiles[folder][diskRecoveryWorkflow]
		if file == nil || file.scope == "user" || file.wf.Problem != nil || !d.runsHere(&file.wf) {
			continue
		}
		if fire, ok := d.workflowFireForEventLocked(folder, diskRecoveryWorkflow, file, *event, nil, true); ok {
			fires = append(fires, fire)
		}
	}
	d.workflowMu.Unlock()
	for i := range fires {
		req := &fires[i]
		d.goAfterTurn("local disk recovery", func() { d.fire(req) })
	}
}

// fireWorkflows is fireWorkflows(for:): every workflow with a trigger this event matches,
// never on news of itself or of its own agents.
func (d *Daemon) fireWorkflows(e wire.Event) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if d.ctx.Err() != nil {
		return
	}
	var fires, sends []fireRequest
	var ends []broadcastEnd
	d.workflowMu.Lock()
	if d.workflowFiles == nil {
		d.scanLocked()
	}
	folders := d.workflowEventFoldersLocked(&e)
	var triggering *wire.UUID
	if a := e.Details["agent"]; a != "" {
		id := wire.UUID(a)
		triggering = &id
	}
	for _, folder := range folders {
		var ids []string
		for id := range d.workflowFiles[folder] {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			f := d.workflowFiles[folder][id]
			w := f.wf
			if w.Problem != nil || isArchived(&w) {
				continue
			}
			if !d.runsHere(&w) {
				// A bot's workflow heard here (#2027): a server's event its triggers match goes
				// to the control plane, which runs it on one of the bot's machines. Nothing of
				// it runs here.
				if fr, ok := d.heardForBotLocked(folder, id, f, &e); ok {
					sends = append(sends, fr)
				}
				continue
			}
			// An until: event ends the broadcasts it is about (#6955).
			if end, ok := broadcastEndForEventLocked(folder, id, &w, &e); ok {
				ends = append(ends, end)
			}
			if fr, ok := d.workflowFireForEventLocked(folder, id, f, e, triggering, false); ok {
				fires = append(fires, fr)
			}
		}
	}
	d.workflowMu.Unlock()
	for i := range ends {
		end := &ends[i]
		d.endBroadcastsForEvent(*end)
	}
	for _, f := range fires { //nolint:gocritic // rangeValCopy: a goroutine in the body keeps its own copy
		f := f
		d.goAfterTurn("workflow fire", func() { d.fire(&f) })
	}
	for _, f := range sends { //nolint:gocritic // rangeValCopy: a goroutine in the body keeps its own copy
		f := f
		d.goJob("workflow event sent", func() { d.sendOthers(&f) })
	}
}

// workflowEventFoldersLocked is the folders whose workflows hear e: its own folder, else
// every folder with workflows, in order.
func (d *Daemon) workflowEventFoldersLocked(e *wire.Event) []string {
	if e.Scope.Folder != nil {
		return []string{store.FolderPath(e.Scope.Folder.Value)}
	}
	var folders []string
	for f := range d.workflowFiles {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	return folders
}

// workflowFireForEventLocked is the fire of the first trigger of w that e matches. ok is
// false when none matches, when e is news of the workflow or of its own agents, or when
// a burst holds the fire for later.
func (d *Daemon) workflowFireForEventLocked(folder, id string, file *workflowFile, e wire.Event, triggering *wire.UUID, diskCrossing bool) (fireRequest, bool) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if !diskCrossing && id == diskRecoveryWorkflow && file.scope != "user" && e.Name == diskLowEvent {
		return fireRequest{}, false
	}
	w := &file.wf
	if strings.HasPrefix(e.Name, "workflow.") && e.Details["workflow"] == id {
		return fireRequest{}, false
	}
	if strings.HasPrefix(e.Name, "agent.") && triggering != nil && d.isOwnAgentLocked(*triggering, folder, w) {
		return fireRequest{}, false
	}
	for _, t := range w.Triggers {
		if !triggerMatches(t, &e) {
			continue
		}
		pos := e.Position
		ev := e
		fr := fireRequest{folder: folder, id: id, trigger: t, triggeringAgent: triggering, depth: e.ChainDepth,
			causingEvent: &pos, event: &ev}
		// A burst on one subject and type is held, and runs it once (#4730).
		if hold := triggerDebounce(t); hold > 0 && d.holdBurst("workflow:"+folder+"\n"+id, hold, e, func(last wire.Event, n int) {
			pos := last.Position
			fr.causingEvent, fr.event, fr.burst = &pos, &last, burstWords(n, hold)
			d.goAfterTurn("workflow fire", func() { d.fire(&fr) })
		}) {
			return fireRequest{}, false
		}
		return fr, true
	}
	return fireRequest{}, false
}

// isOwnAgentLocked is isOwnAgent: the agent a run of this workflow started, or one that
// agent started.
func (d *Daemon) isOwnAgentLocked(agent wire.UUID, folder string, w *wire.Workflow) bool {
	for _, r := range d.recordsLocked().Runs {
		if store.FolderPath(r.Folder) == folder && r.WorkflowID == w.WorkflowID && r.AgentID != nil && *r.AgentID == agent {
			return true
		}
	}
	a := d.Store.Agent(agent)
	for seen := map[wire.UUID]bool{}; a != nil && !seen[a.ID]; {
		seen[a.ID] = true
		if a.StartedByWorkflow != nil && *a.StartedByWorkflow == w.WorkflowID && folderPath(a) == folder && w.Mode != wire.WorkflowModeTriggering {
			return true
		}
		if a.StartedByAgent == nil {
			return false
		}
		a = d.Store.Agent(*a.StartedByAgent)
	}
	return false
}

// refusalLocked is refusalIfBlocked, in its order.
func (d *Daemon) refusalLocked(fr fireRequest, f *workflowFile) *wire.WorkflowRefusal { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	w := f.wf
	st := d.stateLocked(fr.folder, fr.id, false)
	running := d.runningLocked(fr.folder, fr.id)
	if fr.byHand && fr.byAgent == nil && w.Settings.RuntimeID != nil {
		running = d.runOnRuntimeLocked(fr.folder, fr.id, *w.Settings.RuntimeID)
	}
	queued := 0
	if st != nil {
		queued = len(st.QueuedFires)
	}
	if x := d.refusalOfStateLocked(&fr, f); x != nil {
		return x
	}
	if x := d.refusalOfLimitsLocked(&fr, w, st); x != nil {
		return x
	}
	if x := refusalOfBusy(&fr, &w, st, running, queued); x != nil {
		return x
	}
	return d.refusalOfTriggerLocked(&fr, &w)
}

// workflowRefusalSet is a new refusal that set fills.
func workflowRefusalSet(set func(*wire.WorkflowRefusal)) *wire.WorkflowRefusal {
	var x wire.WorkflowRefusal
	set(&x)
	return &x
}

// refusalOfStateLocked is the refusal for the workflow's approval, its archived or off
// state, an unreadable file or a folder that is gone.
func (d *Daemon) refusalOfStateLocked(fr *fireRequest, f *workflowFile) *wire.WorkflowRefusal {
	r := workflowRefusalSet
	w := f.wf
	if f.scope == "user" && slices.Contains(retiredReadyMade, fr.id) {
		return r(func(x *wire.WorkflowRefusal) { x.Disabled = &struct{}{} })
	}
	exempt := isArchived(&w) || (!fr.byHand && isOff(&w))
	if !exempt {
		awaiting, denied := d.approvalOf(fr.folder, fr.id, f)
		if awaiting != nil {
			return r(func(x *wire.WorkflowRefusal) { x.AwaitingApproval = &struct{}{} })
		}
		if denied != nil {
			return r(func(x *wire.WorkflowRefusal) { x.DeniedHere = &struct{}{} })
		}
	}
	switch {
	case isArchived(&w):
		return r(func(x *wire.WorkflowRefusal) { x.Archived = &struct{}{} })
	case !fr.byHand && isOff(&w):
		return r(func(x *wire.WorkflowRefusal) { x.Disabled = &struct{}{} })
	case w.Problem != nil && w.Problem.Unreadable != nil:
		v := w.Problem.Unreadable.Value
		return r(func(x *wire.WorkflowRefusal) { x.Unreadable = &wire.WorkflowRefusalUnreadable{Value: v} })
	case !isDir(fr.folder):
		return r(func(x *wire.WorkflowRefusal) { x.FolderGone = &struct{}{} })
	}
	return nil
}

// refusalOfLimitsLocked is the refusal for a workflow over its limit, or outside its hours.
func (d *Daemon) refusalOfLimitsLocked(fr *fireRequest, w wire.Workflow, st *workflowState) *wire.WorkflowRefusal { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	r := workflowRefusalSet
	if l, ok := d.ceilingsLocked()[workflowKey(fr.folder, fr.id)]; ok {
		n := d.workflowTotal()
		return r(func(x *wire.WorkflowRefusal) { x.OverLimit = &wire.WorkflowRefusalOverLimit{Value: l, Allowed: &n} })
	}
	// Outside its hours (#4818), a fire is held for when they open; Run now always runs.
	if !fr.byHand {
		if win := d.windowLocked(&w); !win.open(time.Now()) {
			var until *wire.Date
			if at, ok := d.heldStartLocked(&w, st, win, time.Now()); ok {
				u := wire.DateOf(at)
				until = &u
			}
			return r(func(x *wire.WorkflowRefusal) { x.OutsideHours = &wire.WorkflowRefusalOutsideHours{Until: until} })
		}
	}
	return nil
}

// refusalOfBusy is the refusal for a workflow that cools down, has a run in flight, has
// fires queued, or is too deep in a chain.
func refusalOfBusy(fr *fireRequest, w *wire.Workflow, st *workflowState, running bool, queued int) *wire.WorkflowRefusal {
	r := workflowRefusalSet
	if w.Cooldown != nil && !fr.byHand {
		if fr.depth > workflowChainLimit {
			return r(func(x *wire.WorkflowRefusal) {
				x.ChainTooDeep = &wire.WorkflowRefusalChainTooDeep{Depth: workflowChainLimit}
			})
		}
		if st != nil && st.LastFiredAt != nil {
			if until := st.LastFiredAt.Time().Add(time.Duration(*w.Cooldown * float64(time.Second))); until.After(time.Now()) {
				u := wire.DateOf(until)
				return r(func(x *wire.WorkflowRefusal) { x.CoolingDown = &wire.WorkflowRefusalCoolingDown{Until: &u} })
			}
		}
		if running {
			return r(func(x *wire.WorkflowRefusal) { x.CoolingDown = &wire.WorkflowRefusalCoolingDown{} })
		}
	}
	if running || (queued > 0 && !fr.byHand && !fr.fromQueue) {
		switch {
		case fr.byHand:
			return r(func(x *wire.WorkflowRefusal) { x.RunInFlight = &struct{}{} })
		case fr.depth > workflowChainLimit:
			return r(func(x *wire.WorkflowRefusal) {
				x.ChainTooDeep = &wire.WorkflowRefusalChainTooDeep{Depth: workflowChainLimit}
			})
		case queued >= workflowQueueLimit:
			return r(func(x *wire.WorkflowRefusal) { x.QueueFull = &wire.WorkflowRefusalQueueFull{Limit: workflowQueueLimit} })
		}
		return r(func(x *wire.WorkflowRefusal) { x.Queued = &struct{}{} })
	}
	if fr.depth > workflowChainLimit {
		return r(func(x *wire.WorkflowRefusal) {
			x.ChainTooDeep = &wire.WorkflowRefusalChainTooDeep{Depth: workflowChainLimit}
		})
	}
	return nil
}

// refusalOfTriggerLocked is the refusal for a trigger or mode the workflow cannot run, or
// a triggering agent that is not there.
func (d *Daemon) refusalOfTriggerLocked(fr *fireRequest, w *wire.Workflow) *wire.WorkflowRefusal {
	r := workflowRefusalSet
	if w.Problem != nil {
		name := triggerName(fr.trigger)
		if w.Problem.TriggerNotSupported != nil {
			name = w.Problem.TriggerNotSupported.Value
		} else if w.Problem.UnsupportedMode != nil {
			name = w.Problem.UnsupportedMode.Value
		}
		return r(func(x *wire.WorkflowRefusal) {
			x.TriggerNotSupported = &wire.WorkflowRefusalTriggerNotSupported{Name: name}
		})
	}
	if w.Mode == wire.WorkflowModeTriggering {
		if fr.triggeringAgent == nil {
			return r(func(x *wire.WorkflowRefusal) { x.NoTriggeringAgent = &struct{}{} })
		}
		if a := d.Store.Agent(*fr.triggeringAgent); a == nil || a.State == wire.AgentStateArchived {
			return r(func(x *wire.WorkflowRefusal) { x.AgentUnavailable = &struct{}{} })
		}
	}
	return nil
}

// runOnRuntimeLocked protects a Run now on the selected runtime. An unattached run
// still blocks it: its agent may be starting, and its runtime is not known yet.
func (d *Daemon) runOnRuntimeLocked(folder, id, runtimeID string) bool {
	for _, run := range d.recordsLocked().Runs {
		if store.FolderPath(run.Folder) != folder || run.WorkflowID != id {
			continue
		}
		if run.AgentID == nil {
			return true
		}
		if a := d.Store.Agent(*run.AgentID); a == nil || a.RuntimeID == runtimeID {
			return true
		}
	}
	return false
}

// fire is DaemonCore.fire: weighed, then a run or a refusal recorded.
func (d *Daemon) fire(fr *fireRequest) {
	d.workflowMu.Lock()
	f := d.fileLocked(fr.folder, fr.id)
	if f == nil || !d.runsHere(&f.wf) ||
		fr.projectRun != nil && (f.scope == "user" || f.digest != fr.projectRun.Version ||
			projectOfFolder(fr.folder) != fr.projectRun.Scope.ProjectId || isLabelled(&f.wf)) {
		d.workflowMu.Unlock()
		return
	}
	// A suspended person's workflows are paused (#1002, FR-018), and so are a machine's that
	// must join its control plane and has not (#998, FR-028): a trigger is let go, not kept,
	// so nothing runs by itself when that ends.
	if d.suspension() != nil || d.pinRefusal() != nil {
		d.workflowMu.Unlock()
		return
	}
	// So are a host's that its control plane forgot, or that does not know yet (#4985).
	if d.notAMember() || d.membershipUnknown() {
		d.workflowMu.Unlock()
		return
	}
	// A bot's machine at the bot's spend cap starts no work (#1761, FR-033), and a runs-on:
	// workflow runs once per trigger across the bot's machines (FR-034), by the trigger's
	// scope (#2011, FR-035).
	if d.isBot() && !fr.fromQueue {
		w := f.wf
		d.workflowMu.Unlock()
		if _, capped := d.capped(time.Now()); capped {
			d.recordOutcome(fr, w.Name, wire.WorkflowOutcome{Refused: &wire.WorkflowOutcomeRefused{
				Value: wire.WorkflowRefusal{DayLimitReached: &struct{}{}}, At: now()}}, nil)
			return
		}
		if d.claimsRuns(&w) && !fr.byHand && !fr.fromControl && !d.teamFire(*fr, w) {
			return
		}
		d.workflowMu.Lock()
		if f = d.fileLocked(fr.folder, fr.id); f == nil {
			d.workflowMu.Unlock()
			return
		}
	}
	if fr.byHand && fr.byAgent == nil {
		// An agent can end before fire attaches its ID to the run. Only a person's
		// next Run now clears the orphan; an agent still starting or working keeps
		// the usual duplicate-run protection.
		d.clearStoppedRunLocked(fr.folder, fr.id)
	}
	if refused := d.refusalLocked(*fr, f); refused != nil {
		if fr.projectRun == nil {
			d.holdRefusedFireLocked(fr, refused)
		}
		name := f.wf.Name
		d.workflowMu.Unlock()
		d.recordOutcome(fr, name, wire.WorkflowOutcome{Refused: &wire.WorkflowOutcomeRefused{Value: *refused, At: now()}}, nil)
		return
	}
	if isLabelled(&f.wf) {
		// A labelled workflow starts no agent: it sends its words to the sessions (#6954).
		w := f.wf
		d.workflowMu.Unlock()
		d.fireBroadcast(*fr, w)
		return
	}
	run := workflowRun{ID: store.NewUUID(), WorkflowID: fr.id, Folder: store.FolderURL(fr.folder), Trigger: fr.trigger,
		TriggeringAgentID: fr.triggeringAgent, Depth: fr.depth, StartedAt: now()}
	if fr.projectRun != nil {
		run.ID = fr.projectRun.LocalID
	}
	rec := d.recordsLocked()
	rec.Runs = append(rec.Runs, run)
	if d.workflowStarting == nil {
		d.workflowStarting = make(map[wire.UUID]bool)
	}
	d.workflowStarting[run.ID] = true
	d.saveRecordsLocked(false)
	w := f.wf
	d.workflowMu.Unlock()
	d.tellWorkflow(fr.folder, fr.id)

	agent, refusedSetting := d.runAgent(w, run, *fr)
	if refusedSetting != nil {
		d.releaseRun(run.ID)
		d.recordOutcome(fr, w.Name, wire.WorkflowOutcome{Refused: &wire.WorkflowOutcomeRefused{Value: *refusedSetting, At: now()}}, nil)
		return
	}
	d.attachRunAgent(fr, &run, &w, agent)
}

// holdRefusedFireLocked keeps a refused fire to run later: in the queue when the refusal
// is Queued, else as the held fire when it cools down or is outside its hours. It saves
// the records.
func (d *Daemon) holdRefusedFireLocked(fr *fireRequest, refused *wire.WorkflowRefusal) {
	st := d.stateLocked(fr.folder, fr.id, true)
	hf := heldFire{Trigger: fr.trigger, TriggeringAgentID: fr.triggeringAgent, Depth: fr.depth, CausingEvent: fr.causingEvent, HeldAt: now()}
	if fr.dueAt != nil {
		due := wire.DateOf(*fr.dueAt)
		hf.DueAt = &due
	}
	switch {
	case refused.Queued != nil && fr.fromQueue:
		// Taken from the queue's front as another run began: it keeps its place.
		st.QueuedFires = append([]heldFire{hf}, st.QueuedFires...)
	case refused.Queued != nil:
		st.QueuedFires = append(st.QueuedFires, hf)
	case refused.CoolingDown != nil, refused.OutsideHours != nil:
		st.HeldFire = &hf
	}
	d.saveRecordsLocked(false)
}

// attachRunAgent closes the gap between starting an agent and identifying its run.
// If the turn ended in that gap, the ending could not find this record.
func (d *Daemon) attachRunAgent(fr *fireRequest, run *workflowRun, w *wire.Workflow, agent wire.UUID) {
	d.workflowMu.Lock()
	delete(d.workflowStarting, run.ID)
	for i := range d.recordsLocked().Runs {
		if d.workflowRecs.Runs[i].ID == run.ID {
			d.workflowRecs.Runs[i].AgentID = &agent
		}
	}
	if fr.byAgent != nil && w.Mode != wire.WorkflowModeStanding && w.Mode != wire.WorkflowModeTriggering {
		d.noteRanByLocked(agent, *fr.byAgent)
	}
	d.saveRecordsLocked(false)
	d.workflowMu.Unlock()
	d.recordOutcome(fr, w.Name, wire.WorkflowOutcome{Ran: &wire.WorkflowOutcomeRan{AgentID: agent, At: now()}}, &agent)
	// An agent removed in the gap is also finished for this run.
	if a := d.Store.Agent(agent); a == nil || !inFlight(a.State) && a.RestartPickUps == nil {
		d.workflowRunFinished(agent)
	}
}

// clearStoppedRunLocked removes only orphaned records for an explicit retry.
// workflowMu protects both the records and the short startFor window.
func (d *Daemon) clearStoppedRunLocked(folder, id string) {
	rec := d.recordsLocked()
	kept := rec.Runs[:0]
	for _, run := range rec.Runs {
		stale := false
		if store.FolderPath(run.Folder) == folder && run.WorkflowID == id && !d.workflowStarting[run.ID] {
			if run.AgentID == nil {
				stale = true
			} else if a := d.Store.Agent(*run.AgentID); a == nil || !inFlight(a.State) && a.RestartPickUps == nil {
				stale = true
			}
		}
		if !stale {
			kept = append(kept, run)
		}
	}
	if len(kept) != len(rec.Runs) {
		rec.Runs = kept
		d.saveRecordsLocked(false)
	}
}

// noteRanByLocked records that ran started agent with manage_workflows run, and forgets
// the sessions that are gone or archived.
func (d *Daemon) noteRanByLocked(agent, ran wire.UUID) {
	rec := d.recordsLocked()
	d.sweepRanByLocked()
	if len(rec.RanBy) >= workflowRanByMost {
		return
	}
	if rec.RanBy == nil {
		rec.RanBy = map[wire.UUID]wire.UUID{}
	}
	rec.RanBy[agent] = ran
}

// ranBy is the session that started this one with manage_workflows run, if one did.
func (d *Daemon) ranBy(a *wire.Agent) *wire.UUID {
	if a.StartedByWorkflow == nil {
		return nil
	}
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	if r, ok := d.recordsLocked().RanBy[a.ID]; ok {
		return &r
	}
	return nil
}

// runAgent starts or prompts the run's agent, as the workflow's mode says.
func (d *Daemon) runAgent(w wire.Workflow, run workflowRun, fr fireRequest) (wire.UUID, *wire.WorkflowRefusal) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	prompt := d.runPrompt(w, fr)
	if w.Mode == wire.WorkflowModeTriggering {
		return d.runAgentPromptTriggering(&fr, prompt)
	}
	if w.Mode == wire.WorkflowModeStanding {
		if fr.projectRun != nil {
			if id, found, err := d.promptProjectStandingRun(&fr, prompt); found {
				if err != nil {
					_, message := errMessage(err)
					return "", &wire.WorkflowRefusal{Unreadable: &wire.WorkflowRefusalUnreadable{Value: message}}
				}
				return id, nil
			}
		} else if id, ok := d.runAgentPromptStanding(&fr, prompt); ok {
			return id, nil
		}
	}
	r, refused := d.runAgentStartRequest(&w, &fr, prompt)
	if refused != nil {
		return "", refused
	}
	event := fr.event
	if event == nil && fr.causingEvent != nil {
		event = d.event(*fr.causingEvent)
	}
	if event != nil {
		r.WorksOn = d.eventWorkRefs(event)
	}
	if fr.projectRun != nil {
		r.RequestID = &fr.projectRun.LocalID
	}
	by := startedBy{owner: wire.SessionLabelOwnerAgent}
	if fr.projectRun != nil {
		by.identity = &reservedStartIdentity{projectRun: fr.projectRun}
	}
	id, err := d.startForWorkflow(r, by, &w.WorkflowID)
	if err != nil {
		_, msg := errMessage(err)
		return "", &wire.WorkflowRefusal{Unreadable: &wire.WorkflowRefusalUnreadable{Value: msg}}
	}
	d.runAgentNoteStarted(&w, &run, &fr, id)
	return id, nil
}

// runAgentPromptTriggering prompts the agent that triggered the run, for a workflow in
// triggering mode.
func (d *Daemon) runAgentPromptTriggering(fr *fireRequest, prompt string) (wire.UUID, *wire.WorkflowRefusal) {
	if fr.triggeringAgent == nil {
		return "", &wire.WorkflowRefusal{Unreadable: &wire.WorkflowRefusalUnreadable{Value: "Nothing triggered it, so there was no agent to resume."}}
	}
	if err := d.promptFromApp(*fr.triggeringAgent, prompt); err != nil {
		_, msg := errMessage(err)
		return "", &wire.WorkflowRefusal{Unreadable: &wire.WorkflowRefusalUnreadable{Value: msg}}
	}
	return *fr.triggeringAgent, nil
}

// runAgentPromptStanding prompts the standing workflow's agent when it is still there. ok
// is false when a new agent must start.
func (d *Daemon) runAgentPromptStanding(fr *fireRequest, prompt string) (wire.UUID, bool) {
	d.workflowMu.Lock()
	st := d.stateLocked(fr.folder, fr.id, true)
	standing := st.StandingAgentID
	d.workflowMu.Unlock()
	if standing != nil {
		if a := d.Store.Agent(*standing); a != nil && a.State != wire.AgentStateArchived {
			if err := d.promptFromApp(a.ID, prompt); err == nil {
				return a.ID, true
			}
		}
	}
	return "", false
}

// runAgentStartRequest is the request that starts the run's agent with the file's
// settings, or the refusal of a setting this host cannot honour.
func (d *Daemon) runAgentStartRequest(w *wire.Workflow, fr *fireRequest, prompt string) (wire.StartRequest, *wire.WorkflowRefusal) {
	settingRefused := func(setting, detail string) *wire.WorkflowRefusal {
		return &wire.WorkflowRefusal{SettingRefused: &wire.WorkflowRefusalSettingRefused{Setting: setting, Detail: detail}}
	}
	// The runtime the file names, else Auto (#2873). Never the runtime another agent used
	// last: what the run may do must not depend on which agent was active.
	runtimeID := autoRuntimeID
	if w.Settings.RuntimeID != nil {
		runtimeID = *w.Settings.RuntimeID
	}
	if runtimeByID(runtimeID) == nil && runtimeID != autoRuntimeID {
		return wire.StartRequest{}, settingRefused("runtime", "There is no runtime called \""+runtimeID+"\" — this version knows "+knownRuntimes())
	}
	model, requests, box := "", "", ""
	for to, from := range map[*string]*string{&model: w.Settings.Model, &requests: w.Settings.PermissionRequests, &box: w.Settings.Sandbox} {
		if from != nil {
			*to = *from
		}
	}
	levels, nativeModel, nativeMode, sandbox, err := fileLevels(runtimeID, model, w.Settings.PermissionMode, requests, box)
	if err != nil {
		return wire.StartRequest{}, settingRefused("runtime", err.(*Error).Message)
	}
	modeID := "mode"
	if nativeMode != nil {
		id, refusal := d.offeredMode(runtimeID, *nativeMode)
		if refusal != "" {
			return wire.StartRequest{}, settingRefused("permission-mode", refusal)
		}
		modeID = id
	}
	r := helperRequest(runtimeID, fr.folder, prompt, nativeModel, nativeMode, nil)
	if v, ok := r.StartOptions.Values["mode"]; ok && modeID != "mode" {
		delete(r.StartOptions.Values, "mode")
		r.StartOptions.Values[modeID] = v
	}
	if levels != nil {
		r.Levels = levels
	}
	r.Sandbox = sandbox
	// The workflow's priority (#8047), set on the session as start_session sets one, so it
	// wins over its issue's; set_session_priority on the session still overrides it.
	r.Priority = w.Priority
	// Effort, as the file says, on a named runtime; on Auto it follows the model (FR-003).
	if w.Settings.Effort != nil && runtimeID != autoRuntimeID {
		if id := effortOptionID(d.runtimeOffers(runtimeID)); id != "" {
			r.StartOptions.Values[id] = jsonString(*w.Settings.Effort)
		}
	}
	for id, v := range w.Settings.Options {
		b := []byte(`"` + strings.ReplaceAll(v, `"`, `\"`) + `"`)
		r.StartOptions.Values[id] = b
	}
	return r, nil
}

// runAgentNoteStarted marks a new agent as the run's: its workflow, run, chain depth,
// title and mute, its lineage, and the standing agent of a standing workflow.
func (d *Daemon) runAgentNoteStarted(w *wire.Workflow, run *workflowRun, fr *fireRequest, id wire.UUID) {
	depth := run.Depth + 1
	wid, rid, name := w.WorkflowID, run.ID, w.Name
	muted := w.Muted != nil && *w.Muted
	d.change(id, func(a *wire.Agent) {
		a.StartedByWorkflow, a.StartedByRun, a.ChainDepth, a.Title = &wid, &rid, &depth, &name
		if muted {
			a.IsMuted = &muted // a muted workflow's runs start muted (#2003)
		}
	})
	if e := fr.event; e != nil {
		d.lineageHealthStarted(*e, id)
	} else if fr.causingEvent != nil {
		if e := d.event(*fr.causingEvent); e != nil {
			d.lineageHealthStarted(*e, id)
		}
	}
	if w.Mode == wire.WorkflowModeStanding {
		d.workflowMu.Lock()
		d.stateLocked(fr.folder, fr.id, true).StandingAgentID = &id
		d.saveRecordsLocked(false)
		d.workflowMu.Unlock()
	}
}

// offeredMode is the id of the runtime's mode option, when it offered mode last time, or
// why the run must not start: a mode the runtime does not offer would leave the agent in
// the runtime's own default, which may ask less than the file says. With nothing offered
// yet, the mode is taken as offered, as on the workflow's page.
func (d *Daemon) offeredMode(runtimeID, mode string) (string, string) {
	offers := d.runtimeOffers(runtimeID)
	if len(offers) == 0 {
		return "mode", ""
	}
	name := runtimeName(runtimeID)
	o := modeOption(offers)
	if o == nil {
		return "", name + " offers no modes, so it cannot run in " + mode + " mode."
	}
	if _, ok := offeredName(offers, o.ID, mode); ok {
		return o.ID, ""
	}
	choices, _ := optionChoices(offers, o.ID)
	values := make([]string, 0, len(choices))
	for _, c := range choices {
		values = append(values, c.Value)
	}
	return "", name + " does not offer the mode " + mode + ". It offers: " + strings.Join(values, ", ") + "."
}

// runPrompt is the file's prompt, after a note that says why the run started (#1562,
// #2407): the event and its details, the agent behind it, the schedule, or a run by hand.
func (d *Daemon) runPrompt(w wire.Workflow, fr fireRequest) string { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	text := ""
	started := "(You were started by the workflow \"" + w.Name + "\" because "
	var e *wire.Event
	if fr.causingEvent != nil {
		e = d.event(*fr.causingEvent)
	}
	switch {
	case fr.triggeringAgent != nil:
		what := "triggered this"
		if e != nil {
			switch e.Name {
			case "agent.finished":
				what = "has just finished its work"
			case "agent.asked_permission":
				what = "is waiting for permission"
			case "agent.asked_form":
				what = "is waiting on a form"
			case "agent.stopped", "agent.failed":
				what = "stopped without finishing"
			}
		}
		text += started + d.agentWords(*fr.triggeringAgent) + " " + what + "."
		if e != nil {
			text += " The event was " + e.Name + ": " + e.Sentence + eventDetails(e)
		}
		text += ")"
		if e != nil {
			text += eventHintLines(e, fr.burst)
		}
	case e != nil && e.Details["subscription"] != "" && e.Details["server"] != "":
		return serverEventPrompt(&w, e, e.Details["server"]) + eventHintLines(e, fr.burst)
	case e != nil:
		text += started + "of the event " + e.Name + ": " + e.Sentence + eventDetails(e) + ")" + eventHintLines(e, fr.burst)
	case fr.byAgent != nil:
		text += started + "the agent " + d.agentWords(*fr.byAgent) + " (id " + string(*fr.byAgent) + ") ran it.)"
	case fr.byHand:
		text += started + "the person ran it by hand, with Run now.)"
	case fr.trigger.Unrecognised != nil && fr.trigger.Unrecognised.Name == onceTrigger:
		text += started + alarmPromptWords(&fr, d.personZone(), time.Now())
	case fr.trigger.Schedule != nil && fr.dueAt != nil:
		text += started + "of its schedule: the " + fr.dueAt.Local().Format("15:04") + " run.)"
	case fr.trigger.Schedule != nil:
		text += started + "of its schedule.)"
	}
	if text == "" {
		return w.Prompt
	}
	return text + "\n\n" + w.Prompt
}

// eventHintLines is the event's ref and subject, that it is a hint, and what a debounce
// held (#4730), as a paragraph; "" when it has no ref.
func eventHintLines(e *wire.Event, burst string) string {
	hint := hintWords(e)
	if burst != "" {
		hint = strings.TrimSpace(hint + " " + burst)
	}
	if hint == "" {
		return ""
	}
	return "\n\n" + hint
}

// agentWords is an agent's title in quotes, or "an untitled agent".
func (d *Daemon) agentWords(id wire.UUID) string {
	if a := d.Store.Agent(id); a != nil && a.Title != nil {
		return "“" + *a.Title + "”"
	}
	return "an untitled agent"
}

// eventDetails is " Its details are k: v; …." in key order, or nothing.
func eventDetails(e *wire.Event) string {
	if len(e.Details) == 0 {
		return ""
	}
	var keys []string
	for k := range e.Details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+": "+e.Details[k])
	}
	return " Its details are " + strings.Join(parts, "; ") + "."
}

// recordOutcome is record(): the outcome kept, said on the log and on its causing event.
func (d *Daemon) recordOutcome(fr *fireRequest, name string, o wire.WorkflowOutcome, agent *wire.UUID) {
	d.workflowMu.Lock()
	st := d.stateLocked(fr.folder, fr.id, true)
	if o.Refused != nil {
		o.Refused.Repeats = 1
		if st.LastOutcome != nil && st.LastOutcome.Refused != nil && sameReason(st.LastOutcome.Refused.Value, o.Refused.Value) {
			o.Refused.Repeats = st.LastOutcome.Refused.Repeats + 1
		}
	}
	// A refusal for the same reason again is the failure dismissed; anything else is news,
	// and a later failure is listed again (#989).
	if o.Refused == nil || o.Refused.Repeats <= 1 {
		st.DismissedFailure = nil
	}
	st.LastOutcome, st.LastCausingEvent = &o, fr.causingEvent
	if o.Ran != nil {
		t := now()
		st.LastFiredAt = &t
		cause := wire.WorkflowCause{Trigger: &wire.WorkflowCauseTrigger{Value: fr.trigger}}
		if fr.byHand {
			cause = wire.WorkflowCause{ByHand: &struct{}{}}
		}
		st.LastFiredBy = &cause
	}
	d.saveRecordsLocked(false)
	d.workflowMu.Unlock()
	scope := folderScope(fr.folder)
	if o.Ran != nil {
		title := "Untitled"
		var t *string
		if a := d.Store.Agent(*agent); a != nil && a.Title != nil {
			title, t = *a.Title, a.Title
		}
		d.raise(wire.EventDraft{Name: "workflow.ran", At: now(), Scope: scope, Sentence: "Workflow " + name + " started " + agentName(t) + ".",
			Details: map[string]string{"workflow": fr.id, "agent": string(*agent), "agent_title": title}, ChainDepth: fr.depth + 1})
		if fr.causingEvent != nil {
			d.addConsequence(wire.Consequence{Fired: &wire.ConsequenceFired{WorkflowID: fr.id, Folder: store.FolderURL(fr.folder), AgentID: agent}}, *fr.causingEvent)
		}
	} else {
		r := o.Refused.Value
		if r.Disabled == nil && r.CoolingDown == nil && r.OutsideHours == nil && r.Queued == nil {
			d.raise(wire.EventDraft{Name: "workflow.refused", At: now(), Scope: scope, Sentence: "Workflow " + name + " did not run: " + refusalWords(&r) + ".",
				Details: map[string]string{"workflow": fr.id, "reason": refusalCode(&r)}, ChainDepth: fr.depth + 1})
		}
		if fr.causingEvent != nil {
			d.addConsequence(wire.Consequence{Refused: &wire.ConsequenceRefused{WorkflowID: fr.id, Folder: store.FolderURL(fr.folder), Reason: r}}, *fr.causingEvent)
		}
	}
	d.tellWorkflow(fr.folder, fr.id)
}

func (d *Daemon) releaseRun(id wire.UUID) *workflowRun {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	rec := d.recordsLocked()
	for i, r := range rec.Runs {
		if r.ID == id {
			rec.Runs = append(rec.Runs[:i], rec.Runs[i+1:]...)
			delete(d.workflowStarting, id)
			d.saveRecordsLocked(false)
			return &r
		}
	}
	return nil
}

// workflowRunFinished is called as an agent's turn ends: its run is over, said with
// workflow.completed, and what was queued behind it goes, oldest first.
func (d *Daemon) workflowRunFinished(agent wire.UUID) {
	// A bot's spend is sent as each run ends, not on the hour, so its cap holds (#1761).
	if d.isBot() {
		d.goJob("usage/rollup after a bot's run", d.sendReport)
	}
	d.workflowMu.Lock()
	var run *workflowRun
	for _, r := range d.recordsLocked().Runs {
		if r.AgentID != nil && *r.AgentID == agent {
			r := r
			run = &r
		}
	}
	d.workflowMu.Unlock()
	if run == nil {
		return
	}
	d.releaseRun(run.ID)
	folder := store.FolderPath(run.Folder)
	d.workflowMu.Lock()
	name := run.WorkflowID
	var whenDone *wire.WorkflowWhenDone
	var mode wire.WorkflowMode
	if f := d.fileLocked(folder, run.WorkflowID); f != nil {
		name, whenDone, mode = f.wf.Name, f.wf.WhenDone, f.wf.Mode
	}
	d.workflowMu.Unlock()
	details := map[string]string{"workflow": run.WorkflowID, "agent": string(agent)}
	a := d.Store.Agent(agent)
	if a != nil {
		details["agent_title"] = "Untitled"
		if a.Title != nil {
			details["agent_title"] = *a.Title
		}
		if a.Report != nil {
			details["outcome"] = string(a.Report.Outcome)
		}
	}
	d.raise(wire.EventDraft{Name: "workflow.completed", At: now(), Scope: folderScope(folder), Sentence: "Workflow " + name + " finished.",
		Details: details, ChainDepth: run.Depth + 1})
	// when-done: a run its workflow lets archive itself, ended done or with nothing to do.
	if a != nil && whenDone != nil && mode != wire.WorkflowModeTriggering && a.StartedByWorkflow != nil && *a.StartedByWorkflow == run.WorkflowID &&
		a.State == wire.AgentStateFinished && a.EndedReason != nil && *a.EndedReason == wire.EndedReasonEndTurn && len(a.QueuedPrompts) == 0 &&
		a.Report != nil && goesWithArchive(a.Report.Outcome) {
		asked := a.ArchiveRequest != nil && a.ArchiveRequest.Requested != nil
		if *whenDone == wire.WorkflowWhenDoneArchive || *whenDone == wire.WorkflowWhenDoneArchiveAllowed && asked {
			d.record(agent, runtimeNote("Archived when its run was done, as the workflow “"+name+"” allows."))
			if err := d.archiveBy(agent, wire.AgentArchivedReasonByAgent); err != nil {
				log.Printf("workflow %s: could not archive %s: %v", name, agent, err)
			}
		}
	}
	d.releaseQueued(folder, run.WorkflowID)
}

// releaseQueued is the queue behind a run: one, oldest first, or the whole of it dropped
// when the workflow has gone, been archived or turned off.
func (d *Daemon) releaseQueued(folder, id string) {
	d.workflowMu.Lock()
	st := d.stateLocked(folder, id, false)
	if st == nil || len(st.QueuedFires) == 0 && st.HeldFire == nil {
		d.workflowMu.Unlock()
		return
	}
	f := d.fileLocked(folder, id)
	var drop *wire.WorkflowRefusal
	switch {
	case f == nil:
		drop = &wire.WorkflowRefusal{Unreadable: &wire.WorkflowRefusalUnreadable{Value: "the workflow's file is gone"}}
	case isArchived(&f.wf):
		drop = &wire.WorkflowRefusal{Archived: &struct{}{}}
	case isOff(&f.wf):
		drop = &wire.WorkflowRefusal{Disabled: &struct{}{}}
	}
	if drop != nil {
		for _, q := range st.QueuedFires {
			if q.CausingEvent != nil {
				d.addConsequence(wire.Consequence{Refused: &wire.ConsequenceRefused{WorkflowID: id, Folder: store.FolderURL(folder), Reason: *drop}}, *q.CausingEvent)
			}
		}
		st.QueuedFires, st.HeldFire = nil, nil
		d.saveRecordsLocked(false)
		d.workflowMu.Unlock()
		return
	}
	// A changed file waits for its approval (#6035), and so do the fires it holds and
	// queues: released now, fire refuses each as awaiting approval and it is lost. The
	// clock releases them once the change is approved.
	if awaiting, _ := d.approvalOf(folder, id, f); awaiting != nil {
		d.workflowMu.Unlock()
		return
	}
	var next *heldFire
	fromQueue := false
	if len(st.QueuedFires) > 0 {
		q := st.QueuedFires[0]
		st.QueuedFires = st.QueuedFires[1:]
		next, fromQueue = &q, true
	} else if st.HeldFire != nil {
		cooled := f.wf.Cooldown == nil || st.LastFiredAt == nil ||
			!st.LastFiredAt.Time().Add(time.Duration(*f.wf.Cooldown*float64(time.Second))).After(time.Now())
		// Held by its cooldown, its hours or both (#4818): it starts when both allow it.
		if cooled && d.windowLocked(&f.wf).open(time.Now()) {
			next, st.HeldFire = st.HeldFire, nil
		}
	}
	d.saveRecordsLocked(false)
	d.workflowMu.Unlock()
	if next != nil {
		fr := fireRequest{folder: folder, id: id, trigger: next.Trigger, triggeringAgent: next.TriggeringAgentID, depth: next.Depth,
			causingEvent: next.CausingEvent, fromQueue: fromQueue}
		if next.DueAt != nil {
			due := next.DueAt.Time()
			fr.dueAt = &due
		}
		d.goAfterTurn("workflow queue", func() { d.fire(&fr) })
	}
}

// runWorkflow is workflows/run: Run now, refused only if it is pinned elsewhere.
func (d *Daemon) runWorkflow(r wire.WorkflowRequest) (wire.WorkflowSummary, error) {
	folder := store.FolderPath(r.Folder)
	d.workflowMu.Lock()
	d.scanLocked()
	f := d.fileLocked(folder, r.WorkflowID)
	if f == nil {
		d.workflowMu.Unlock()
		return wire.WorkflowSummary{}, noSuchWorkflow(r.WorkflowID)
	}
	if !d.runsHere(&f.wf) {
		d.workflowMu.Unlock()
		return wire.WorkflowSummary{}, &Error{Code: wire.FailureNoSuchWorkflow, Message: f.wf.Name + " runs on another computer."}
	}
	d.workflowMu.Unlock()
	if err := d.suspensionRefusal(); err != nil {
		return wire.WorkflowSummary{}, err
	}
	if err := d.pinRefusal(); err != nil {
		return wire.WorkflowSummary{}, err
	}
	d.fire(&fireRequest{folder: folder, id: r.WorkflowID, byHand: true, trigger: byHandTrigger()})
	return d.oneWorkflow(folder, r.WorkflowID)
}

// byHandTrigger is the trigger a run by hand records: Run now, or an agent's run.
func byHandTrigger() wire.WorkflowTrigger {
	return wire.WorkflowTrigger{Schedule: &wire.WorkflowTriggerStoredSchedule{Value: wire.WorkflowSchedule{Minutes: []int64{0},
		Hours: [2]int64{0, 23}, EndMinute: 30, Days: []wire.Weekday{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}}}}
}

// startWorkflowClock ticks the workflows until stopWorkflowClock.
func (d *Daemon) startWorkflowClock() {
	stop := make(chan struct{})
	d.clockStop = stop
	d.clockRunning.Add(1)
	d.goJob("workflow clock", func() { defer d.clockRunning.Done(); d.workflowClock(stop) })
}

// stopWorkflowClock ends the clock and waits for a tick still going, which scans and so
// writes the ready-made workflows into the personal home (#2823). Once only.
func (d *Daemon) stopWorkflowClock() {
	d.clockStopOnce.Do(func() {
		if d.clockStop != nil {
			close(d.clockStop)
		}
	})
	d.clockRunning.Wait()
}

// workflowClock ticks every 15 seconds: a schedule due since the last tick fires, or is
// missed when the host was away longer than two minutes.
func (d *Daemon) workflowClock(stop <-chan struct{}) {
	t := time.NewTicker(workflowTick)
	defer t.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-stop:
			return
		case <-t.C:
			d.workflowTickOnce(time.Now())
		}
	}
}

func (d *Daemon) workflowTickOnce(at time.Time) {
	// A start that waits for its membership ticks once it is known: the schedules due
	// meanwhile fire then, as the last tick's time says (#4985).
	if d.membershipUnknown() {
		return
	}
	d.noteDay()
	d.workflowMu.Lock()
	since := d.workflowTickNoteLocked(at)
	d.scanLocked()
	due := workflowTickDue{held: map[string]bool{}}
	if since != nil && since.Before(at) {
		d.workflowSchedulesDueLocked(&due, *since, at)
	}
	d.retryScheduleClaimsLocked(&due, at)
	alarms := d.alarmsDueLocked(at)
	d.workflowMu.Unlock()
	d.workflowTickAct(&due, alarms, at)
}

// workflowTickDue is what one tick of the clock found to do.
type workflowTickDue struct {
	fires, missed, sends []fireRequest
	// held is the workflows, by workflowKey, with a held fire or a queue.
	held map[string]bool
}

// workflowTickNoteLocked records at as the last tick, and is the tick before it, if any.
// It writes the records at most every 30 seconds: a restart reads how long it was away.
func (d *Daemon) workflowTickNoteLocked(at time.Time) *time.Time {
	rec := d.recordsLocked()
	var since *time.Time
	if rec.LastTickAt != nil {
		s := rec.LastTickAt.Time()
		since = &s
	}
	n := wire.DateOf(at)
	rec.LastTickAt = &n
	if since == nil || !since.Add(30*time.Second).After(at) {
		d.saveRecordsLocked(false)
	}
	return since
}

// workflowSchedulesDueLocked adds to due every schedule that came due after since and by
// at, and every workflow with a held fire or a queue.
func (d *Daemon) workflowSchedulesDueLocked(due *workflowTickDue, since, at time.Time) {
	away := at.Sub(since) > workflowAway
	bot := d.isBot()
	for folder, ws := range d.workflowFiles {
		for id, f := range ws {
			d.scheduleDueOfFileLocked(due, folder, id, f, since, at, away, bot)
		}
	}
}

// scheduleDueOfFileLocked adds to due what one workflow file has to do this tick: a held
// fire or a queue, and a schedule to fire, to record missed, or to send.
func (d *Daemon) scheduleDueOfFileLocked(due *workflowTickDue, folder, id string, f *workflowFile, since, at time.Time, away, bot bool) {
	// A held fire, or a queue that waited for an approval with no run left to
	// release it (#6035).
	if st := d.stateLocked(folder, id, false); st != nil && (st.HeldFire != nil || len(st.QueuedFires) > 0) {
		due.held[workflowKey(folder, id)] = true
	}
	w := f.wf
	if w.Problem != nil || isArchived(&w) {
		return
	}
	// Another's runs-on: workflow, a bot's perhaps: a person's machine sends its
	// schedule to the control plane, which starts a machine of the bot's for it
	// when none is online (#2011, FR-034). Nothing of it runs here.
	if !d.runsHere(&w) {
		if bot || away || isOff(&w) || len(w.RunsOn) == 0 {
			return
		}
		if fr, ok := scheduleDueOf(folder, id, &w, since, at, nil); ok {
			due.sends = append(due.sends, fr)
		}
		return
	}
	if fr, ok := scheduleDueOf(folder, id, &w, since, at, d.windowLocked(&w)); ok {
		if away {
			due.missed = append(due.missed, fr)
		} else {
			due.fires = append(due.fires, fr)
		}
	}
}

// scheduleDueOf is the fire of the first schedule of w that came due after since and by
// at. The schedule fires only when its own window and hours: both allow it (#4818); a nil
// window is always open.
func scheduleDueOf(folder, id string, w *wire.Workflow, since, at time.Time, win *hoursWindow) (fireRequest, bool) {
	for _, t := range w.Triggers {
		if t.Schedule == nil {
			continue
		}
		due, ok := nextDue(&t.Schedule.Value, since)
		if !ok || due.After(at) {
			continue
		}
		if !win.open(due) {
			continue
		}
		return fireRequest{folder: folder, id: id, trigger: t, dueAt: &due}, true
	}
	return fireRequest{}, false
}

// workflowTickAct does what one tick found, with workflowMu not held: the alarms, the
// waits whose time came, the held fires and queues, the missed and due schedules, and
// the schedules sent to the control plane.
func (d *Daemon) workflowTickAct(due *workflowTickDue, alarms []onceFire, at time.Time) {
	for _, of := range alarms { //nolint:gocritic // rangeValCopy: a goroutine in the body keeps its own copy
		of := of
		d.goJob("workflow alarm", func() { d.runAlarm(&of) })
	}
	// A wait's timer does not count the time the Mac slept: the clock, which reads the
	// wall, ends the waits whose time came meanwhile (#4966).
	if d.waitDeadlineDue(at) {
		d.waitDeadlinesPassed()
	}
	for k := range due.held {
		folder, id := k[:strings.LastIndex(k, "/")], k[strings.LastIndex(k, "/")+1:]
		if !d.runningOf(folder, id) {
			d.releaseQueued(folder, id)
		}
	}
	for i := range due.missed {
		fr := &due.missed[i]
		d.workflowMu.Lock()
		name := d.fileLocked(fr.folder, fr.id).wf.Name
		d.workflowMu.Unlock()
		d.recordOutcome(fr, name, wire.WorkflowOutcome{Refused: &wire.WorkflowOutcomeRefused{
			Value: wire.WorkflowRefusal{MissedWhileClosed: &struct{}{}}, At: now()}}, nil)
	}
	for _, fr := range due.fires { //nolint:gocritic // rangeValCopy: a goroutine in the body keeps its own copy
		fr := fr
		d.goJob("workflow schedule", func() { d.fire(&fr) })
	}
	for _, fr := range due.sends { //nolint:gocritic // rangeValCopy: a goroutine in the body keeps its own copy
		fr := fr
		d.goJob("workflow schedule sent", func() { d.sendOthers(&fr) })
	}
}

func (d *Daemon) runningOf(folder, id string) bool {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	return d.runningLocked(folder, id)
}

// sweepOldRuns lets go, every hour, of a run older than a week that nothing carries on
// (#3649): its agent gone, archived or ended. Before, only a start let it go.
func (d *Daemon) sweepOldRuns() {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	rec := d.recordsLocked()
	kept := rec.Runs[:0]
	for _, r := range rec.Runs {
		if time.Since(r.StartedAt.Time()) >= store.MaxAge && !d.workflowStarting[r.ID] {
			log.Printf("let go of the %s run: it is over 90 days old", r.WorkflowID)
			continue
		}
		if time.Since(r.StartedAt.Time()) > workflowRunsKept && !d.workflowStarting[r.ID] {
			a := (*wire.Agent)(nil)
			if r.AgentID != nil {
				a = d.Store.Agent(*r.AgentID)
			}
			if a == nil || a.State == wire.AgentStateArchived || !inFlight(a.State) && a.RestartPickUps == nil {
				log.Printf("let go of the %s run: it is over a week old and its agent is not working", r.WorkflowID)
				continue
			}
		}
		kept = append(kept, r)
	}
	// They are oldest first from the last save.
	kept = kept[max(0, len(kept)-workflowRunsMost):]
	if ranBy := d.sweepRanByLocked(); ranBy || len(kept) != len(rec.Runs) {
		rec.Runs = kept
		d.saveRecordsLocked(false)
	}
}

// restoreRuns lets go of runs a restart cannot carry on: older than a week, their workflow
// or agent gone, or their agent ended and not about to be picked up.
func (d *Daemon) restoreRuns() {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	// The host's first look, at start-up as the Swift host's is: what is there now is
	// approved if approval has not begun, and a file that comes after waits for the person.
	d.scanLocked()
	rec := d.recordsLocked()
	kept := rec.Runs[:0]
	for _, r := range rec.Runs {
		why := ""
		switch a := (*wire.Agent)(nil); {
		case time.Since(r.StartedAt.Time()) > workflowRunsKept:
			why = "it is over a week old"
		case r.AgentID == nil:
			why = "it never started an agent"
		default:
			a = d.Store.Agent(*r.AgentID)
			if a == nil || a.State == wire.AgentStateArchived {
				why = "its agent is gone"
			} else if !inFlight(a.State) && a.RestartPickUps == nil && a.ContinueWhenBack == nil && !handoffHolds(a) {
				why = "its agent had already ended"
			}
		}
		if why != "" {
			log.Printf("let go of the %s run from before the restart: %s", r.WorkflowID, why)
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) != len(rec.Runs) {
		rec.Runs = kept
		d.saveRecordsLocked(false)
	}
}
