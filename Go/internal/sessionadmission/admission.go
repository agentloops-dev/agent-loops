// Package sessionadmission owns the bounded, conditional record for project capacity.
package sessionadmission

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	verified "github.com/agentloops-dev/agent-loops/Go/internal/verified/sessionadmission"
)

const (
	MaxSessions = 1000
	MaxStarts   = 1000
	maxReceipts = 1000
	maxBytes    = 2 << 20
	retryWindow = 24 * time.Hour
)

var (
	// ErrWorking is an earlier turn of the session that still holds its working place.
	// There is no limit on working sessions (#8542).
	ErrWorking = errors.New("waiting for a working place")
	// ErrTotal refuses a start by an agent or automation at the total limit (#8542). It
	// never waits and never queues; LimitReached carries the limit and the count.
	ErrTotal       = errors.New("waiting for a total place")
	ErrQueue       = errors.New("the pending start queue is full")
	ErrUnavailable = errors.New("project capacity is unavailable")
	ErrOwner       = errors.New("the session belongs to another machine")
	ErrStale       = errors.New("the admission operation has expired")
	ErrMachine     = errors.New("waiting for machine capacity")
	ErrWorkflow    = errors.New("waiting for a workflow hold")
)

type Limits struct {
	Working int `json:"working"`
	Total   int `json:"total"`
	Pending int `json:"pending"`
}

func DefaultLimits() Limits { return Limits{Working: 3, Total: 5, Pending: 5} }

func (l Limits) Valid() bool {
	return l.Working >= 1 && l.Working <= MaxSessions &&
		l.Total >= 0 && l.Total <= MaxSessions &&
		l.Pending >= 0 && l.Pending <= MaxStarts
}

// UnsetLimit distinguishes a folder with no explicit policy from one that sets
// the default value. Defaults apply only after the host policies are combined.
const UnsetLimit = -1

func (l Limits) migrationValid() bool {
	working := l.Working == UnsetLimit || l.Working >= 1 && l.Working <= MaxSessions
	total := l.Total == UnsetLimit || l.Total >= 0 && l.Total <= MaxSessions
	pending := l.Pending >= UnsetLimit && l.Pending <= MaxStarts
	return working && total && pending
}

func (l Limits) Tightest(other Limits) Limits {
	tightest := func(a, b int) int {
		if a == UnsetLimit {
			return b
		}
		if b == UnsetLimit {
			return a
		}
		return min(a, b)
	}
	return Limits{Working: tightest(l.Working, other.Working), Total: tightest(l.Total, other.Total), Pending: tightest(l.Pending, other.Pending)}
}

func (l Limits) withDefaults() Limits {
	defaults := DefaultLimits()
	if l.Working == UnsetLimit {
		l.Working = defaults.Working
	}
	if l.Total == UnsetLimit {
		l.Total = defaults.Total
	}
	if l.Pending == UnsetLimit {
		l.Pending = defaults.Pending
	}
	return l
}

type Claim struct {
	Host    string    `json:"host"`
	Total   string    `json:"total"`
	Working string    `json:"working,omitempty"`
	At      time.Time `json:"at"`
	// WorkingAt is the request time of the newest working token given to the session
	// (#8356). Its older working receipts are dropped, so a late retry of an older token
	// is refused by its time.
	WorkingAt time.Time `json:"workingAt,omitzero"`
}

type Start struct {
	Wait    string    `json:"wait"`
	Host    string    `json:"host"`
	Request string    `json:"request"`
	At      time.Time `json:"at"`
}

type Receipt struct {
	Cancelled bool `json:"cancelled,omitempty"`
	// Working marks the receipt of a working place for a session that has its total place
	// already: a turn, or a turn woken from a wait (#8356). It is not a start, and only the
	// newest one of each session is kept.
	Working bool      `json:"working,omitempty"`
	Session string    `json:"session"`
	Host    string    `json:"host"`
	At      time.Time `json:"at"`
}

type Record struct {
	Revision  uint64             `json:"revision"`
	Limits    Limits             `json:"limits"`
	Preparing bool               `json:"preparing,omitempty"`
	Active    bool               `json:"active"`
	Ready     map[string]Limits  `json:"ready,omitempty"`
	Sessions  map[string]Claim   `json:"sessions"`
	Starts    map[string]Start   `json:"starts,omitempty"`
	Receipts  map[string]Receipt `json:"receipts,omitempty"`
}

