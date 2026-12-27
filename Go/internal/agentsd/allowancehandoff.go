package agentsd

import (
	"fmt"
	"log"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const maxAllowanceReplacements = 3
const maxStoredAllowanceHandoffs = 10_000

func handoffStatus(a *wire.Agent) wire.AllowanceHandoffStatus {
	if a != nil && a.AllowanceHandoff != nil {
		return a.AllowanceHandoff.Status
	}
	return ""
}

func handoffHolds(a *wire.Agent) bool {
	switch handoffStatus(a) { //nolint:exhaustive // the default takes the other values
	case wire.AllowanceHandoffStatusPending, wire.AllowanceHandoffStatusReview, wire.AllowanceHandoffStatusAccepted:
		return true
	default:
		return false
	}
}

func handoffRefusal(a *wire.Agent) error {
	if handoffHolds(a) {
		return Invalid("This session has a replacement on this machine (%s).", a.AllowanceHandoff.SuccessorID)
	}
	return nil
}

func allowanceReplacementCount(a *wire.Agent) int64 {
	if a.ReplacementCount == nil {
		return 0
	}
	return *a.ReplacementCount
}

func (d *Daemon) allowanceFirstTurnAccepted(a *wire.Agent) bool {
	return (a.HandoffAccepted != nil && *a.HandoffAccepted) || (a.PredecessorID != nil && handoffStatus(d.Store.Agent(*a.PredecessorID)) == wire.AllowanceHandoffStatusAccepted)
}

func (d *Daemon) allowanceDispatchBlocked(a *wire.Agent) bool {
	return handoffHolds(a) || (a.PredecessorID != nil && !d.allowanceFirstTurnAccepted(a) &&
		handoffStatus(d.Store.Agent(*a.PredecessorID)) != wire.AllowanceHandoffStatusPending)
}

func logicalChild(a *wire.Agent) wire.UUID {
	if a.LogicalChildID != nil {
		return *a.LogicalChildID
	}
	return a.ID
}

// allowanceStopPlan is made before publishing the stopped state. The old turn's
// durable prompt ID identifies the episode even if its ending is reported twice.
func (d *Daemon) allowanceStopPlan(a *wire.Agent, sent *wire.QueuedPrompt) (*wire.ContinueWhenBack, *wire.AllowanceHandoff) {
	if a == nil || a.ContinueWhenBack != nil || handoffHolds(a) {
		return nil, nil
	}
	choice := d.autoSettings().AllowanceContinuation
	if sentToContinue(sent) || (choice == nil && d.continuesByItself(a)) ||
		(choice != nil && *choice == wire.AllowanceContinuationWhenBack) {
		at, known := d.backAt(agentKey(a))
		return &wire.ContinueWhenBack{At: wire.DateOf(at), ResetKnown: known}, nil
	}
	if choice == nil || *choice != wire.AllowanceContinuationNewSession || a.Auto == nil ||
		sent == nil || len(sent.Attachments) != 0 || allowanceReplacementCount(a) >= maxAllowanceReplacements ||
		d.Store.AllowanceHandoffCount() >= maxStoredAllowanceHandoffs {
		return nil, nil
	}
	if old := a.AllowanceHandoff; old != nil && old.TurnID == sent.ID {
		return nil, nil
	}
	return nil, &wire.AllowanceHandoff{SuccessorID: store.NewUUID(), At: now(),
		TurnID: sent.ID, Status: wire.AllowanceHandoffStatusPending}
}

// prepareAllowanceSuccessor copies session context and its first prompt before
// the start is saved, so the first prompt and its ID survive a restart.
func prepareAllowanceSuccessor(a, old *wire.Agent, r *wire.StartRequest) {
	a.ID = old.AllowanceHandoff.SuccessorID
	a.PredecessorID = &old.ID
	logical := logicalChild(old)
	count := allowanceReplacementCount(old) + 1
	a.LogicalChildID, a.ReplacementCount = &logical, &count
	a.Title, a.TitleIsPersons = old.Title, old.TitleIsPersons
	a.StartedByWorkflow, a.StartedByRun, a.ChainDepth = old.StartedByWorkflow, old.StartedByRun, old.ChainDepth
	a.Parent, a.AdditionalDirectories, a.McpServers = old.Parent, r.AdditionalDirectories, r.McpServers
	a.PrioritySet = old.PrioritySet
	a.CostCeiling, a.TokenCeiling = old.CostCeiling, old.TokenCeiling
	a.QueuedPrompts = []wire.QueuedPrompt{{ID: a.ID, Text: r.Prompt, QueuedAt: a.CreatedAt,
		Attachments: []wire.Attachment{}, From: wire.PromptOriginApp}}
	a.WorksOn, a.RefsRevision = slices.Clone(old.WorksOn), old.RefsRevision
	a.UnresolvedRefs, a.RemovedWorkRefs = slices.Clone(old.UnresolvedRefs), slices.Clone(old.RemovedWorkRefs)
	a.LegacyRefScope = old.LegacyRefScope
}

// startAllowanceHandoff runs only after the predecessor's turn has unwound.
// The predecessor record owns the claim. A successor record is committed with
// its first prompt before the scheduler can see it.
func (d *Daemon) startAllowanceHandoff(id wire.UUID) {
	d.handoffMu.Lock()
	defer d.handoffMu.Unlock()
	a := d.Store.Agent(id)
	if handoffStatus(a) != wire.AllowanceHandoffStatusPending {
		return
	}
	h := a.AllowanceHandoff
	if next := d.Store.Agent(h.SuccessorID); next != nil {
		if next.HandoffDispatchStarted != nil && *next.HandoffDispatchStarted {
			d.reviewAllowanceHandoff(a, next)
		} else {
			d.live(next.ID).kick()
		}
		return
	}
	r, err := d.allowanceReplacementRequest(a)
	if err != nil {
		d.failAllowanceHandoff(a, err)
		return
	}
	if l := d.liveIfAny(id); l != nil {
		l.halt()
	}
	_, err = d.startFor(r, startedBy{owner: wire.SessionLabelOwnerPerson, agent: a.StartedByAgent, replaces: a})
	if err != nil {
		d.failAllowanceHandoff(a, err)
	}
}

func (d *Daemon) allowanceReplacementRequest(a *wire.Agent) (wire.StartRequest, error) {
	if a.Auto == nil || a.Levels == nil || a.Levels.Model == nil || a.Levels.Permission == nil ||
		len(a.StartOptions.ExtraArguments) != 0 {
		return wire.StartRequest{}, Invalid("The session has settings that Auto cannot transfer.")
	}
	for key := range a.StartOptions.Values {
		if _, mapped := a.Auto.Native.Options[key]; !mapped {
			return wire.StartRequest{}, Invalid("The session has settings that Auto cannot transfer.")
		}
	}
	if len(d.backgroundNow(a.ID)) != 0 {
		return wire.StartRequest{}, Invalid("The session still has background work.")
	}
	if why := d.capacityHold(); why != "" {
		return wire.StartRequest{}, Invalid("%s", why)
	}
	r := continuationStart(a, &a.AllowanceHandoff.SuccessorID)
	levels := d.carriedLevels(a)
	r.Levels, r.Sandbox = levels, a.SandboxOverride
	if a.EffectiveSandbox != nil && a.EffectiveSandbox.State == wire.SandboxStateOn {
		on := wire.SandboxChoiceOn
		r.Sandbox = &on
	}
	r.AdditionalDirectories, r.McpServers = a.AdditionalDirectories, a.McpServers
	return r, nil
}

// carriedLevels is the values a session that continues a's work starts with: a's own, so a
// chat on Approve for me stays on it. The less permissive of its levels and the Auto pick's
// wins, and the effective permissionMode rule caps it. Nil when a has no levels to carry.
func (d *Daemon) carriedLevels(a *wire.Agent) *wire.Levels {
	var levels wire.Levels
	switch {
	case a.Levels != nil:
		levels = *a.Levels
	case a.Auto != nil:
		levels = a.Auto.Levels
	default:
		return nil
	}
	if a.Auto != nil {
		if prior := a.Auto.Levels.Permission; prior != nil && (levels.Permission == nil ||
			permissionTightness(*prior) > permissionTightness(*levels.Permission)) {
			levels.Permission = prior
		}
	}
	if a.ClientPermission != nil && *a.ClientPermission != wire.ClientPermissionModeAlwaysApprove {
		levels.PermissionRequests = requestCards
	}
	return &levels
}

func (d *Daemon) setHandoffStatus(a *wire.Agent, status wire.AllowanceHandoffStatus) bool {
	h := *a.AllowanceHandoff
	h.Status = status
	if status == wire.AllowanceHandoffStatusAccepted && d.startedFromOf(logicalChild(a)) != nil {
		h.NoticePending = new(true)
	}
	return d.change(a.ID, func(a *wire.Agent) { a.AllowanceHandoff = &h }) != nil
}

func (d *Daemon) failAllowanceHandoff(a *wire.Agent, err error) {
	if !d.setHandoffStatus(a, wire.AllowanceHandoffStatusFailed) {
		return
	}
	_, message := errMessage(err)
	d.record(a.ID, runtimeNote("Could not continue in a new session. "+message))
	d.raiseAgentEnding(a.ID, a.State, a.EndedReason)
	d.workflowRunFinished(a.ID)
	d.agentEnded(a.ID)
}

const (
	firstOutputUnknown int32 = iota
	firstOutputSeen
	firstOutputNotLooked
)

// noteFirstOutput accepts a replacement at the first output of its first prompt (#8037):
// a message, a thought, a tool call or a card. The runtime has then taken the turn, so
// the predecessor is archived, the parent told and the link shown while the turn still
// runs. It looks at the record once a live; a session that is not a replacement still to
// be accepted is not looked at again.
func (l *live) noteFirstOutput() {
	if l.firstOutput.Load() != firstOutputUnknown {
		return
	}
	d := l.d
	a := d.Store.Agent(l.id)
	if a == nil || a.PredecessorID == nil || d.allowanceFirstTurnAccepted(a) {
		l.firstOutput.Store(firstOutputNotLooked)
		return
	}
	// Output before the first prompt went is not its answer.
	if a.HandoffDispatchStarted == nil || !*a.HandoffDispatchStarted {
		return
	}
	if !l.firstOutput.CompareAndSwap(firstOutputUnknown, firstOutputSeen) {
		return
	}
	// Archiving the predecessor and telling the parent wait for no runtime update.
	d.goJob("accept allowance continuation", func() {
		d.settleAllowanceFirstTurn(d.Store.Agent(l.id), true, false)
	})
}

// acceptedByOutput is whether the first prompt had output before its turn ended, so a
// stop or a later limit still leaves the replacement accepted.
func (l *live) acceptedByOutput() bool {
	return l.firstOutput.Load() == firstOutputSeen
}

func (d *Daemon) settleAllowanceFirstTurn(next *wire.Agent, accepted, refused bool) {
	if next == nil || next.PredecessorID == nil || d.allowanceFirstTurnAccepted(next) {
		return
	}
	d.handoffMu.Lock()
	defer d.handoffMu.Unlock()
	a := d.Store.Agent(*next.PredecessorID)
	if handoffStatus(a) != wire.AllowanceHandoffStatusPending {
		return
	}
	switch {
	case accepted:
		if d.setHandoffStatus(a, wire.AllowanceHandoffStatusAccepted) {
			d.finishAllowanceHandoff(a, next)
		}
	case refused || next.HandoffDispatchStarted == nil:
		if l := d.liveIfAny(next.ID); l != nil && len(d.backgroundNow(next.ID)) != 0 {
			d.reviewAllowanceHandoff(a, next)
			return
		}
		d.failAllowanceHandoff(a, Invalid("The replacement could not start its first turn."))
	default:
		d.reviewAllowanceHandoff(a, next)
	}
}

// Archiving a replacement after review leaves the predecessor available for a
// manual choice. The archive has already stopped the replacement's runtime.
func (d *Daemon) archiveUnacceptedReplacement(id wire.UUID) {
	next := d.Store.Agent(id)
	if next == nil || next.PredecessorID == nil || d.allowanceFirstTurnAccepted(next) {
		return
	}
	d.handoffMu.Lock()
	defer d.handoffMu.Unlock()
	old := d.Store.Agent(*next.PredecessorID)
	state := handoffStatus(old)
	if (state == wire.AllowanceHandoffStatusPending || state == wire.AllowanceHandoffStatusReview) &&
		old.AllowanceHandoff.SuccessorID == id {
		d.failAllowanceHandoff(old, Invalid("The replacement was archived."))
	}
}

func (d *Daemon) reviewAllowanceHandoff(a, next *wire.Agent) {
	if d.setHandoffStatus(a, wire.AllowanceHandoffStatusReview) {
		d.change(next.ID, func(a *wire.Agent) {
			a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonDaemonGone)
		})
		d.record(a.ID, runtimeNote("Check the replacement session before continuing. Its first turn may have started."))
	}
}

