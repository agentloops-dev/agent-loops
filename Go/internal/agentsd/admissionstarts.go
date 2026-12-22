package agentsd

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type pendingAdmissionStart struct {
	ID      wire.UUID              `json:"id"`
	At      time.Time              `json:"at"`
	Request wire.StartRequest      `json:"request"`
	Starter *wire.UUID             `json:"starter,omitempty"`
	Owner   wire.SessionLabelOwner `json:"owner"`
	Actor   *wire.AuditActor       `json:"actor,omitempty"`
	// LeadTarget is what the session leads, when work/start-lead reserved it (#8105).
	LeadTarget *wire.LeadTarget `json:"leadTarget,omitempty"`
	ProjectRun *projectRunStart `json:"projectRun,omitempty"`
	// Wait is why it waits, as the last reservation answered: what its row says while it
	// is open (#8343). Empty until a reservation has answered.
	Wait string `json:"wait,omitempty"`
	// The host stores the payload before it sends the reservation. A lost response
	// leaves an intent which can retry with the same ID.
}

const pendingStartMostBytes = 1 << 20

func (d *Daemon) admissionStartID(request wire.UUID) wire.UUID {
	sum := sha256.Sum256([]byte(d.Store.RootID + "/session-admission/" + strings.ToLower(string(request))))
	sum[6] = sum[6]&0x0f | 0x80
	sum[8] = sum[8]&0x3f | 0x80
	// Upper case, as the store keys and the wire write every session ID (#8080): the file
	// name and the ID inside it then agree on a case-sensitive disk.
	return wire.UUID(fmt.Sprintf("%X-%X-%X-%X-%X", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16]))
}

func (d *Daemon) admissionStartPath(id wire.UUID) string {
	return filepath.Join(d.admissionDir(), "starts", string(id)+".json")
}

// admissionCancelPath is where a start cancelled with no answer from the control plane
// waits until the ledger has been told (#8344). It is out of starts/, so no list shows it
// and no retry starts it.
func (d *Daemon) admissionCancelPath(id wire.UUID) string {
	return filepath.Join(d.admissionDir(), "cancels", string(id)+".json")
}

// keepAdmissionCancel moves a pending start's intent to cancels/, under the admission
// mutex. At the bound it is removed with no note: the ledger keeps that start until its
// project's queue is cleared, as it does for a machine that never comes back.
func (d *Daemon) keepAdmissionCancel(id wire.UUID) error {
	path := d.admissionCancelPath(id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// store-bounds: kind=document; count=1000 cancels a machine; size=1MiB a record; age=until-deleted; applied=on write
	if entries, err := os.ReadDir(dir); err != nil || len(entries) >= sessionadmission.MaxStarts {
		return os.Remove(d.admissionStartPath(id))
	}
	return os.Rename(d.admissionStartPath(id), path)
}

// sendAdmissionCancels tells the ledger of each start cancelled while the control plane
// did not answer, and forgets it once the ledger has its answer (#8344).
func (d *Daemon) sendAdmissionCancels() {
	dir := filepath.Join(d.admissionDir(), "cancels")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if d.going() {
			return
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		data, readErr := os.ReadFile(path)
		var start pendingAdmissionStart
		if err != nil || !info.Mode().IsRegular() || info.Size() > pendingStartMostBytes || readErr != nil ||
			json.Unmarshal(data, &start) != nil || string(start.ID)+".json" != entry.Name() {
			_ = os.Remove(path)
			continue
		}
		d.admission.mu.Lock()
		_, err = d.admissionCall(d.admissionScope(store.FolderPath(start.Request.Cwd)), sessionadmission.Request{
			Operation:   sessionadmission.Cancel,
			Reservation: sessionadmission.Reserve{Session: string(start.ID), Token: string(start.ID)},
		})
		if !sessionadmission.LinkLost(err) && !errors.Is(err, sessionadmission.ErrUnavailable) {
			_ = os.Remove(path)
		}
		d.admission.mu.Unlock()
	}
}

// reserveStart is called under the admission mutex. It writes the host intent before
// reserving both places. If a place is full, the ledger allocates a pending start.
func (d *Daemon) reserveStart(folder string, pending *pendingAdmissionStart, retry bool) (bool, error) {
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return false, err
	}
	// A lost control link is a wait, not a failure: the intent is kept below and the
	// start tries again when the link is back (#8224).
	linkLost := false
	if _, err := d.admissionReady(folder, scope, state); sessionadmission.LinkLost(err) {
		linkLost = true
	} else if err != nil {
		return true, err
	}
	path := d.admissionStartPath(pending.ID)
	if retry {
		if _, err := os.Stat(path); err != nil {
			return true, sessionadmission.ErrStale
		}
	}
	data, err := json.Marshal(*pending)
	if err != nil {
		return true, err
	}
	if len(data) > pendingStartMostBytes {
		return true, sessionadmission.ErrUnavailable
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return true, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			return true, err
		}
		if len(entries) >= sessionadmission.MaxStarts {
			return true, sessionadmission.ErrQueue
		}
	}
	if err := writePendingIntent(path, data); err != nil {
		return true, err
	}
	if linkLost {
		d.notePendingWait(path, *pending, sessionadmission.ErrNotConnected, retry)
		return true, sessionadmission.ErrNotConnected
	}
	token := string(pending.ID)
	state.Claims[pending.ID] = admissionIntent{Total: token, Working: token, WorkingAt: pending.At}
	// Pending starts consume only the separate queue. Reserve the durable claim
	// intent once the ledger has confirmed admission, before writing the session.
	// A person's start never waits: no hold, no queue, past the limits (#8341).
	person := pending.byPerson()
	hold := ""
	switch {
	case person:
	case d.capacityHold() != "":
		hold = sessionadmission.ErrMachine.Error()
	case d.broadcastStartHold(folder, pending.Request.Priority != nil && *pending.Request.Priority == wire.SessionPriorityHigh) != "":
		hold = sessionadmission.ErrWorkflow.Error()
	}
	_, err = d.admissionReserve(scope, &sessionadmission.Reserve{
		Session: token, Token: token, At: pending.At, Total: true, Working: true, Queue: !person, Hold: hold,
		Override: person,
	})
	if err != nil {
		return true, d.unreservedStart(path, pending, err, retry)
	}
	if err := d.saveAdmissionState(scope, state); err != nil {
		return true, err
	}
	return true, nil
}

