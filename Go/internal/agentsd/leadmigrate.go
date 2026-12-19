package agentsd

import (
	"cmp"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The move of the old leads and of Autopilot to the lead target records (#8108, the data model
// of #7946, "Autopilot and migration"). An old lead is a session labelled lead that works on an
// issue. Each machine brings its old leads of a scope in once (importLegacyLeads), with their
// session IDs, runtimes, links, queued work and transcripts as they are: only the record of who
// leads the issue is new. When every machine of the scope has, the scope cuts over. From then
// on the old start paths are fenced (fencedLeadStart), and Autopilot reads and starts leads
// through the records (autopilotTargets). A second claim on a target is kept as a conflict, with
// both sessions, until a person confirms one lead (work/confirm-lead).

// legacyLeadLabel is the label that named a lead before the Lead persona did (#9857). The daemon
// reads it only to bring an old lead in (legacyLeadOf) and to know an older client's lead start
// (leadStartTarget). A lead's start still gets it, for the clients that tell a lead by it until
// #9860; #9848 drops it.
const legacyLeadLabel = "lead"

func isLegacyLeadLabel(label string) bool { return strings.EqualFold(label, legacyLeadLabel) }

// leadStartTarget is the issue a lead start leads: a start with the Lead persona, or an older
// client's start labelled lead, that works on an issue. ok is false for any other start.
func leadStartTarget(r *wire.StartRequest) (wire.LeadTarget, bool) {
	if deref(r.Persona) != leadPersona && !slices.ContainsFunc(r.Labels, isLegacyLeadLabel) {
		return wire.LeadTarget{}, false
	}
	for _, ref := range r.WorksOn {
		if ref.Key.ItemKind == "issue" {
			t := wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: refNode(&ref).Ref}
			return t, leadtargets.Target{Kind: t.Kind, Ref: t.Ref}.Valid()
		}
	}
	return wire.LeadTarget{}, false
}

// legacyLeadOf is the issue an old lead session leads; ok is false for a session that is not
// one, or that work/start-lead started (it is in the records already). An old lead has the Lead
// persona or, made before it had one, the label lead.
func legacyLeadOf(a *wire.Agent) (leadtargets.Target, bool) {
	if a.LeadTarget != nil || !isLead(a) && !hasSessionLabel(a, legacyLeadLabel) {
		return leadtargets.Target{}, false
	}
	t := leadtargets.Target{Kind: leadtargets.KindIssue, Ref: autopilotLaneRef(a)}
	return t, t.Valid()
}

// legacyLeads are this machine's old leads of the scope, by target: the live ones, the oldest
// first (it was there before the others, so it is the lead until a person says another is), or,
// for a target with none, the newest archived one within the time an ended lead is kept.
func (d *Daemon) legacyLeads(scope admissionScope) map[leadtargets.Target][]wire.Agent {
	live := map[leadtargets.Target][]wire.Agent{}
	archived := map[leadtargets.Target]wire.Agent{}
	oldest := wire.DateOf(time.Now().Add(-leadtargets.KeptEnded))
	for _, entry := range d.Store.Folders() {
		folder := store.FolderPath(entry.Folder)
		if d.admissionScope(folder).key != scope.key {
			continue
		}
		for _, a := range d.Store.AgentsIn(folder) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
			t, ok := legacyLeadOf(&a)
			switch {
			case !ok:
			case a.State != wire.AgentStateArchived:
				live[t] = append(live[t], a)
			case a.LastActivityAt >= oldest && a.CreatedAt > archived[t].CreatedAt:
				archived[t] = a
			}
		}
	}
	for t, a := range archived { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if len(live[t]) == 0 {
			live[t] = []wire.Agent{a}
		}
	}
	for _, sessions := range live {
		slices.SortFunc(sessions, func(a, b wire.Agent) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	}
	return live
}

// importLegacyLeads brings this machine's old leads of the scope in (legacyLeads), then says so
// to the authority; it says whether the scope has cut over. Nothing is marked when the
// authority cannot be reached: the next reconcile tries again, and each import changes nothing
// the second time. The caller holds d.leads.mu.
func (d *Daemon) importLegacyLeads(scope admissionScope) bool {
	byTarget := d.legacyLeads(scope)
	targets := make([]leadtargets.Target, 0, len(byTarget))
	for t := range byTarget {
		targets = append(targets, t)
	}
	slices.SortFunc(targets, func(a, b leadtargets.Target) int { return cmp.Compare(a.Ref, b.Ref) })
	var entries []leadtargets.ImportEntry
	for _, t := range targets {
		for i := range byTarget[t] {
			a := &byTarget[t][i]
			state, _ := d.localLeadState(a.ID)
			entries = append(entries, leadtargets.ImportEntry{Target: t, Session: string(a.ID), State: state})
		}
	}
	for batch := range slices.Chunk(entries, leadtargets.MaxMigrationBatch) {
		results, err := d.importLeadBatch(scope, batch)
		if err != nil {
			return false
		}
		for i, result := range results {
			entry := batch[i]
			switch {
			case result.Refusal != "":
				log.Printf("lead targets: %s: lead %s not brought in: %s", entry.Target.Ref, entry.Session, result.Refusal)
			case result.Holder && entry.State != leadtargets.Ended:
				target := wire.LeadTarget{Kind: entry.Target.Kind, Ref: entry.Target.Ref}
				d.change(wire.UUID(entry.Session), func(a *wire.Agent) {
					if a.State != wire.AgentStateArchived {
						a.LeadTarget = &target
					}
				})
			}
		}
	}
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpImported})
	if err != nil || answer.Err() != nil {
		return false
	}
	if answer.Cutover {
		d.leads.setCut(scope.key)
	}
	return answer.Cutover
}

