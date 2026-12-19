package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	controlstore "github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const admissionPatience = 5 * time.Second

type sessionAdmission struct {
	mu sync.Mutex
	// These turns entered before enrollment or still hold a claim.
	executing map[wire.UUID]string
	// freed is closed when a place may have come free, for turns waiting to resume.
	freedMu sync.Mutex
	freed   chan struct{}
	// limits is each active project ledger's limits, by scope, as it last said them (#8321).
	limitsMu sync.Mutex
	limits   map[string]sessionadmission.Limits
	// rulesMu holds a folder policy write from its change of the project's limits to the
	// file, so two saves at once leave the file and the project the same (#8321).
	rulesMu sync.Mutex
}

type admissionScope struct {
	key     string
	project string
	remote  bool
}

func (d *Daemon) admissionScope(folder string) admissionScope {
	project := projectOfFolder(folder)
	identity := folder
	if project != "" {
		identity = "project:" + project
	}
	sum := sha256.Sum256([]byte(identity))
	return admissionScope{key: hex.EncodeToString(sum[:]), project: project, remote: project != "" && d.joinedControl.Load()}
}

type admissionHostState struct {
	Remote bool `json:"remote"`
	// Ownership tokens are kept before requesting a place. An uncertain reply can be
	// retried without allocating another place for the same turn.
	Claims map[wire.UUID]admissionIntent `json:"claims"`
}

type admissionIntent struct {
	Releasing  bool      `json:"releasing,omitempty"`
	Dispatched bool      `json:"dispatched,omitempty"`
	WorkerPID  int       `json:"workerPID,omitempty"`
	Total      string    `json:"total,omitempty"`
	Working    string    `json:"working,omitempty"`
	WorkingAt  time.Time `json:"workingAt,omitzero"`
}

func (d *Daemon) admissionDir() string { return filepath.Join(d.Store.Loc.Root, "session-admission") }

func (d *Daemon) admissionState(scope admissionScope) (*admissionHostState, error) {
	path := filepath.Join(d.admissionDir(), scope.key+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || len(data) > 512<<10 {
		return nil, sessionadmission.ErrHostFile
	}
	var state admissionHostState
	if json.Unmarshal(data, &state) != nil || state.Claims == nil || state.Remote != scope.remote {
		return nil, sessionadmission.ErrHostFile
	}
	return &state, nil
}

func (d *Daemon) saveAdmissionState(scope admissionScope, state *admissionHostState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > 512<<10 || len(state.Claims) > sessionadmission.MaxSessions {
		return sessionadmission.ErrHostFile
	}
	if err := os.MkdirAll(d.admissionDir(), 0o700); err != nil {
		return err
	}
	// store-bounds: kind=document; count=1 per admitted folder or project; size=512KiB a record; age=until-deleted; applied=on write
	return store.WriteAtomically(filepath.Join(d.admissionDir(), scope.key+".json"), data, 0o600)
}

func (d *Daemon) admissionCall(scope admissionScope, request sessionadmission.Request) (sessionadmission.Answer, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	ctx, cancel := context.WithTimeout(d.ctx, admissionPatience)
	defer cancel()
	request.Project = scope.project
	if !scope.remote {
		host := d.Store.RootID
		ledger := sessionadmission.Ledger{
			Store: controlstore.NewFolder(filepath.Join(d.admissionDir(), "local")),
			Key:   scope.key + ".json",
		}
		answer, err := ledger.Apply(ctx, host, []string{host}, request)
		if err == nil {
			d.rememberProjectLimits(scope, &answer)
		}
		return answer, err
	}
	ask := d.askControl.Load()
	if ask == nil {
		return sessionadmission.Answer{}, sessionadmission.ErrNotConnected
	}
	data, err := (*ask)(ctx, wire.CallMachineSessionAdmission.Name, request)
	if err != nil {
		return sessionadmission.Answer{}, admissionAskFailed(ctx, err)
	}
	var answer sessionadmission.Answer
	if json.Unmarshal(data, &answer) != nil {
		return sessionadmission.Answer{}, sessionadmission.ErrUnavailable
	}
	d.rememberProjectLimits(scope, &answer)
	return answer, nil
}

// admissionReady is called with the admission mutex held. The durable host marker
// stops legacy writes through a disconnect or restart.
func (d *Daemon) admissionReady(folder string, scope admissionScope, state *admissionHostState) (sessionadmission.Answer, error) {
	answer, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Snapshot})
	if err != nil || answer.Ready {
		if err == nil && !answer.Active {
			err = sessionadmission.ErrNotActive
		}
		return answer, err
	}
	for _, runningScope := range d.admission.executing {
		if runningScope == scope.key {
			return answer, sessionadmission.ErrNotEnrolled
		}
	}
	inventory := make(map[string]sessionadmission.Claim)
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if !sameProject(folder, &a) || legacyPendingStart(&a) {
			continue
		}
		intent := state.Claims[a.ID]
		if intent.Total == "" {
			intent.Total = string(store.NewUUID())
		}
		state.Claims[a.ID] = intent
		inventory[string(a.ID)] = sessionadmission.Claim{Total: intent.Total, At: time.Now().UTC()}
	}
	if err := d.saveAdmissionState(scope, state); err != nil {
		return answer, err
	}
	answer, err = d.admissionCall(scope, sessionadmission.Request{
		Operation: sessionadmission.Enroll, Inventory: inventory, Limits: d.admissionLimits(folder),
	})
	if err == nil && !answer.Active {
		err = sessionadmission.ErrNotActive
	}
	return answer, err
}

