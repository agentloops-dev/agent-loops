package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	controlstore "github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Lane and issue lead targets (#8105, the data model of #7946): one lead for each target in a
// scope, the person's project, else the local folder. work/start-lead reserves the lead's
// session ID with the scope's authority before the start goes in the queue, so a competing
// start (from Work, a lane lead or Autopilot, in any folder of the project) gets the lead
// already there or queued, and a retry with the same request ID gets the same session. The
// authority is the control plane for a project joined to one, else a ledger in this root; the
// scope is the one project admission uses (admissionScope). Labels never grant, change or
// remove a lead.
//
// The move of the old leads (#8108, leadmigrate.go): each machine brings its old lead sessions
// in once, and the scope cuts over when every machine of it has. Until then a start here is
// deferred and the old start paths work as before; from then on the old paths are fenced (a
// start that is a lead's goes through the same reservation) and Autopilot reads and starts
// leads through these records.

// leadStarts are this machine's lead starts.
type leadStarts struct {
	// mu is held through one reservation and its start, so this machine's starts of the same
	// scope go one at a time; the authority settles a race with another machine.
	mu sync.Mutex
	// starting are the reserved sessions whose start is being made now: a pending reservation
	// of one of them is not released.
	flightMu sync.Mutex
	starting map[wire.UUID]bool
	// cut are the scopes this daemon saw cut over (#8108): an authority that cannot be reached
	// later does not open the old start paths again.
	cut map[string]bool
}

func (s *leadStarts) setCut(scope string) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	if s.cut == nil {
		s.cut = make(map[string]bool)
	}
	s.cut[scope] = true
}

func (s *leadStarts) wasCut(scope string) bool {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	return s.cut[scope]
}

func (s *leadStarts) setStarting(id wire.UUID, on bool) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	if s.starting == nil {
		s.starting = make(map[wire.UUID]bool)
	}
	if on {
		s.starting[id] = true
	} else {
		delete(s.starting, id)
	}
}

func (s *leadStarts) isStarting(id wire.UUID) bool {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	return s.starting[id]
}

func (d *Daemon) registerLeadTargets() {
	On(d, wire.CallWorkLead, func(_ context.Context, _ *Client, r wire.WorkLeadRequest) (wire.WorkLeadAnswer, error) {
		return d.workLead(r)
	})
	On(d, wire.CallWorkStartLead, func(_ context.Context, c *Client, r wire.WorkStartLeadRequest) (wire.WorkStartLead, error) {
		return d.workStartLead(&r, c.actor())
	})
	On(d, wire.CallWorkConfirmLead, func(_ context.Context, _ *Client, r wire.WorkConfirmLeadRequest) (wire.WorkLeadAnswer, error) {
		return d.workConfirmLead(r)
	})
	On(d, wire.CallWorkSetIssueLeadAutopilot, func(_ context.Context, _ *Client, r wire.WorkSetIssueLeadAutopilotRequest) (wire.WorkLeadAnswer, error) {
		return d.workSetIssueLeadAutopilot(r)
	})
}

func (d *Daemon) leadTargetsDir() string { return filepath.Join(d.Store.Loc.Root, "lead-targets") }

// leadCall runs one operation on the scope's authority. A link that fails, or no control plane
// to ask, is leadtargets.ErrUnavailable: the start is deferred, never made on a guess.
func (d *Daemon) leadCall(scope admissionScope, request leadtargets.Request) (leadtargets.Answer, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	ctx, cancel := context.WithTimeout(d.ctx, admissionPatience)
	defer cancel()
	request.Project = scope.project
	if !scope.remote {
		ledger := leadtargets.Ledger{
			// store-bounds: kind=document; count=1 per project or standalone folder; size=4MiB a record; age=until-deleted; applied=refused
			Store: controlstore.NewFolder(d.leadTargetsDir()),
			Key:   scope.key + ".json",
			Now:   nowFunc,
		}
		answer, err := ledger.Apply(ctx, d.Store.RootID, &request)
		if err != nil {
			return leadtargets.Answer{}, fmt.Errorf("%w: %v", leadtargets.ErrUnavailable, err)
		}
		return answer, nil
	}
	ask := d.askControl.Load()
	if ask == nil {
		return leadtargets.Answer{}, leadtargets.ErrUnavailable
	}
	data, err := (*ask)(ctx, wire.CallMachineLeadTargets.Name, request)
	if err != nil {
		return leadtargets.Answer{}, fmt.Errorf("%w: %v", leadtargets.ErrUnavailable, err)
	}
	var answer leadtargets.Answer
	if json.Unmarshal(data, &answer) != nil {
		return leadtargets.Answer{}, leadtargets.ErrUnavailable
	}
	return answer, nil
}