func (d *Daemon) finishAllowanceHandoff(a, next *wire.Agent) {
	if d.change(next.ID, func(a *wire.Agent) { a.HandoffAccepted = new(true) }) == nil {
		return
	}
	d.transferWorkflowRun(a.ID, next.ID)
	if parent, ok := d.Store.ParentOf(next.ID); ok {
		d.noticeReplacement(parent, a.ID, next.ID, next.RuntimeID)
	}
	d.goJob("tell remote parent about continuation", func() { d.sendReplacementNotice(a.ID) })
	d.raiseReplacement(a, next)
	if err := d.archive(a.ID); err != nil {
		log.Printf("allowance handoff %s: %v", a.ID, err)
	}
}

// The successor ID is also the stable handoff ID. If the daemon stopped between
// writing the event and archiving the predecessor, reuse that event on recovery.
func (d *Daemon) raiseReplacement(a, next *wire.Agent) {
	d.eventMu.Lock()
	raised := slices.ContainsFunc(d.eventList, func(e wire.Event) bool {
		return e.Name == "agent.replaced" && e.Details["handoff"] == string(next.ID)
	})
	d.eventMu.Unlock()
	if !raised {
		d.raiseAgentEvent("agent.replaced", a.ID, "continued on "+runtimeName(next.RuntimeID)+".", map[string]string{
			"handoff": string(next.ID), "successor": string(next.ID), "runtime": next.RuntimeID,
			"logical_child": string(logicalChild(a)), "host": d.ownHostID(),
		})
	}
}