func (r *Record) Working() int {
	working := 0
	for _, claim := range r.Sessions {
		if claim.Working != "" {
			working++
		}
	}
	return working
}

type Ledger struct {
	Store store.Store
	Key   string
}

func (l Ledger) Snapshot(ctx context.Context) (Record, error) {
	r, _, err := l.read(ctx)
	return r, err
}

func (l Ledger) read(ctx context.Context) (Record, store.Condition, error) {
	record := Record{
		Limits: DefaultLimits(), Ready: make(map[string]Limits),
		Sessions: make(map[string]Claim), Starts: make(map[string]Start),
		Receipts: make(map[string]Receipt),
	}
	object, err := l.Store.Get(ctx, l.Key)
	if err != nil || object == nil {
		return record, store.Absent, err
	}
	if len(object.Data) > maxBytes {
		return Record{}, store.Absent, ErrTooLarge
	}
	err = json.Unmarshal(object.Data, &record)
	return record, store.Matching(object.ETag), err
}

func (l Ledger) update(ctx context.Context, change func(*Record) (bool, error)) error {
	return store.RetryConflicts(16, ErrConflicts, func() error {
		r, condition, err := l.read(ctx)
		if err != nil {
			return err
		}
		changed, err := change(&r)
		if err != nil || !changed {
			return err
		}
		r.Revision++
		data, err := json.Marshal(&r)
		if err != nil {
			return err
		}
		if len(data) > maxBytes {
			return ErrTooLarge
		}
		_, err = l.Store.Put(ctx, l.Key, data, condition)
		return err
	})
}

// Enroll imports a frozen host's inventory. A host must stop legacy admission before
// taking the snapshot and stay frozen until the ledger becomes active.
func (l Ledger) Enroll(ctx context.Context, host string, owners []string, limits Limits, inventory map[string]Claim) error {
	if len(host) == 0 || len(host) > 64 || !limits.migrationValid() || len(inventory) > MaxSessions || len(owners) == 0 || len(owners) > MaxSessions {
		return ErrInvalid
	}
	return l.update(ctx, func(r *Record) (bool, error) {
		if !r.Preparing {
			return false, ErrNotActive
		}
		_, ready := r.Ready[host]
		if r.Active && ready {
			return false, nil
		}
		if !ready {
			if err := r.importInventory(host, inventory); err != nil {
				return false, err
			}
			r.Ready[host] = limits
		}
		if r.Active {
			return !ready, nil
		}
		if r.activate(owners) {
			return true, nil
		}
		return !ready, nil
	})
}

// activate starts the ledger when every owner in the list is ready.
func (r *Record) activate(owners []string) bool {
	policy, allReady := r.policyFromOwners(owners)
	if !allReady || len(owners) == 0 {
		return false
	}
	r.Limits, r.Active = policy, true
	return true
}

// Activate starts a preparing ledger once every machine in owners has enrolled. The
// control plane lists only the machines that are online: one that is offline or has
// never enrolled must not hold the project (#8224). It enrolls when it connects.
func (l Ledger) Activate(ctx context.Context, owners []string) error {
	return l.update(ctx, func(r *Record) (bool, error) {
		if !r.Preparing || r.Active {
			return false, nil
		}
		return r.activate(owners), nil
	})
}

func (r *Record) importInventory(host string, inventory map[string]Claim) error {
	if len(r.Ready) >= MaxSessions || len(r.Sessions)+len(inventory) > MaxSessions {
		return ErrTooMany
	}
	for id, claim := range inventory {
		if !records.IsUUID(id) || !records.IsUUID(claim.Total) || claim.Working != "" && !records.IsUUID(claim.Working) {
			return ErrInvalid
		}
		if _, exists := r.Sessions[id]; exists {
			return ErrOwner
		}
		claim.Host = host
		r.Sessions[id] = claim
	}
	return nil
}

func (r *Record) policyFromOwners(owners []string) (Limits, bool) {
	effective := Limits{Working: UnsetLimit, Total: UnsetLimit, Pending: UnsetLimit}
	for _, owner := range owners {
		report, ready := r.Ready[owner]
		if !ready {
			return Limits{}, false
		}
		effective = effective.Tightest(report)
	}
	return effective.withDefaults(), true
}