func legacyPendingStart(a *wire.Agent) bool {
	return a.State == wire.AgentStateQueued && a.QueuedStart != nil && a.RuntimeSessionID == nil
}

func (d *Daemon) admissionLimits(folder string) sessionadmission.Limits {
	limits := d.admissionFolderLimits(folder)
	project := projectOfFolder(folder)
	if project != "" {
		for _, entry := range d.Store.Folders() {
			other := store.FolderPath(entry.Folder)
			if other == folder || projectOfFolder(other) != project {
				continue
			}
			limits = limits.Tightest(d.admissionFolderLimits(other))
		}
	}
	return limits
}

func (d *Daemon) admissionFolderLimits(folder string) sessionadmission.Limits {
	limits := sessionadmission.Limits{
		Working: sessionadmission.UnsetLimit,
		Total:   sessionadmission.UnsetLimit,
		Pending: sessionadmission.UnsetLimit,
	}
	if r := effectiveRule(d.effective(folder), wire.PolicyRuleNameHelpersMostNotArchived); r != nil && r.Decides != nil {
		var total int
		if json.Unmarshal(r.Value, &total) == nil {
			limits.Total = total
		}
	}
	return limits
}

func (d *Daemon) admissionReserve(scope admissionScope, reservation *sessionadmission.Reserve) (sessionadmission.Claim, error) {
	answer, err := d.admissionCall(scope, sessionadmission.Request{
		Operation: sessionadmission.ReservePlaces, Reservation: *reservation,
	})
	if err != nil {
		return sessionadmission.Claim{}, err
	}
	switch answer.Wait {
	case sessionadmission.ErrWorking.Error():
		return sessionadmission.Claim{}, sessionadmission.ErrWorking
	case sessionadmission.ErrTotal.Error():
		return sessionadmission.Claim{}, &sessionadmission.LimitReached{Limit: answer.Limits.Total, Count: answer.Total}
	case sessionadmission.ErrQueue.Error():
		return sessionadmission.Claim{}, sessionadmission.ErrQueue
	case sessionadmission.ErrMachine.Error():
		return sessionadmission.Claim{}, sessionadmission.ErrMachine
	case sessionadmission.ErrWorkflow.Error():
		return sessionadmission.Claim{}, sessionadmission.ErrWorkflow
	}
	return answer.Claim, nil
}

func (d *Daemon) admissionRelease(scope admissionScope, id wire.UUID, token string, total bool) error {
	_, err := d.admissionCall(scope, sessionadmission.Request{
		Operation:   sessionadmission.ReleasePlaces,
		Reservation: sessionadmission.Reserve{Session: string(id), Token: token, Total: total},
	})
	return err
}

