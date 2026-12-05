// Package leadtargets owns the bounded, conditional record of who leads each lane and issue
// target in one scope (#8105, data model of #7946): the person's project, else a local folder.
// One record for each (kind, ref), and one reservation for each target: a start reserves the
// lead's session ID before the start goes in the queue, and every start path (Work, a lane
// lead, Autopilot) goes through the same check, so a race gives one lead. The record is one
// object in a conditional store (the control plane's for a project joined to one, a folder of
// this machine else), as the project admission ledger is (internal/sessionadmission).
package leadtargets

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const (
	// MaxLeads is the most target records in one scope, the ended ones and the pending
	// reservations counted. At the cap a new target takes the place of the oldest ended
	// pointer (#8445), and is refused only when every record is kept: the current leads stay.
	MaxLeads = 2000
	// MaxLeadBytes is the most one record is, as JSON.
	MaxLeadBytes = 2 << 10
	// KeptEnded is how long the last ended lead of a target is kept.
	KeptEnded = 90 * 24 * time.Hour
	maxRef    = 512
	// MaxLookup is the most targets one LookupMany reads: a lane, a page of 100 members and
	// the members that left it since the caller's last read.
	MaxLookup = 256
	// maxBytes holds MaxLeads records of MaxLeadBytes, with room for the record's own fields.
	maxBytes = 4 << 20
)

// The kinds of target.
const (
	KindLane  = "lane"
	KindIssue = "issue"
)

// The states of a lead.
const (
	Pending = "pending" // reserved; the start is not made yet
	Queued  = "queued"  // the start waits for a place
	Active  = "active"  // the session is there
	Ended   = "ended"   // the last lead, kept for KeptEnded
)

// maxClaims is the most other sessions one target keeps as claims from the import, and
// maxMachines the most machines a scope's record says brought their leads in.
const (
	maxClaims   = 8
	maxMachines = 256
)

var (
	ErrFull        = errors.New("the scope has its most lead targets")
	ErrUnavailable = errors.New("the lead target authority is unavailable")
	ErrInvalid     = errors.New("the lead target operation is not valid")
	ErrNotHolder   = errors.New("the target has another lead")
	// ErrDeferred: the scope has not cut over (#8108): a machine of the scope has not brought
	// its old leads in yet, so a start could duplicate one of them.
	ErrDeferred = errors.New("the scope's old leads are not all brought in yet")
	// ErrConflict: two sessions claim the target; a person confirms one first.
	ErrConflict = errors.New("two sessions claim the target")
)

// Target is what a lead leads.
type Target struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// Valid says the target is one the ledger keeps.
func (t Target) Valid() bool {
	return (t.Kind == KindLane || t.Kind == KindIssue) && t.Ref != "" && len(t.Ref) <= maxRef &&
		!strings.ContainsAny(t.Ref, " \t\r\n")
}

func (t Target) key() string { return t.Kind + " " + t.Ref }

// Lead is one target's record. Session is "" for a target that has only Autopilot's choice.
type Lead struct {
	Target  Target    `json:"target"`
	Session string    `json:"session"`
	Machine string    `json:"machine"`
	State   string    `json:"state"`
	Version int64     `json:"version"`
	Request string    `json:"request,omitempty"`
	At      time.Time `json:"at"`
	// Conflicts are the other sessions that the import found claiming the target (#8108): no
	// new start until a person confirms one lead. Both sessions and their work stay.
	Conflicts []Claim `json:"conflicts,omitempty"`
	// Dismissed are claims a person did not confirm: an import does not bring them back.
	Dismissed []string `json:"dismissed,omitempty"`
	// Autopilot says Autopilot may start and restart the target's lead; AutopilotSet that a
	// person chose it, so the import of the old scheduler's work does not change it (#8108).
	Autopilot    bool `json:"autopilot,omitempty"`
	AutopilotSet bool `json:"autopilotSet,omitempty"`
}

// Claim is a session that claims a target it does not hold.
type Claim struct {
	Session string `json:"session"`
	Machine string `json:"machine"`
	State   string `json:"state"`
}