// unreservedStart is what a pending start's refused reservation leaves: refused at the
// total (#8542) or with no place in the queue, the intent goes, and a start that waited has
// its row taken away (#9007); a wait keeps the intent and says why.
func (d *Daemon) unreservedStart(path string, pending *pendingAdmissionStart, err error, retry bool) error {
	switch {
	case errors.Is(err, sessionadmission.ErrTotal):
		_ = os.Remove(path)
		if retry {
			d.dropRefusedStart(*pending)
		}
		return &Error{Code: wire.FailureNotAllowed, Message: err.Error() + "."}
	case errors.Is(err, sessionadmission.ErrQueue):
		_ = os.Remove(path)
		if retry {
			d.pendingStartGone(pending.ID)
		}
	case pendingStartWait(err):
		d.notePendingWait(path, *pending, err, retry)
	}
	return err
}

// writePendingIntent writes one pending start's intent: reserveStart bounds their count.
func writePendingIntent(path string, data []byte) error {
	// store-bounds: kind=document; count=1000 pending intents a machine; size=1MiB a record; age=until-deleted; applied=on write
	return store.WriteAtomically(path, data, 0o600)
}

// notePendingWait keeps why a pending start waits in its intent, written again only when
// the words change, so its row says it with no call to the ledger (#8343). A retry tells
// the clients; a first start's caller tells them with the new row.
func (d *Daemon) notePendingWait(path string, pending pendingAdmissionStart, err error, retry bool) { //nolint:gocritic // hugeParam: the body changes its own copy
	wait := pendingWaitWords(err)
	if pending.Wait == wait {
		return
	}
	pending.Wait = wait
	data, err := json.Marshal(pending)
	if err != nil || len(data) > pendingStartMostBytes {
		return
	}
	if writePendingIntent(path, data) != nil {
		return
	}
	if retry {
		d.tellChanged(pending.compatibilityRow(), nil)
	}
}

// byPerson is a start that a person made in the window, the Remote or the web page: no
// agent started it, and its labels are a person's (#8341). The host decides it from its own
// record of the call, never from a field the caller sends. Helpers (an agent's
// start_session, a lead, Autopilot, a workflow) are owned by an agent.
func (p *pendingAdmissionStart) byPerson() bool {
	return p.Starter == nil && p.Owner == wire.SessionLabelOwnerPerson
}