// reserveSession is used before making a session visible. The caller holds the admission
// mutex until the live record is saved or the operation is abandoned.
func (d *Daemon) reserveSession(folder string, id wire.UUID, working bool) (bool, error) {
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return false, err
	}
	if _, err := d.admissionReady(folder, scope, state); err != nil {
		return true, err
	}
	intent := state.Claims[id]
	if intent.Total == "" {
		intent.Total = string(store.NewUUID())
		intent.WorkingAt = time.Now().UTC()
	}
	if working {
		intent.Working = intent.Total
	}
	state.Claims[id] = intent
	if err := d.saveAdmissionState(scope, state); err != nil {
		return true, err
	}
	_, err = d.admissionReserve(scope, &sessionadmission.Reserve{
		Session: string(id), Token: intent.Total, At: intent.WorkingAt, Total: true, Working: working,
	})
	if errors.Is(err, sessionadmission.ErrWorking) || errors.Is(err, sessionadmission.ErrTotal) {
		delete(state.Claims, id)
		_ = d.saveAdmissionState(scope, state)
	}
	return true, err
}

func (d *Daemon) beginAdmittedTurn(a *wire.Agent) (func(), error) {
	d.admission.mu.Lock()
	defer d.admission.mu.Unlock()
	a = d.Store.Agent(a.ID)
	if a == nil || a.State == wire.AgentStateArchived || a.State == wire.AgentStateQueued || !hasTurn(a) {
		return nil, sessionadmission.ErrUnavailable
	}
	folder := folderPath(a)
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil {
		return nil, err
	}
	if state != nil {
		if err := d.reserveAdmittedTurn(folder, scope, state, a.ID); err != nil {
			return nil, err
		}
	}
	if d.admission.executing == nil {
		d.admission.executing = make(map[wire.UUID]string)
	}
	d.admission.executing[a.ID] = scope.key
	return func() {
		d.admission.mu.Lock()
		delete(d.admission.executing, a.ID)
		d.confirmAdmissionTurnEnded(folder, a.ID)
		d.reconcileAdmission(folder, a.ID, false)
		d.admission.mu.Unlock()
		d.admissionReleased(folder, a.ID)
	}, nil
}

func (l *live) claimTurn(a *wire.Agent) (func(), bool) {
	d := l.d
	release, err := d.beginAdmittedTurn(a)
	if err == nil {
		waited := a.CapacityWait != nil
		if waited {
			d.change(a.ID, func(a *wire.Agent) { a.CapacityWait = nil })
		}
		// Its leases are used now, and the lines that passed it over serve it (#8360).
		d.leasesAdmitted(a.ID, waited)
		return release, true
	}
	if d.hasProjectAdmission(folderPath(a)) {
		wait := sessionadmission.Why(err)
		if errors.Is(err, sessionadmission.ErrWorking) {
			wait = err.Error()
		}
		if a.CapacityWait == nil || *a.CapacityWait != wait {
			d.change(a.ID, func(a *wire.Agent) { a.CapacityWait = &wait })
		}
		// A lease that came to it goes on to the next in line; it keeps its place (#8360).
		d.leasesRefused(a.ID, wait)
	}
	return nil, false
}

func (l *live) markTurnWorker(a *wire.Agent) bool {
	l.mu.Lock()
	worker := l.session
	l.mu.Unlock()
	if worker == nil || l.d.markAdmittedWorker(folderPath(a), a.ID, worker.Pid()) == nil {
		return true
	}
	l.d.end(l, wire.AgentStateStopped, wire.EndedReasonRuntimeError)
	return false
}

func (d *Daemon) reserveAdmittedTurn(folder string, scope admissionScope, state *admissionHostState, id wire.UUID) error {
	snapshot, err := d.admissionReady(folder, scope, state)
	if err != nil {
		return err
	}
	intent := state.Claims[id]
	if intent.Dispatched || intent.Releasing {
		if state, snapshot, err = d.reconcilePreviousWorker(folder, scope, id, intent); err != nil {
			return err
		}
	}
	return d.reserveWorkingPlace(scope, state, &snapshot, id)
}