type Reserve struct {
	Session string    `json:"session"`
	Token   string    `json:"token"`
	At      time.Time `json:"at"`
	Total   bool      `json:"total,omitempty"`
	Working bool      `json:"working,omitempty"`
	Queue   bool      `json:"queue,omitempty"`
	Hold    string    `json:"hold,omitempty"`
	// Override takes the places at once, past the working and total limits, and never
	// waits or queues: a person's start (#8341, #4580). The host sets it for a start with no
	// starting agent; the places it takes still count, so helpers wait until the project
	// is back under its limits.
	Override bool `json:"override,omitempty"`
}

// Reserve places together. An admitted session can take a working place at the total limit.
// The token belongs to one operation and must be reused after a lost response.
func (l Ledger) Reserve(ctx context.Context, host string, req *Reserve) (Claim, error) {
	var result Claim
	var waiting error
	if !records.IsUUID(req.Session) || !records.IsUUID(req.Token) || (!req.Total && !req.Working) || (req.Queue && !req.Total) ||
		(req.Override && (req.Queue || !req.Total)) {
		return result, ErrInvalid
	}
	err := l.update(ctx, func(r *Record) (bool, error) {
		result, waiting = Claim{}, nil
		if !r.Active {
			return false, ErrNotActive
		}
		if _, ready := r.Ready[host]; !ready {
			return false, ErrNotEnrolled
		}
		claim, exists := r.Sessions[req.Session]
		if exists && claim.Host != host {
			return false, ErrOwner
		}
		if receipt, ok := r.Receipts[req.Token]; ok {
			var err error
			result, err = receipt.replay(host, req, &claim)
			return false, err
		}
		if !req.Total && req.At.Before(claim.WorkingAt) {
			return false, ErrStale
		}
		current := time.Now().UTC()
		start, pending := r.Starts[req.Session]
		if err := req.checkPending(host, start, pending, current); err != nil {
			return false, err
		}
		if req.Total == exists {
			if exists {
				return false, ErrStale
			}
			return false, ErrMismatch
		}
		waiting = r.waitForPlaces(req, &claim)
		if waiting != nil {
			return r.keepOrRefuse(host, req, start, pending, waiting)
		}
		result = claim
		return r.setClaim(host, req, &result, current)
	})
	if err != nil {
		return Claim{}, err
	}
	return result, waiting
}

func (receipt Receipt) replay(host string, req *Reserve, claim *Claim) (Claim, error) {
	switch verified.ReplayOutcome(receipt.Host, receipt.Session, receipt.Cancelled,
		host, req.Session, req.Token, req.Total, req.Working, claim.Total, claim.Working) {
	case verified.ReplayOK:
		return *claim, nil
	case verified.ReplayWrongOwner:
		return Claim{}, ErrOwner
	default:
		return Claim{}, ErrStale
	}
}

func (req *Reserve) checkPending(host string, start Start, pending bool, current time.Time) error {
	if pending {
		if start.Host != host || start.Request != req.Token || !start.At.Equal(req.At) {
			return ErrOwner
		}
	} else if req.At.Before(current.Add(-retryWindow)) || req.At.After(current.Add(time.Minute)) {
		return ErrStale
	}
	return nil
}

// waitForPlaces is why the places cannot be taken now. A person's start (Override) is
// never refused. Any other start is refused at the total limit; nothing limits how many
// sessions work at once (#8542).
func (r *Record) waitForPlaces(req *Reserve, claim *Claim) error {
	switch {
	case req.Override:
		return nil
	case req.Total && len(r.Sessions) >= r.Limits.Total:
		return ErrTotal
	case req.Working && claim.Working != "":
		return ErrWorking
	case req.Queue && req.Hold == ErrMachine.Error():
		return ErrMachine
	case req.Queue && req.Hold == ErrWorkflow.Error():
		return ErrWorkflow
	default:
		return nil
	}
}

// keepOrRefuse keeps a start that waits for a hold, or refuses it at the total: a refusal,
// not a wait (#8542), so a pending start from before is dropped.
func (r *Record) keepOrRefuse(host string, req *Reserve, start Start, pending bool, wait error) (bool, error) {
	if !errors.Is(wait, ErrTotal) {
		return r.keepPendingStart(host, req, start, pending, wait)
	}
	if pending {
		delete(r.Starts, req.Session)
		return true, nil
	}
	return false, nil
}