func (d *Daemon) noticeReplacement(parent, previous, next wire.UUID, runtimeID string) bool {
	return d.changeAgent(parent, false, func(p *wire.Agent) {
		if slices.Contains(p.HandoffNoticeIDs, next) {
			return
		}
		p.HandoffNoticeIDs = append(slices.Clone(p.HandoffNoticeIDs), next)
		if len(p.HandoffNoticeIDs) > 128 {
			p.HandoffNoticeIDs = p.HandoffNoticeIDs[1:]
		}
		pushNotice(noticesOf(p), &wire.ParentNotice{ID: next, At: now(), About: previous,
			Change: wire.ParentNoticeChangeReplaced, RuntimeID: &runtimeID})
	}) != nil
}

func (d *Daemon) sendReplacementNotice(id wire.UUID) {
	a := d.Store.Agent(id)
	if a == nil || a.AllowanceHandoff == nil || a.AllowanceHandoff.NoticePending == nil || d.askControl.Load() == nil {
		return
	}
	next := d.Store.Agent(a.AllowanceHandoff.SuccessorID)
	key := logicalChild(a)
	from := d.startedFromOf(key)
	if next == nil || from == nil {
		return
	}
	r := wire.SessionEnded{Machine: from.Machine, Session: key, Starter: from.Agent,
		PredecessorID: &a.ID, SuccessorID: &next.ID, RuntimeID: &next.RuntimeID}
	raw, err := d.askWorkspaces(next.ID, sessionEndedMethod, r)
	if err != nil || string(raw) != "true" {
		return
	}
	d.changeAgent(id, false, func(a *wire.Agent) {
		h := *a.AllowanceHandoff
		h.NoticePending = nil
		a.AllowanceHandoff = &h
	})
}