// reserveWorkingPlace takes the turn's working place, or finds it held already. A token is
// kept durably before it is sent, so a lost reply is read back by the same token.
func (d *Daemon) reserveWorkingPlace(scope admissionScope, state *admissionHostState, snapshot *sessionadmission.Answer, id wire.UUID) error {
	intent := state.Claims[id]
	claim := snapshot.Claims[string(id)]
	if claim.Total == "" || claim.Total != intent.Total {
		return sessionadmission.ErrMismatch
	}
	if intent.Working == "" || claim.Working == "" && time.Since(intent.WorkingAt) > 23*time.Hour {
		// After the ledger's newest working time, so a clock that stepped back does not
		// make the new token look like a late retry of an older one (#8356).
		at := time.Now().UTC()
		if !at.After(claim.WorkingAt) {
			at = claim.WorkingAt.Add(time.Millisecond)
		}
		intent.Working, intent.WorkingAt = string(store.NewUUID()), at
		state.Claims[id] = intent
		if err := d.saveAdmissionState(scope, state); err != nil {
			return err
		}
	}
	if claim.Working != "" {
		if claim.Working != intent.Working {
			return sessionadmission.ErrMismatch
		}
		return nil
	}
	_, err := d.admissionReserve(scope, &sessionadmission.Reserve{
		Session: string(id), Token: intent.Working, At: intent.WorkingAt, Working: true,
	})
	return err
}

// blockAdmittedTurn gives back the working place of a turn whose runtime is held in a call
// that the host itself holds open, such as wait_for_event (#8081, #7932): the runtime cannot
// advance until the host answers. It keeps the total place. It is true when the place was
// given back, and resumeAdmittedTurn must then take one again before the call answers.
func (d *Daemon) blockAdmittedTurn(id wire.UUID) bool {
	a := d.Store.Agent(id)
	if a == nil {
		return false
	}
	folder := folderPath(a)
	d.admission.mu.Lock()
	released := d.releaseBlockedWorking(folder, id)
	d.admission.mu.Unlock()
	if released {
		d.admissionReleased(folder, id)
	}
	return released
}

func (d *Daemon) releaseBlockedWorking(folder string, id wire.UUID) bool {
	scope := d.admissionScope(folder)
	if d.admission.executing[id] != scope.key {
		return false
	}
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return false
	}
	intent, ok := state.Claims[id]
	if !ok || intent.Working == "" || intent.Releasing {
		return false
	}
	token := intent.Working
	intent.Releasing = true
	state.Claims[id] = intent
	if d.saveAdmissionState(scope, state) != nil {
		return false
	}
	if d.admissionRelease(scope, id, token, false) != nil {
		// Not known to be released: the turn keeps the place, and its end releases it.
		intent.Releasing = false
		state.Claims[id] = intent
		_ = d.saveAdmissionState(scope, state)
		return false
	}
	intent.Working, intent.Releasing = "", false
	state.Claims[id] = intent
	_ = d.saveAdmissionState(scope, state)
	return true
}

// resumeAdmittedTurn takes a working place again for a turn that blockAdmittedTurn let go,
// waiting for one as long as the turn lasts. It is false when the turn ended, cancel closed
// or the host is going first. While it waits, the session says it waits for a working place.
func (d *Daemon) resumeAdmittedTurn(id wire.UUID, done, cancel <-chan struct{}) bool {
	waiting := false
	defer func() {
		if waiting {
			d.change(id, func(a *wire.Agent) { a.CapacityWait = nil })
		}
	}()
	for {
		freed := d.admission.freedSignal()
		d.admission.mu.Lock()
		ended, err := d.reacquireWorking(id)
		d.admission.mu.Unlock()
		if ended || err == nil {
			waited := waiting
			if waiting {
				d.change(id, func(a *wire.Agent) { a.CapacityWait = nil })
				waiting = false
			}
			if !ended {
				d.leasesAdmitted(id, waited)
			}
			return !ended
		}
		if !waiting {
			waiting = true
			wait := sessionadmission.Why(err)
			if errors.Is(err, sessionadmission.ErrWorking) {
				wait = err.Error()
			}
			d.change(id, func(a *wire.Agent) { a.CapacityWait = &wait })
			// A lease the wait was answered with goes on; it keeps its place (#8360).
			d.leasesRefused(id, wait)
		}
		select {
		case <-freed:
		case <-done:
			return false
		case <-cancel:
			return false
		case <-d.ctx.Done():
			return false
		case <-time.After(admissionPatience):
		}
	}
}

// reacquireWorking is called with the admission mutex held. ended is true when the turn no
// longer executes, so no place is needed.
func (d *Daemon) reacquireWorking(id wire.UUID) (ended bool, err error) {
	a := d.Store.Agent(id)
	if a == nil || a.State == wire.AgentStateArchived {
		return true, nil
	}
	folder := folderPath(a)
	scope := d.admissionScope(folder)
	if d.admission.executing[id] != scope.key {
		return true, nil
	}
	state, err := d.admissionState(scope)
	if err != nil {
		return false, err
	}
	if state == nil {
		return false, nil
	}
	snapshot, err := d.admissionReady(folder, scope, state)
	if err != nil {
		return false, err
	}
	return false, d.reserveWorkingPlace(scope, state, &snapshot, id)
}