// leadSessionID is the session ID a start reserves: the same for the same request in the same
// scope, on any machine of the project, so a retry finds its session.
func (d *Daemon) leadSessionID(scope admissionScope, request wire.UUID) wire.UUID {
	sum := sha256.Sum256([]byte(scope.key + "/lead-target/" + strings.ToLower(string(request))))
	sum[6] = sum[6]&0x0f | 0x40
	sum[8] = sum[8]&0x3f | 0x80
	return wire.UUID(fmt.Sprintf("%X-%X-%X-%X-%X", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16]))
}

// leadTargetOf is the target as the ledger keeps it, or why it cannot be led: a kind that is not
// lane or issue, a ref not in the full form of that kind, or a target closed or not there.
func (d *Daemon) leadTargetOf(t wire.LeadTarget, starting bool) (leadtargets.Target, *wire.WorkLeadRefusal) {
	out := leadtargets.Target{Kind: t.Kind, Ref: t.Ref}
	ref, err := wire.ParseRef(t.Ref)
	if !out.Valid() || err != nil || ref.Type != t.Kind {
		return out, &wire.WorkLeadRefusal{Code: "invalid", Message: "A lead target is a lane or an issue, by its full ref (github:issue:owner/repo#12)."}
	}
	if !starting {
		return out, nil
	}
	snapshot, known := d.lineage().Snapshot(t.Ref)
	switch {
	case t.Kind == leadtargets.KindLane && (!known || snapshot.State == lineage.SnapshotDeleted):
		return out, &wire.WorkLeadRefusal{Code: "closed", Message: "The lane " + t.Ref + " is not there."}
	case known && snapshot.State != lineage.SnapshotOpen:
		return out, &wire.WorkLeadRefusal{Code: "closed", Message: t.Ref + " is " + snapshot.State + ": only an open target can have a new lead."}
	}
	return out, nil
}

func workLeadOf(l *leadtargets.Lead) wire.WorkLead {
	return wire.WorkLead{Target: wire.LeadTarget{Kind: l.Target.Kind, Ref: l.Target.Ref}, Session: wire.UUID(l.Session),
		Machine: l.Machine, State: wire.WorkLeadState(l.State), Version: l.Version, UpdatedAt: wire.DateOf(l.At)}
}

// workLead reads one target's lead, after this machine's leads of the scope are brought up to
// date.
func (d *Daemon) workLead(r wire.WorkLeadRequest) (wire.WorkLeadAnswer, error) {
	folder := store.FolderPath(r.Folder)
	if err := d.checkAdmissionFolder(folder); err != nil {
		return wire.WorkLeadAnswer{}, err
	}
	t, refused := d.leadTargetOf(r.Target, false)
	if refused != nil {
		return wire.WorkLeadAnswer{}, Invalid("work/lead: %s", refused.Message)
	}
	scope := d.admissionScope(folder)
	d.leads.mu.Lock()
	d.reconcileLeadScope(scope)
	d.leads.mu.Unlock()
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpLookup, Target: t})
	if err != nil {
		return wire.WorkLeadAnswer{}, &Error{Code: wire.FailureNotAllowed, Message: "The project's leads cannot be read now: " + err.Error()}
	}
	return workLeadAnswerOf(&answer), nil
}

// workLeadAnswerOf is work/lead's answer from the authority's.
func workLeadAnswerOf(answer *leadtargets.Answer) wire.WorkLeadAnswer {
	out := wire.WorkLeadAnswer{}
	if answer.Cutover {
		out.Cutover = optionalTrue(true)
	}
	if len(answer.Waiting) > 0 {
		out.WaitingFor = answer.Waiting
	}
	l := answer.Lead
	if l == nil {
		return out
	}
	if l.Session != "" {
		lead := workLeadOf(l)
		out.Lead = &lead
	}
	if l.Autopilot {
		out.Autopilot = optionalTrue(true)
	}
	for _, c := range l.Conflicts {
		out.Conflicts = append(out.Conflicts, wire.WorkLeadClaim{Session: wire.UUID(c.Session), Machine: c.Machine, State: wire.WorkLeadState(c.State)})
	}
	return out
}