// dropRefusedStart takes away the row of a start that waited from before #8542 and is
// refused now at the total limit, and ends the waits on it: it will never run.
func (d *Daemon) dropRefusedStart(pending pendingAdmissionStart) { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	d.pendingStartGone(pending.ID)
	d.goAfterTurn("close waits", func() { d.closeWaits(pending.ID, wire.WaitEndingHow{Gone: &struct{}{}}) })
}

// pendingStartGone tells the clients that a pending start's row went (#9007): live by
// agent/removed, and in the store's removal log for a client that was away, so its next
// catch-up names it.
func (d *Daemon) pendingStartGone(id wire.UUID) {
	d.Store.NoteGone(id)
	Broadcast(d, wire.NotifyAgentRemoved, wire.AgentRemovedNotification{AgentID: id})
}

// pendingStartWait is a start that waits and tries again. The total limit is a refusal,
// not a wait (#8542).
func pendingStartWait(err error) bool {
	return errors.Is(err, sessionadmission.ErrWorking) ||
		errors.Is(err, sessionadmission.ErrMachine) || errors.Is(err, sessionadmission.ErrWorkflow) ||
		sessionadmission.LinkLost(err)
}

func (d *Daemon) admissionPendingStarts() []pendingAdmissionStart {
	dir := filepath.Join(d.admissionDir(), "starts")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pending []pendingAdmissionStart
	for _, entry := range entries {
		if entry.Type() != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > pendingStartMostBytes {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		var start pendingAdmissionStart
		if err == nil && json.Unmarshal(data, &start) == nil && string(start.ID)+".json" == entry.Name() {
			pending = append(pending, start)
		}
	}
	slices.SortFunc(pending, func(a, b pendingAdmissionStart) int {
		left := wire.Agent{ID: a.ID, Priority: a.Request.Priority, CreatedAt: wire.DateOf(a.At)}
		right := wire.Agent{ID: b.ID, Priority: b.Request.Priority, CreatedAt: wire.DateOf(b.At)}
		if diff := priorityRank(&left) - priorityRank(&right); diff != 0 {
			return diff
		}
		if diff := a.At.Compare(b.At); diff != 0 {
			return diff
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return pending
}

func (d *Daemon) retryAdmissionStart(start pendingAdmissionStart) error { //nolint:gocritic // hugeParam: the body calls a pointer method on its own copy
	a := d.Store.Agent(start.ID)
	if a != nil && !legacyPendingStart(a) {
		_ = os.Remove(d.admissionStartPath(start.ID))
		return nil
	}
	// A person's start queued before #8341 goes at once, as a new one does.
	if !start.byPerson() {
		if d.capacityHold() != "" {
			return &Error{Code: wire.FailureNotAllowed, Message: "Waiting for machine capacity."}
		}
		folder := store.FolderPath(start.Request.Cwd)
		if why := d.broadcastStartHold(folder, start.Request.Priority != nil && *start.Request.Priority == wire.SessionPriorityHigh); why != "" {
			return &Error{Code: wire.FailureNotAllowed, Message: why}
		}
	}
	_, err := d.startFor(start.Request, startedBy{agent: start.Starter, owner: start.Owner, actor: start.Actor, pending: &start, queued: a,
		leadTarget: start.LeadTarget})
	return err
}

func (d *Daemon) findAdmissionStart(id wire.UUID) *pendingAdmissionStart {
	if !records.IsUUID(string(id)) {
		return nil
	}
	path := d.admissionStartPath(id)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > pendingStartMostBytes {
		return nil
	}
	data, err := os.ReadFile(path)
	var start pendingAdmissionStart
	if err != nil || json.Unmarshal(data, &start) != nil || start.ID != id {
		return nil
	}
	return &start
}

// pendingStartNamed is the pending start whose ID is name, in any case, or nil (#8080).
func (d *Daemon) pendingStartNamed(name string) *pendingAdmissionStart {
	for _, id := range []string{name, strings.ToUpper(name), strings.ToLower(name)} {
		if start := d.findAdmissionStart(wire.UUID(id)); start != nil {
			return start
		}
	}
	return nil
}

// compatibilityRow lets clients using agents/list read pending starts without
// putting them in the live session store or the total count. Opened, it is a queued
// session (#8343): its prompt is its one queued prompt, with Send Now and Cancel, and
// capacityWait says why it waits, as a session's turn that waits for a place says it.
func (p pendingAdmissionStart) compatibilityRow() wire.Agent { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	t := wire.DateOf(p.At)
	prompt := firstPrompt(&p.Request, t)
	// The start's own ID: the same prompt on every read, so Cancel names it (#8343).
	prompt.ID = p.ID
	wait := p.Wait
	if wait == "" {
		wait = "waiting for a place"
	}
	return wire.Agent{ID: p.ID, Cwd: p.Request.Cwd, RuntimeID: p.Request.RuntimeID,
		Title: new(titleFrom(p.Request.Prompt)), State: wire.AgentStateQueued,
		CreatedAt: t, LastActivityAt: t, StartedByAgent: p.Starter, PrioritySet: p.Request.Priority,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{},
		StartOptions:  wire.StartOptions{Values: map[string]wire.JSONValue{}, ExtraArguments: []string{}},
		QueuedPrompts: []wire.QueuedPrompt{prompt}, CapacityWait: &wait,
	}
}

// pendingWaitWords is why a pending start waits, from its reservation's answer: the
// words a turn that waits for a place shows (claimTurn), or the cause of a lost link.
func pendingWaitWords(err error) string {
	for _, wait := range []error{sessionadmission.ErrWorking,
		sessionadmission.ErrMachine, sessionadmission.ErrWorkflow} {
		if errors.Is(err, wait) {
			return wait.Error()
		}
	}
	return sessionadmission.Why(err)
}

func (d *Daemon) identifyAdmissionStart(a *wire.Agent, request *wire.StartRequest, by startedBy) pendingAdmissionStart {
	if by.pending != nil {
		a.ID = by.pending.ID
		return *by.pending
	}
	if by.replaces == nil && by.queued == nil && by.reservedID() == nil && request.RequestID != nil &&
		records.IsUUID(string(*request.RequestID)) && d.hasProjectAdmission(folderPath(a)) {
		a.ID = d.admissionStartID(*request.RequestID)
	}
	return pendingAdmissionStart{ID: a.ID, At: time.Now().UTC(), Request: *request,
		Starter: by.agent, Owner: by.owner, Actor: by.actor, LeadTarget: by.leadTarget, ProjectRun: by.projectRun()}
}

// saveAdmittedStart keeps the admission and parent locks through the durable save.
// A nonempty returned ID is an earlier start with the same request ID.
func (d *Daemon) saveAdmittedStart(a *wire.Agent, r wire.StartRequest, pending pendingAdmissionStart, by startedBy, at wire.Date) (wire.UUID, bool, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	// A session started from another machine keeps its starter and no parent (#8965).
	// startWithStarter would write a parent with no id when the starter is not here, and
	// the Mac then puts the session at the top and ignores the starter.
	starterPlacement := a.Parent == nil && a.StartedByAgent != nil && by.queued == nil && by.replaces == nil && r.StartedFrom == nil
	if r.ParentID != nil || starterPlacement {
		d.parentMu.Lock()
		defer d.parentMu.Unlock()
		var err error
		if r.ParentID != nil {
			err = d.startUnder(a, *r.ParentID, at)
		} else {
			err = d.startWithStarter(a, at)
		}
		if err != nil {
			return "", false, err
		}
	}
	d.admission.mu.Lock()
	defer d.admission.mu.Unlock()
	if by.replaces == nil && by.pending == nil && r.RequestID != nil {
		if id, exists := d.agentOfStartRequest(r.RequestID); exists {
			return id, false, nil
		}
		if d.findAdmissionStart(a.ID) != nil {
			return a.ID, false, nil
		}
	}
	folder := folderPath(a)
	var admitted bool
	var err error
	if by.replaces != nil {
		admitted, err = d.reserveSession(folder, a.ID, true)
	} else {
		admitted, err = d.reserveStart(folder, &pending, by.pending != nil)
	}
	if err != nil {
		return "", admitted, err
	}
	if admitted && by.replaces == nil {
		a.QueuedPrompts = []wire.QueuedPrompt{firstPrompt(&r, at)}
	}
	err = d.Store.Save(*a)
	if admitted {
		if err != nil {
			d.reconcileAdmission(folder, a.ID, true)
		}
		_ = os.Remove(d.admissionStartPath(a.ID))
	}
	if err == nil && r.ParentID != nil {
		d.startedUnder(*a, at)
	}
	return "", admitted, err
}