// freedSignal is closed when a place may have come free. Take it before trying, so a
// release in between is not missed.
func (s *sessionAdmission) freedSignal() <-chan struct{} {
	s.freedMu.Lock()
	defer s.freedMu.Unlock()
	if s.freed == nil {
		s.freed = make(chan struct{})
	}
	return s.freed
}

func (s *sessionAdmission) signalFreed() {
	s.freedMu.Lock()
	defer s.freedMu.Unlock()
	if s.freed != nil {
		close(s.freed)
		s.freed = nil
	}
}

func (d *Daemon) reconcilePreviousWorker(folder string, scope admissionScope, id wire.UUID, intent admissionIntent) (*admissionHostState, sessionadmission.Answer, error) {
	if intent.Dispatched && !admissionWorkerExited(intent) {
		return nil, sessionadmission.Answer{}, sessionadmission.ErrEarlierTurn
	}
	d.reconcileAdmission(folder, id, false)
	state, err := d.admissionState(scope)
	if err != nil {
		return nil, sessionadmission.Answer{}, err
	}
	if state == nil {
		return nil, sessionadmission.Answer{}, sessionadmission.ErrUnavailable
	}
	intent = state.Claims[id]
	if intent.Releasing || intent.Dispatched {
		return nil, sessionadmission.Answer{}, sessionadmission.ErrEarlierTurn
	}
	snapshot, err := d.admissionReady(folder, scope, state)
	return state, snapshot, err
}

// An attached worker has no locally verifiable process group. Its last active
// claim remains held after an unconfirmed exit.
func admissionWorkerExited(intent admissionIntent) bool {
	return intent.WorkerPID > 1 && errors.Is(syscall.Kill(-intent.WorkerPID, 0), syscall.ESRCH)
}

func (d *Daemon) markAdmittedWorker(folder string, id wire.UUID, pid int) error {
	d.admission.mu.Lock()
	defer d.admission.mu.Unlock()
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return err
	}
	intent, claimed := state.Claims[id]
	if !claimed {
		// This turn entered under the legacy policy before the inventory freeze.
		return nil
	}
	intent.Dispatched, intent.WorkerPID = true, pid
	state.Claims[id] = intent
	return d.saveAdmissionState(scope, state)
}

func (d *Daemon) confirmAdmissionTurnEnded(folder string, id wire.UUID) {
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return
	}
	intent, ok := state.Claims[id]
	if !ok || !intent.Dispatched {
		return
	}
	intent.Dispatched, intent.WorkerPID = false, 0
	state.Claims[id] = intent
	_ = d.saveAdmissionState(scope, state)
}

// reconcileAdmission releases claims only after the turn stopped and the archived or
// absent session is confirmed in the durable session store.
func (d *Daemon) reconcileAdmission(folder string, id wire.UUID, releaseTotal bool) {
	scope := d.admissionScope(folder)
	if _, running := d.admission.executing[id]; running {
		return
	}
	state, err := d.admissionState(scope)
	if err != nil || state == nil {
		return
	}
	intent, ok := state.Claims[id]
	if !ok || intent.Dispatched && !admissionWorkerExited(intent) {
		return
	}
	if intent.Working != "" {
		intent.Dispatched, intent.WorkerPID, intent.Releasing = false, 0, true
		state.Claims[id] = intent
		if d.saveAdmissionState(scope, state) != nil {
			return
		}
		if d.admissionRelease(scope, id, intent.Working, false) != nil {
			return
		}
		intent.Working, intent.Releasing = "", false
		state.Claims[id] = intent
	}
	a := d.Store.Agent(id)
	if releaseTotal || a == nil || a.State == wire.AgentStateArchived {
		if d.admissionRelease(scope, id, intent.Total, true) != nil {
			return
		}
		delete(state.Claims, id)
	}
	_ = d.saveAdmissionState(scope, state)
}