// Live says the lead holds its target: pending, queued or active.
func (l Lead) Live() bool { return l.Session != "" && l.State != Ended }

// kept says the record has something to keep past KeptEnded: a live lead, a claim or
// Autopilot's choice.
func (l Lead) kept() bool { return l.Live() || len(l.Conflicts) > 0 || l.Autopilot }

// Record is a scope's leads by target.
type Record struct {
	Revision uint64          `json:"revision"`
	Leads    map[string]Lead `json:"leads"`
	// Imported is when each machine of the scope brought its old leads in; Scheduled when it
	// brought in the old Autopilot's open work (#8108).
	Imported  map[string]time.Time `json:"imported,omitempty"`
	Scheduled map[string]time.Time `json:"scheduled,omitempty"`
	// Cutover is when every machine of the scope had brought its old leads in: from then on
	// every start goes through these records, and the old start paths are fenced.
	Cutover *time.Time `json:"cutover,omitempty"`
}

// Ledger is one scope's record in a conditional store.
type Ledger struct {
	Store store.Store
	Key   string
	Now   func() time.Time
	// Machines are the machines of the scope, which all bring their old leads in before the
	// cutover; nil is the asking machine alone (a local folder's scope).
	Machines []string
}

func (l Ledger) now() time.Time {
	if l.Now != nil {
		return l.Now().UTC()
	}
	return time.Now().UTC()
}

func (l Ledger) read(ctx context.Context) (Record, store.Condition, error) {
	r := Record{Leads: make(map[string]Lead)}
	object, err := l.Store.Get(ctx, l.Key)
	if err != nil || object == nil {
		return r, store.Absent, err
	}
	if len(object.Data) > maxBytes {
		return Record{}, store.Absent, ErrUnavailable
	}
	if err := json.Unmarshal(object.Data, &r); err != nil {
		return Record{}, store.Absent, err
	}
	if r.Leads == nil {
		r.Leads = make(map[string]Lead)
	}
	return r, store.Matching(object.ETag), nil
}

// update changes the record with a conditional write, again on a conflict. It drops the ended
// leads past KeptEnded on each write.
func (l Ledger) update(ctx context.Context, change func(*Record) (bool, error)) error {
	return store.RetryConflicts(16, ErrUnavailable, func() error {
		r, condition, err := l.read(ctx)
		if err != nil {
			return err
		}
		if changed, err := change(&r); err != nil || !changed {
			return err
		}
		data, err := r.encode(l.now())
		if err == nil {
			_, err = l.Store.Put(ctx, l.Key, data, condition)
		}
		return err
	})
}

// encode is the record to write: the old ended leads dropped and the revision moved on.
func (r *Record) encode(now time.Time) ([]byte, error) {
	r.prune(now)
	r.Revision++
	data, err := json.Marshal(r)
	if err == nil && len(data) > maxBytes {
		err = ErrFull
	}
	return data, err
}

func (r *Record) prune(now time.Time) {
	for key, lead := range r.Leads {
		if !lead.kept() && (lead.Session == "" || now.Sub(lead.At) >= KeptEnded) {
			delete(r.Leads, key)
		}
	}
}

// makeRoom makes room for one more record at the cap (#8445): the ended leads past their time
// go first, then the oldest records with nothing to keep (an ended pointer with no session in
// conflict and no Autopilot choice). It says false when every record is kept.
func (r *Record) makeRoom(now time.Time) bool {
	if len(r.Leads) < MaxLeads {
		return true
	}
	r.prune(now)
	for len(r.Leads) >= MaxLeads {
		oldest, found := "", false
		for key, lead := range r.Leads {
			if lead.kept() {
				continue
			}
			if o := r.Leads[oldest]; !found || lead.At.Before(o.At) || lead.At.Equal(o.At) && key < oldest {
				oldest, found = key, true
			}
		}
		if !found {
			return false
		}
		delete(r.Leads, oldest)
	}
	return true
}