func refusalOf(err error) *wire.WorkLeadRefusal {
	switch {
	case errors.Is(err, leadtargets.ErrFull):
		return &wire.WorkLeadRefusal{Code: "full", Message: fmt.Sprintf("The project has %d lead targets, the most it keeps, and each has a running lead, Autopilot on or two sessions to choose from. End a lead, turn Autopilot off for a target, or choose one session of a conflict, then start again.", leadtargets.MaxLeads)}
	case errors.Is(err, leadtargets.ErrUnavailable):
		return &wire.WorkLeadRefusal{Code: "unavailable", Message: "The project's leads cannot be reached now, so the start waits: nothing was reserved. Try again with the same request."}
	case errors.Is(err, leadtargets.ErrDeferred):
		return &wire.WorkLeadRefusal{Code: "deferred", Message: "A machine of the project has not brought its existing leads in yet, so the start waits: nothing was reserved. It can start when that machine is online again."}
	case errors.Is(err, leadtargets.ErrConflict):
		return &wire.WorkLeadRefusal{Code: "conflict", Message: "Two sessions claim this lead. Confirm the existing lead first; both sessions and their work stay."}
	}
	return &wire.WorkLeadRefusal{Code: "invalid", Message: "The lead cannot be started: " + err.Error()}
}

// workStartLead starts the target's lead, through its one reservation.
func (d *Daemon) workStartLead(r *wire.WorkStartLeadRequest, actor *wire.AuditActor) (wire.WorkStartLead, error) {
	folder := store.FolderPath(r.Folder)
	if err := d.checkAdmissionFolder(folder); err != nil {
		return wire.WorkStartLead{}, err
	}
	if !records.IsUUID(string(r.RequestId)) {
		return wire.WorkStartLead{Refusal: &wire.WorkLeadRefusal{Code: "invalid", Message: "requestId is a UUID."}}, nil
	}
	t, refused := d.leadTargetOf(r.Target, true)
	if refused != nil {
		return wire.WorkStartLead{Refusal: refused}, nil
	}
	return d.startLeadThrough(folder, r.Target, t, r.RequestId, d.leadStartRequest(r, folder, t),
		startedBy{owner: wire.SessionLabelOwnerPerson, actor: actor}, d.startFor)
}

// startLeadThrough is every lead start (work/start-lead, a fenced old start, Autopilot): it
// reserves the session ID for request with the scope's authority, then makes the start with
// start, unless the target has a lead already: then that lead comes back, started false.
func (d *Daemon) startLeadThrough(folder string, target wire.LeadTarget, t leadtargets.Target, request wire.UUID,
	req wire.StartRequest, by startedBy, start func(wire.StartRequest, startedBy) (wire.UUID, error)) (wire.WorkStartLead, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	scope := d.admissionScope(folder)
	session := d.leadSessionID(scope, request)

	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	// A pending reservation whose start was never made (this daemon stopped between the two)
	// is let go first, from what the queue and the session store say.
	d.reconcileLeadScope(scope)
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpReserve, Target: t,
		Session: string(session), Request: string(request)})
	if err == nil {
		err = answer.Err()
	}
	if err != nil {
		out := wire.WorkStartLead{Refusal: refusalOf(err)}
		if answer.Lead != nil {
			lead := workLeadOf(answer.Lead)
			out.Lead = &lead
		}
		return out, nil
	}
	lead := *answer.Lead
	if lead.Session != string(session) {
		// Another start holds the target: its lead, started or queued.
		out := workLeadOf(&lead)
		return wire.WorkStartLead{Lead: &out}, nil
	}
	if _, there := d.localLeadState(session); !there {
		d.leads.setStarting(session, true)
		req.RequestID = &request
		by.id, by.leadTarget = &session, &target
		_, err = start(req, by)
		d.leads.setStarting(session, false)
	}
	state, there := d.localLeadState(session)
	if !there {
		// Nothing was made: the reservation goes, so the target can be led.
		_, _ = d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSet, Target: t, Session: string(session), State: leadtargets.Ended})
		if err == nil {
			err = errors.New("the session was not made")
		}
		return wire.WorkStartLead{}, err
	}
	if set, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSet, Target: t, Session: string(session), State: state}); err == nil && set.Lead != nil {
		lead = *set.Lead
	} else {
		lead.State = state
	}
	out := workLeadOf(&lead)
	return wire.WorkStartLead{Lead: &out, Started: optionalTrue(true)}, nil
}