func (d *Daemon) admissionReleased(folder string, except wire.UUID) {
	if !d.hasProjectAdmission(folder) {
		return
	}
	d.goAfterTurn("project admission released", func() {
		scope := d.admissionScope(folder)
		list := d.admissionPendingStarts()
		for i := range list {
			pending := &list[i]
			if d.admissionScope(store.FolderPath(pending.Request.Cwd)).key == scope.key {
				_ = d.retryAdmissionStart(*pending)
			}
		}
		d.wakeAdmittedTurns(folder, except)
	})
}

func (d *Daemon) wakeAdmittedTurns(folder string, except wire.UUID) {
	d.admission.signalFreed()
	if state, err := d.admissionState(d.admissionScope(folder)); err != nil || state == nil {
		return
	}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.ID != except && sameProject(folder, &a) && hasTurn(&a) && (a.CapacityWait != nil || a.State == wire.AgentStateStarting) {
			d.live(a.ID).kick()
		}
	}
}

// syncAdmission enrolls participating folders and retries work after remote releases.
// Local releases also kick the queue without waiting for this pass.
func (d *Daemon) syncAdmission() {
	folders := make(map[string]string)
	for _, entry := range d.Store.Folders() {
		folder := store.FolderPath(entry.Folder)
		scope := d.admissionScope(folder)
		folders[scope.key] = folder
	}
	for _, folder := range folders {
		d.syncAdmissionFolder(folder)
	}
	d.sendAdmissionCancels()
	list := d.admissionPendingStarts()
	for i := range list {
		start := &list[i]
		if d.going() {
			return
		}
		_ = d.retryAdmissionStart(*start)
	}
}

func (d *Daemon) syncNamedAdmission(project string) {
	for _, entry := range d.Store.Folders() {
		folder := store.FolderPath(entry.Folder)
		if projectOfFolder(folder) == project {
			d.syncAdmissionFolder(folder)
			d.admissionReleased(folder, "")
			return
		}
	}
}

func (d *Daemon) syncAdmissionFolder(folder string) {
	d.admission.mu.Lock()
	defer d.admission.mu.Unlock()
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil {
		return
	}
	if state == nil {
		if !scope.remote || !d.controlHas(wire.CapSessionsAdmission1) {
			return
		}
		answer, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Snapshot})
		if err != nil || !answer.Preparing {
			return
		}
		state = &admissionHostState{Remote: scope.remote, Claims: make(map[wire.UUID]admissionIntent)}
		if d.saveAdmissionState(scope, state) != nil {
			return
		}
	}
	if _, err := d.admissionReady(folder, scope, state); err != nil {
		return
	}
	pending := make(map[wire.UUID]bool)
	list := d.admissionPendingStarts()
	for i := range list {
		start := &list[i]
		pending[start.ID] = true
	}
	for id := range state.Claims {
		a := d.Store.Agent(id)
		if a == nil && !pending[id] || a != nil && a.State == wire.AgentStateArchived {
			d.reconcileAdmission(folder, id, false)
		}
	}
	d.wakeAdmittedTurns(folder, "")
}

func (d *Daemon) configureAdmission(folder string, limits sessionadmission.Limits) (sessionadmission.Answer, error) {
	d.admission.mu.Lock()
	defer d.admission.mu.Unlock()
	scope := d.admissionScope(folder)
	state, err := d.admissionState(scope)
	if err != nil {
		return sessionadmission.Answer{}, err
	}
	answer, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Configure, Limits: limits})
	if err != nil {
		return answer, err
	}
	if state == nil {
		state = &admissionHostState{Remote: scope.remote, Claims: make(map[wire.UUID]admissionIntent)}
		if err := d.saveAdmissionState(scope, state); err != nil {
			return answer, err
		}
	}
	d.goAfterTurn("project admission", d.syncAdmission)
	return answer, nil
}

func (d *Daemon) hasProjectAdmission(folder string) bool {
	state, err := d.admissionState(d.admissionScope(folder))
	return err != nil || state != nil
}

// admissionAskFailed is why the control plane gave no answer: it did not answer in
// time, or it said a cause (#8225).
func admissionAskFailed(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return sessionadmission.ErrNoAnswer
	}
	if cause := sessionadmission.CauseOf(err); cause != sessionadmission.ErrUnavailable {
		return cause
	}
	var refused *controllink.AskError
	if errors.As(err, &refused) {
		return sessionadmission.ErrUnavailable
	}
	// Not a refusal: the link dropped, or was never up (#8224).
	return sessionadmission.ErrNotConnected
}