// Lookup is the target's lead; ok is false for none, or an ended one past KeptEnded.
func (l Ledger) Lookup(ctx context.Context, t Target) (Lead, bool, error) {
	if !t.Valid() {
		return Lead{}, false, ErrInvalid
	}
	r, _, err := l.read(ctx)
	if err != nil {
		return Lead{}, false, err
	}
	lead, ok := r.Leads[t.key()]
	if ok && !lead.kept() && (lead.Session == "" || l.now().Sub(lead.At) >= KeptEnded) {
		return Lead{}, false, nil
	}
	return lead, ok, nil
}

// LookupMany is the live leads of targets, with one read (#8106: a lane board's page joins its
// leads so). An invalid target, or more than MaxLookup, is ErrInvalid.
func (l Ledger) LookupMany(ctx context.Context, targets []Target) ([]Lead, error) {
	if len(targets) > MaxLookup {
		return nil, ErrInvalid
	}
	for _, t := range targets {
		if !t.Valid() {
			return nil, ErrInvalid
		}
	}
	r, _, err := l.read(ctx)
	if err != nil {
		return nil, err
	}
	var out []Lead
	for _, t := range targets {
		if lead, ok := r.Leads[t.key()]; ok && lead.Live() {
			out = append(out, lead)
		}
	}
	return out, nil
}

// Snapshot is every lead of the scope.
func (l Ledger) Snapshot(ctx context.Context) (Record, error) {
	r, _, err := l.read(ctx)
	return r, err
}

// Reserve makes session, on host, the target's pending lead, unless the target has a live lead:
// then it is that lead, and made is false. A retry of the same request with the same session is
// the lead it made. At the cap a new target takes the place of the oldest ended pointer, and is
// refused with ErrFull only when every record is live, enrolled or in conflict; a target already
// in the record (an ended lead) can be led again. Before the scope's cutover a start is ErrDeferred,
// and while two sessions claim the target ErrConflict, with the lead that holds it (#8108).
func (l Ledger) Reserve(ctx context.Context, host string, t Target, session, request string) (Lead, bool, error) {
	if !t.Valid() || !records.IsUUID(session) || request != "" && !records.IsUUID(request) || host == "" || len(host) > 64 {
		return Lead{}, false, ErrInvalid
	}
	var out Lead
	var made bool
	err := l.update(ctx, func(r *Record) (bool, error) {
		out, made = Lead{}, false
		key := t.key()
		prev, had := r.Leads[key]
		if r.Cutover == nil {
			return false, ErrDeferred
		}
		if had && len(prev.Conflicts) > 0 {
			out = prev
			return false, ErrConflict
		}
		if had && prev.Live() {
			out = prev
			return false, nil
		}
		if !had && !r.makeRoom(l.now()) {
			return false, ErrFull
		}
		lead := Lead{Target: t, Session: session, Machine: host, State: Pending,
			Version: prev.Version + 1, Request: request, At: l.now(),
			Autopilot: prev.Autopilot, AutopilotSet: prev.AutopilotSet}
		if data, err := json.Marshal(lead); err != nil || len(key)+len(data) > MaxLeadBytes {
			return false, ErrInvalid
		}
		r.Leads[key] = lead
		out, made = lead, true
		return true, nil
	})
	return out, made, err
}

// Set changes the state, and the machine when machine is not "", of the target's lead, when the
// lead is still session's: else ErrNotHolder, with the lead that holds it. An ended lead is not
// changed again.
func (l Ledger) Set(ctx context.Context, t Target, session, state, machine string) (Lead, error) {
	switch state {
	case Pending, Queued, Active, Ended:
	default:
		return Lead{}, ErrInvalid
	}
	if !t.Valid() || len(machine) > 64 {
		return Lead{}, ErrInvalid
	}
	var out Lead
	err := l.update(ctx, func(r *Record) (bool, error) {
		lead, ok := r.Leads[t.key()]
		out = lead
		if !ok || lead.Session != session || !lead.Live() {
			return false, ErrNotHolder
		}
		if lead.State == state && (machine == "" || lead.Machine == machine) {
			return false, nil
		}
		lead.State = state
		if machine != "" {
			lead.Machine = machine
		}
		lead.Version++
		lead.At = l.now()
		r.Leads[t.key()] = lead
		out = lead
		return true, nil
	})
	return out, err
}