// importLeadBatch uses single-entry calls when an older control plane refuses the operation.
func (d *Daemon) importLeadBatch(scope admissionScope, entries []leadtargets.ImportEntry) ([]leadtargets.ImportResult, error) {
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpImportMany, Imports: entries})
	if err != nil {
		return nil, err
	}
	if scope.remote && answer.Refusal == leadtargets.RefusalInvalid {
		results := make([]leadtargets.ImportResult, len(entries))
		for i, entry := range entries {
			a, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpImport, Target: entry.Target,
				Session: entry.Session, State: entry.State})
			if err != nil {
				return nil, err
			}
			results[i] = leadtargets.ImportResult{Refusal: a.Refusal, Holder: a.Lead != nil && a.Lead.Session == entry.Session}
		}
		return results, nil
	}
	if err := answer.Err(); err != nil {
		return nil, err
	}
	if len(answer.Imports) != len(entries) {
		return nil, leadtargets.ErrUnavailable
	}
	return answer.Imports, nil
}

// scopeCutOver says whether the scope has cut over, from the authority, else from what this
// daemon saw before (an authority that cannot be reached does not undo a cutover).
func (d *Daemon) scopeCutOver(scope admissionScope) bool {
	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	if d.reconcileLeadScope(scope) {
		d.leads.setCut(scope.key)
		return true
	}
	return d.leads.wasCut(scope.key)
}

// fencedLeadStart is an old lead start (Start lead from an older client, start_session, any
// start labelled lead that works on an issue) once its scope has cut over: it goes through the
// target's one reservation, and the lead already there or queued is the answer. handled is false
// for a start that is not a lead's, or one in a scope that has not cut over: it is made as
// before.
func (d *Daemon) fencedLeadStart(r *wire.StartRequest, by startedBy) (id wire.UUID, handled bool, err error) {
	target, ok := leadStartTarget(r)
	if !ok {
		return "", false, nil
	}
	folder := store.FolderPath(r.Cwd)
	scope := d.admissionScope(folder)
	if !d.scopeCutOver(scope) {
		return "", false, nil
	}
	request := store.NewUUID()
	if r.RequestID != nil {
		request = *r.RequestID
	}
	out, err := d.startLeadThrough(folder, target, leadtargets.Target{Kind: target.Kind, Ref: target.Ref}, request, *r, by, d.startFor)
	switch {
	case err != nil:
		return "", true, err
	case out.Refusal != nil:
		return "", true, &Error{Code: wire.FailureNotAllowed, Message: out.Refusal.Message}
	case out.Lead == nil:
		return "", true, &Error{Code: CodeInternal, Message: "The lead was not started."}
	}
	return out.Lead.Session, true, nil
}

