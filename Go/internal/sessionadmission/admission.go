// Package sessionadmission owns the bounded, conditional record for project capacity.
package sessionadmission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const (
	MaxSessions = 1000
	MaxStarts   = 1000
	maxReceipts = 1000
	maxBytes    = 2 << 20
	retryWindow = 24 * time.Hour
)

var (
	ErrWorking     = errors.New("waiting for a working place")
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
		l.Total >= 1 && l.Total <= MaxSessions &&
		l.Pending >= 0 && l.Pending <= MaxStarts
}

// UnsetLimit distinguishes a folder with no explicit policy from one that sets
// the default value. Defaults apply only after the host policies are combined.
const UnsetLimit = -1

func (l Limits) migrationValid() bool {
	working := l.Working == UnsetLimit || l.Working >= 1 && l.Working <= MaxSessions
	total := l.Total == UnsetLimit || l.Total >= 1 && l.Total <= MaxSessions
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
}

type Start struct {
	Wait    string    `json:"wait"`
	Host    string    `json:"host"`
	Request string    `json:"request"`
	At      time.Time `json:"at"`
}

// Receipt lets a lost reply be read back by its token. A start's receipt counts
// against maxReceipts; a turn's (a working place without a total one) does not: a
// session keeps only its newest turn receipt, so turns are bounded by sessions (#8356).
type Receipt struct {
	Cancelled bool      `json:"cancelled,omitempty"`
	Session   string    `json:"session"`
	Host      string    `json:"host"`
	At        time.Time `json:"at"`
	// Turn marks a working place taken without a total one; Asked is that
	// request's time, so a late retry of an older turn token gets ErrStale.
	Turn  bool      `json:"turn,omitempty"`
	Asked time.Time `json:"asked,omitzero"`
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
}

// Reserve places together. An admitted session can take a working place at the total limit.
// The token belongs to one operation and must be reused after a lost response.
func (l Ledger) Reserve(ctx context.Context, host string, req Reserve) (Claim, error) {
	var result Claim
	var waiting error
	if !records.IsUUID(req.Session) || !records.IsUUID(req.Token) || (!req.Total && !req.Working) || (req.Queue && !req.Total) {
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
			result, err = receipt.replay(host, req, claim)
			return false, err
		}
		current := time.Now().UTC()
		start, pending := r.Starts[req.Session]
		if err := req.checkPending(host, start, pending, current); err != nil {
			return false, err
		}
		if r.olderTurn(req) {
			return false, ErrStale
		}
		if req.Total == exists {
			if exists {
				return false, ErrStale
			}
			return false, ErrMismatch
		}
		waiting = r.waitForPlaces(req, claim)
		if waiting != nil {
			return r.keepPendingStart(host, req, start, pending, waiting)
		}
		result = claim
		return r.setClaim(host, req, &result, current)
	})
	if err != nil {
		return Claim{}, err
	}
	return result, waiting
}

func (receipt Receipt) replay(host string, req Reserve, claim Claim) (Claim, error) {
	if receipt.Host != host || receipt.Session != req.Session {
		return Claim{}, ErrOwner
	}
	if receipt.Cancelled || req.Total && claim.Total != req.Token || req.Working && claim.Working != req.Token {
		return Claim{}, ErrStale
	}
	return claim, nil
}

func (req Reserve) checkPending(host string, start Start, pending bool, current time.Time) error {
	if pending {
		if start.Host != host || start.Request != req.Token || !start.At.Equal(req.At) {
			return ErrOwner
		}
	} else if req.At.Before(current.Add(-retryWindow)) || req.At.After(current.Add(time.Minute)) {
		return ErrStale
	}
	return nil
}

func (r *Record) waitForPlaces(req Reserve, claim Claim) error {
	switch {
	case req.Total && len(r.Sessions) >= r.Limits.Total:
		return ErrTotal
	case req.Working && (claim.Working != "" || r.Working() >= r.Limits.Working):
		return ErrWorking
	case req.Queue && req.Hold == ErrMachine.Error():
		return ErrMachine
	case req.Queue && req.Hold == ErrWorkflow.Error():
		return ErrWorkflow
	default:
		return nil
	}
}

func (r *Record) keepPendingStart(host string, req Reserve, start Start, pending bool, wait error) (bool, error) {
	if !req.Queue || pending && start.Wait == wait.Error() {
		return false, nil
	}
	if !pending && len(r.Starts) >= r.Limits.Pending {
		return false, ErrQueue
	}
	r.Starts[req.Session] = Start{Host: host, Request: req.Token, At: req.At, Wait: wait.Error()}
	return true, nil
}

func (r *Record) setClaim(host string, req Reserve, claim *Claim, current time.Time) (bool, error) {
	r.pruneReceipts(current)
	turn := !req.Total
	if turn {
		r.dropTurns(req.Session)
	} else if r.starts() >= maxReceipts {
		return false, ErrReceipts
	}
	if req.Total {
		claim.Host, claim.Total = host, req.Token
	}
	if req.Working {
		claim.Working = req.Token
	}
	claim.At = current
	r.Sessions[req.Session] = *claim
	receipt := Receipt{Session: req.Session, Host: host, At: current}
	if turn {
		receipt.Turn, receipt.Asked = true, req.At
	}
	r.Receipts[req.Token] = receipt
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
		if r.starts() >= maxReceipts {
			return false, ErrReceipts
		}
		r.Receipts[token] = Receipt{Session: session, Host: host, At: current, Cancelled: true}
		delete(r.Starts, session)
		return true, nil
	})
}

func (r *Record) pruneReceipts(at time.Time) {
	for token, receipt := range r.Receipts {
		if receipt.At.Before(at.Add(-retryWindow)) {
			delete(r.Receipts, token)
			continue
		}
		// A receipt written before turns were marked (#8356) whose token is not its
		// session's total token is a turn's: it no longer counts as a start.
		if !receipt.Turn && !receipt.Cancelled && r.Sessions[receipt.Session].Total != token {
			receipt.Turn = true
			r.Receipts[token] = receipt
		}
	}
}

// starts counts the receipts that count against maxReceipts.
func (r *Record) starts() int {
	n := 0
	for _, receipt := range r.Receipts {
		if !receipt.Turn {
			n++
		}
	}
	return n
}

// dropTurns removes a session's turn receipts before its next turn's is written.
func (r *Record) dropTurns(session string) {
	for token, receipt := range r.Receipts {
		if receipt.Turn && receipt.Session == session {
			delete(r.Receipts, token)
		}
	}
}

// olderTurn is true for a turn token older than the session's newest turn receipt:
// its own receipt is gone, and it must not take a place again.
func (r *Record) olderTurn(req Reserve) bool {
	if req.Total {
		return false
	}
	for _, receipt := range r.Receipts {
		if receipt.Turn && receipt.Session == req.Session && !receipt.Asked.IsZero() && !req.At.After(receipt.Asked) {
			return true
		}
	}
	return false
}

// Configure begins inventory collection, or updates an active policy. Before cutover
// a zero policy requests migration from existing settings.
func (l Ledger) Configure(ctx context.Context, limits Limits) error {
	if limits != (Limits{}) && !limits.Valid() {
		return fmt.Errorf("invalid project session limits")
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