// leadStartRequest is the session's start: the caller's form, or one written from the target.
func (d *Daemon) leadStartRequest(r *wire.WorkStartLeadRequest, folder string, t leadtargets.Target) wire.StartRequest {
	s := wire.ForgeStart{Labels: []string{legacyLeadLabel}}
	if r.Start != nil {
		s = *r.Start
	} else {
		s.Prompt = "Lead this " + t.Kind + ": " + t.Ref
		if t.Kind == leadtargets.KindIssue {
			s.WorksOn = forgeWorkRefs(&wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: t.Ref}})
		}
	}
	runtime := autoRuntimeID
	if id := deref(r.RuntimeId); id != "" {
		runtime = id
	}
	return leadRequest(runtime, folder, &s)
}

// leadRequest is a lead's start from its form: the Lead persona says it is a lead (#9857).
func leadRequest(runtime, folder string, s *wire.ForgeStart) wire.StartRequest {
	r := helperRequest(runtime, folder, s.Prompt, "", nil, nil, s.Labels)
	r.WorksOn = s.WorksOn
	r.Persona = new(leadPersona)
	return r
}

// localLeadState is a reserved session's state from this machine's queue and session store:
// active when the session is there, queued when it or its start waits for a place, ended when
// it is archived; there is false when this machine has neither.
func (d *Daemon) localLeadState(id wire.UUID) (state string, there bool) {
	if a := d.Store.Agent(id); a != nil {
		switch a.State {
		case wire.AgentStateArchived:
			return leadtargets.Ended, true
		case wire.AgentStateQueued:
			return leadtargets.Queued, true
		case wire.AgentStateStarting, wire.AgentStateRunning, wire.AgentStateWaitingOnUser, wire.AgentStateFinished, wire.AgentStateStopped:
			// Nothing to do for these.
		}
		return leadtargets.Active, true
	}
	if d.findAdmissionStart(id) != nil {
		return leadtargets.Queued, true
	}
	return "", false
}

// reconcileLeadScope brings this machine's leads of the scope up to date with its queue and
// session store. A pending or queued lead whose start is neither in the queue nor a session,
// and not being made now, never started or was cancelled: it ends, and the target is free. A
// timeout alone never releases one. An active lead that is not here stays: its session may
// have moved, and the machine it moved to says so. Until this machine has brought its old
// leads in, it does that first (#8108). It says whether the scope has cut over; an authority
// that cannot be reached is not. The caller holds d.leads.mu.
func (d *Daemon) reconcileLeadScope(scope admissionScope) (cutover bool) {
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSnapshot})
	if err != nil {
		return false
	}
	for i := range answer.Leads {
		lead := &answer.Leads[i]
		id := wire.UUID(lead.Session)
		if !lead.Live() || d.leads.isStarting(id) {
			continue
		}
		state, there := d.localLeadState(id)
		switch {
		case !there && lead.State == leadtargets.Active:
			continue
		case !there:
			state = leadtargets.Ended
		case state == lead.State:
			continue
		}
		_, _ = d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSet, Target: lead.Target, Session: lead.Session, State: state})
	}
	// Until the cutover, and once more when this daemon first sees it, the old leads are
	// brought in again: an old start made after this machine's last import, before the
	// cutover fenced the old paths, is then in the records too. Each import changes nothing
	// the second time.
	if !answer.Imported || !answer.Cutover || !d.leads.wasCut(scope.key) {
		return d.importLegacyLeads(scope)
	}
	return true
}

// sweepLeadTargets reconciles the leads of each scope of this machine's folders, in the hourly
// sweep.
func (d *Daemon) sweepLeadTargets() {
	seen := map[string]bool{}
	d.leads.mu.Lock()
	defer d.leads.mu.Unlock()
	for _, entry := range d.Store.Folders() {
		scope := d.admissionScope(store.FolderPath(entry.Folder))
		if !seen[scope.key] {
			seen[scope.key] = true
			d.reconcileLeadScope(scope)
		}
	}
}

// leadMovedHere records that a lead session moved to this machine: the target keeps its session
// ID, and its machine is this one now.
func (d *Daemon) leadMovedHere(id wire.UUID) {
	a := d.Store.Agent(id)
	if a == nil || a.LeadTarget == nil {
		return
	}
	t := leadtargets.Target{Kind: a.LeadTarget.Kind, Ref: a.LeadTarget.Ref}
	state, _ := d.localLeadState(id)
	scope := d.admissionScope(folderPath(a))
	if _, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpSet, Target: t, Session: string(id), State: state, Moved: true}); err != nil {
		d.record(id, runtimeNote("The project's leads could not be told that this lead moved here: "+err.Error()))
	}
}