// workConfirmLead is Confirm existing lead: session becomes the target's one lead.
func (d *Daemon) workConfirmLead(r wire.WorkConfirmLeadRequest) (wire.WorkLeadAnswer, error) {
	folder := store.FolderPath(r.Folder)
	if err := d.checkAdmissionFolder(folder); err != nil {
		return wire.WorkLeadAnswer{}, err
	}
	t, refused := d.leadTargetOf(r.Target, false)
	if refused != nil {
		return wire.WorkLeadAnswer{}, Invalid("work/confirm-lead: %s", refused.Message)
	}
	scope := d.admissionScope(folder)
	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	before, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpLookup, Target: t})
	if err != nil {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: "The project's leads cannot be reached now: " + err.Error()}
	}
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpConfirm, Target: t, Session: string(r.Session)})
	if err != nil {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: "The project's leads cannot be reached now: " + err.Error()}
	}
	if answer.Refusal != "" {
		return wire.WorkLeadAnswer{}, Invalid("work/confirm-lead: %s neither leads nor claims %s.", r.Session, t.Ref)
	}
	// The session that led before, when it is here and is not the one confirmed, no longer
	// holds the target; the one confirmed, when it is here, does.
	if prev := before.Lead; prev != nil && prev.Session != "" && wire.UUID(prev.Session) != r.Session {
		if a := d.Store.Agent(wire.UUID(prev.Session)); a != nil && a.LeadTarget != nil {
			d.change(a.ID, func(a *wire.Agent) { a.LeadTarget = nil })
		}
	}
	if a := d.Store.Agent(r.Session); a != nil && a.LeadTarget == nil {
		target := r.Target
		d.change(a.ID, func(a *wire.Agent) { a.LeadTarget = &target })
	}
	return d.leadAnswerLocked(scope, t)
}

// workSetIssueLeadAutopilot records the person's choice whether Autopilot may start and restart
// the issue's lead.
func (d *Daemon) workSetIssueLeadAutopilot(r wire.WorkSetIssueLeadAutopilotRequest) (wire.WorkLeadAnswer, error) {
	folder := store.FolderPath(r.Folder)
	if err := d.checkAdmissionFolder(folder); err != nil {
		return wire.WorkLeadAnswer{}, err
	}
	t, refused := d.leadTargetOf(r.Target, false)
	if refused != nil {
		return wire.WorkLeadAnswer{}, Invalid("work/set-issue-lead-autopilot: %s", refused.Message)
	}
	if t.Kind != leadtargets.KindIssue {
		return wire.WorkLeadAnswer{}, Invalid("work/set-issue-lead-autopilot: Autopilot starts issue leads; a lane's lead starts by request.")
	}
	scope := d.admissionScope(folder)
	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpEnroll, Target: t, Autopilot: r.Autopilot})
	if err != nil {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: "The project's leads cannot be reached now: " + err.Error()}
	}
	if answer.Refusal != "" {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: refusalOf(answer.Err()).Message}
	}
	d.autopilotHear(&wire.Event{Name: "forge.changed"})
	return d.leadAnswerLocked(scope, t)
}

// leadAnswerLocked is work/lead's answer for the target. The caller holds d.leads.mu.
func (d *Daemon) leadAnswerLocked(scope admissionScope, t leadtargets.Target) (wire.WorkLeadAnswer, error) {
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpLookup, Target: t})
	if err != nil {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: "The project's leads cannot be read now: " + err.Error()}
	}
	return workLeadAnswerOf(&answer), nil
}

// autopilotTargets is the folder's scope's issue leads by ref, for Autopilot, once the scope has
// cut over; cut is false before. On the first run after the cutover, this machine brings in the
// old Autopilot's open work, the epics of next (forge/next with level epic), as targets
// Autopilot may lead; a person's own choice on one stays. An error is an authority that cannot
// be reached: Autopilot starts no lead then, as it cannot know who leads what.
func (d *Daemon) autopilotTargets(folder string, next []wire.ForgeNextRow) (map[string]leadtargets.Lead, bool, error) {
	scope := d.admissionScope(folder)
	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	if !d.reconcileLeadScope(scope) {
		if d.leads.wasCut(scope.key) {
			return nil, true, leadtargets.ErrUnavailable
		}
		return nil, false, nil
	}
	d.leads.setCut(scope.key)
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSnapshot, All: true})
	if err != nil {
		return nil, true, err
	}
	if !answer.Scheduled {
		if err := d.enrollAutopilotTargets(scope, next); err != nil {
			return nil, true, err
		}
		scheduled, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpScheduled})
		if err != nil {
			return nil, true, err
		}
		if err := scheduled.Err(); err != nil {
			return nil, true, err
		}
		if answer, err = d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSnapshot, All: true}); err != nil {
			return nil, true, err
		}
	}
	out := make(map[string]leadtargets.Lead, len(answer.Leads))
	for i := range answer.Leads {
		l := &answer.Leads[i]
		if l.Target.Kind == leadtargets.KindIssue {
			out[l.Target.Ref] = *l
		}
	}
	return out, true, nil
}