func (r *Record) keepPendingStart(host string, req *Reserve, start Start, pending bool, wait error) (bool, error) {
	if !req.Queue || pending && start.Wait == wait.Error() {
		return false, nil
	}
	if !pending && len(r.Starts) >= MaxStarts {
		return false, ErrQueue
	}
	r.Starts[req.Session] = Start{Host: host, Request: req.Token, At: req.At, Wait: wait.Error()}
	return true, nil
}

func (r *Record) setClaim(host string, req *Reserve, claim *Claim, current time.Time) (bool, error) {
	r.pruneReceipts(current)
	resume := !req.Total
	if resume {
		r.dropWorkingReceipts(req.Session)
	} else if r.startsInWindow() >= maxReceipts {
		return false, ErrReceipts
	}
	if req.Total {
		claim.Host, claim.Total = host, req.Token
	}
	if req.Working {
		claim.Working, claim.WorkingAt = req.Token, req.At
	}
	claim.At = current
	r.Sessions[req.Session] = *claim
	r.Receipts[req.Token] = Receipt{Session: req.Session, Host: host, At: current, Working: resume}
	delete(r.Starts, req.Session)
	return true, nil
}

// Release is safe to retry. Only the owner and current token can change a claim.
// A total release must wait until the turn has released its working place.
func (l Ledger) Release(ctx context.Context, host, session, token string, total bool) error {
	if !records.IsUUID(session) || !records.IsUUID(token) {
		return ErrInvalid
	}
	return l.update(ctx, func(r *Record) (bool, error) {
		claim, ok := r.Sessions[session]
		if !ok {
			return false, nil
		}
		if claim.Host != host {
			return false, ErrOwner
		}
		if total {
			if claim.Total != token {
				return false, nil
			}
			if claim.Working != "" {
				return false, ErrWorking
			}
			delete(r.Sessions, session)
		} else {
			if claim.Working != token {
				return false, nil
			}
			claim.Working = ""
			r.Sessions[session] = claim
		}
		return true, nil
	})
}

func (l Ledger) CancelStart(ctx context.Context, host, session, token string) error {
	return l.update(ctx, func(r *Record) (bool, error) {
		start, ok := r.Starts[session]
		if !ok {
			return false, nil
		}
		if start.Host != host || start.Request != token {
			return false, ErrOwner
		}
		current := time.Now().UTC()
		r.pruneReceipts(current)
		// A full window refuses new starts, never a cancel (#8344): the start goes with no
		// receipt then. The host removed its intent, so nothing asks for it again.
		if r.startsInWindow() < maxReceipts {
			r.Receipts[token] = Receipt{Session: session, Host: host, At: current, Cancelled: true}
		}
		delete(r.Starts, session)
		return true, nil
	})
}

// startsInWindow is how many sessions started, or gave up a pending start, in the last
// retryWindow. A session counts once, so receipts written before #8356, when each working
// place had a receipt of its own, do not count as more starts.
func (r *Record) startsInWindow() int {
	sessions := make(map[string]struct{}, len(r.Receipts))
	for _, receipt := range r.Receipts {
		if !receipt.Working {
			sessions[receipt.Session] = struct{}{}
		}
	}
	return len(sessions)
}

// dropWorkingReceipts removes the session's older working receipts before a new one is
// written, so each session keeps at most one (#8356). Claim.WorkingAt refuses their tokens.
func (r *Record) dropWorkingReceipts(session string) {
	for token, receipt := range r.Receipts {
		if receipt.Working && receipt.Session == session {
			delete(r.Receipts, token)
		}
	}
}

func (r *Record) pruneReceipts(at time.Time) {
	for token, receipt := range r.Receipts {
		if receipt.At.Before(at.Add(-retryWindow)) {
			delete(r.Receipts, token)
		}
	}
}

// Configure begins inventory collection, or updates an active policy. Before cutover
// a zero policy requests migration from existing settings.
func (l Ledger) Configure(ctx context.Context, limits Limits) error {
	if limits != (Limits{}) && !limits.Valid() {
		return errors.New("invalid project session limits")
	}
	return l.update(ctx, func(r *Record) (bool, error) {
		if !r.Preparing {
			r.Preparing = true
			return true, nil
		}
		if !r.Active || limits == (Limits{}) {
			return false, nil
		}
		changed := r.Limits != limits
		r.Limits = limits
		return changed, nil
	})
}

// LinkLost is whether err says the control link is down or slow. A start that finds the
// link lost waits as a pending start and tries again when it is back (#8224).
func LinkLost(err error) bool {
	return errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNoAnswer)
}