func (d *Daemon) resumeReplacementNotices() {
	list := d.Store.PendingAllowanceHandoffs()
	for i := range list {
		a := &list[i]
		if a.AllowanceHandoff != nil && a.AllowanceHandoff.NoticePending != nil {
			d.sendReplacementNotice(a.ID)
		}
	}
}

func (d *Daemon) transferWorkflowRun(from, to wire.UUID) {
	d.workflowMu.Lock()
	defer d.workflowMu.Unlock()
	records := d.recordsLocked()
	for i := range records.Runs {
		run := &records.Runs[i]
		if run.AgentID != nil && *run.AgentID == from {
			run.AgentID = &to
			if parent, ok := records.RanBy[from]; ok {
				records.RanBy[to] = parent
			}
			d.saveRecordsLocked(false)
			return
		}
	}
}

func (d *Daemon) recoverAllowanceHandoffs() {
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		switch handoffStatus(&a) {
		case wire.AllowanceHandoffStatusPending:
			id := a.ID
			d.goJob("recover allowance continuation", func() { d.startAllowanceHandoff(id) })
		case wire.AllowanceHandoffStatusAccepted:
			if next := d.Store.Agent(a.AllowanceHandoff.SuccessorID); next != nil {
				d.finishAllowanceHandoff(&a, next)
			}
		case wire.AllowanceHandoffStatusFailed, wire.AllowanceHandoffStatusReview:
			// Nothing to do for these.
		}
	}
}

func (d *Daemon) allowanceSuccessor(a *wire.Agent) *wire.Agent {
	for range maxAllowanceReplacements {
		if handoffStatus(a) != wire.AllowanceHandoffStatusAccepted {
			break
		}
		next := d.Store.Agent(a.AllowanceHandoff.SuccessorID)
		if next == nil {
			break
		}
		a = next
	}
	return a
}

func replacementNotice(old, next wire.UUID, runtimeID string) string {
	return fmt.Sprintf("Session %s continued as %s on %s.", old, next, runtimeName(runtimeID))
}

// permissionTightness ranks a permission level, tightest highest: Bypass Permissions, Approve
// for me, Ask, Plan. An unknown level is the loosest.
func permissionTightness(v wire.PermissionLevel) int {
	switch v {
	case wire.PermissionLevelBypassPermissions:
		return 0
	case wire.PermissionLevelApproveForMe:
		return 1
	case wire.PermissionLevelAsk:
		return 2
	case wire.PermissionLevelPlan:
		return 3
	}
	return 0
}