func (d *Daemon) enrollAutopilotTargets(scope admissionScope, next []wire.ForgeNextRow) error {
	targets := make([]leadtargets.Target, 0, len(next))
	for i := range next {
		t := leadtargets.Target{Kind: leadtargets.KindIssue, Ref: next[i].Item.Node.Ref}
		if t.Valid() {
			targets = append(targets, t)
		}
	}
	for batch := range slices.Chunk(targets, leadtargets.MaxMigrationBatch) {
		answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpEnrollMany, Targets: batch})
		if err != nil {
			return err
		}
		if scope.remote && answer.Refusal == leadtargets.RefusalInvalid {
			for _, t := range batch {
				if _, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpEnroll, Target: t,
					Autopilot: true, Imported: true}); err != nil {
					return err
				}
			}
			continue
		}
		if err := answer.Err(); err != nil {
			return err
		}
	}
	return nil
}

// autopilotTargetEpicOf is autopilotEpicOf after the cutover: the epic's lead is its target's,
// and its last lead the target's last session. A lead here that stalled is archived and its
// target let go, to be replaced, unless the epic is capped or over budget; a lead on another
// machine is that machine's to judge.
func (d *Daemon) autopilotTargetEpicOf(folder string, r wire.ForgeNextRow, rec leadtargets.Lead, ledger []wire.LineageCostNode, //nolint:gocritic // hugeParam: callers pass values that have no address
	restarts map[string][]wire.Date, at wire.Date) autopilotEpic {
	e := autopilotEpic{row: r, led: rec.Live(), conflict: len(rec.Conflicts) > 0}
	e.over = autopilotOverBudget(ledger, r.Item.Node)
	if rec.Session == "" {
		return e
	}
	e.prev = wire.UUID(rec.Session)
	a := d.Store.Agent(e.prev)
	if a != nil && a.State != wire.AgentStateArchived && e.led {
		e.lead = &wire.ForgeLead{Session: a.ID, Title: a.Title, State: a.State}
	} else if e.led {
		e.lead = &wire.ForgeLead{Session: e.prev, State: wire.AgentStateRunning}
	}
	e.capped = len(restarts[r.Item.Node.Ref]) >= autopilotMostRestarts
	if e.led && a != nil && !e.conflict && !e.capped && e.over == "" && autopilotStalled(a, at) {
		if err := d.archiveBy(a.ID, wire.AgentArchivedReasonByAgent); err != nil {
			log.Printf("autopilot: %s: lead %s not archived: %v", folder, a.ID, err)
			return e
		}
		scope := d.admissionScope(folder)
		d.leads.mu.Lock()
		_, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSet, Target: rec.Target, Session: rec.Session, State: leadtargets.Ended})
		d.leads.mu.Unlock()
		if err == nil {
			e.led, e.lead = false, nil
		}
	}
	return e
}

// autopilotStartTarget starts the epic's lead through its target's one reservation, within the
// folder's limits. started is false when another start (Work, a lane lead, another machine)
// holds the target: id is that lead.
func (d *Daemon) autopilotStartTarget(folder string, epic *wire.ForgeItem, before wire.UUID) (id wire.UUID, started bool, err error) {
	target := wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: epic.Node.Ref}
	return autopilotLeadResult(d.startAutopilotIssueLead(folder, target, autopilotLeadRequest(folder, *epic, before)))
}

func (d *Daemon) startAutopilotIssueLead(folder string, target wire.LeadTarget, r wire.StartRequest) (wire.WorkStartLead, error) { //nolint:gocritic // hugeParam: callers pass values that have no address
	t := leadtargets.Target{Kind: target.Kind, Ref: target.Ref}
	return d.startLeadThrough(folder, target, t, store.NewUUID(), r,
		startedBy{owner: wire.SessionLabelOwnerAgent}, func(r wire.StartRequest, by startedBy) (wire.UUID, error) {
			return d.startWithinLimitsBy(folder, &r, by)
		})
}

func autopilotLeadResult(out wire.WorkStartLead, err error) (id wire.UUID, started bool, refused error) {
	switch {
	case err != nil:
		return "", false, err
	case out.Refusal != nil:
		return "", false, Invalid("%s", out.Refusal.Message)
	case out.Lead == nil:
		return "", false, Invalid("the lead was not started")
	}
	return out.Lead.Session, out.Started != nil && *out.Started, nil
}
