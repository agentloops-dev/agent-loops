package leadtargets

import (
	"context"
	"errors"
)

// The operations a machine asks of its scope's authority.
const (
	OpLookup   = "lookup"
	OpReserve  = "reserve"
	OpSet      = "set"
	OpSnapshot = "snapshot"
	// OpLookupMany reads the live leads of Targets (#8106), with no change.
	OpLookupMany = "lookup-many"
	// The move of the old leads and Autopilot (#8108).
	OpImport     = "import"
	OpImportMany = "import-many"
	OpImported   = "imported"
	OpConfirm    = "confirm"
	OpEnroll     = "enroll"
	OpEnrollMany = "enroll-many"
	OpScheduled  = "scheduled"
)

// MaxMigrationBatch bounds the entries in one import or enrollment call.
const MaxMigrationBatch = 256

// ImportEntry is one legacy session's claim on a target.
type ImportEntry struct {
	Target  Target `json:"target"`
	Session string `json:"session"`
	State   string `json:"state"`
}

// ImportResult says whether the session holds the target or its entry was refused.
type ImportResult struct {
	Holder  bool   `json:"holder,omitempty"`
	Refusal string `json:"refusal,omitempty"`
}

// Request is one operation on a scope's ledger. The host comes from the authenticated link,
// never from the request.
type Request struct {
	Project   string        `json:"project,omitempty"`
	Operation string        `json:"operation"`
	Target    Target        `json:"target,omitzero"`
	Imports   []ImportEntry `json:"imports,omitempty"`
	// Targets are for OpLookupMany or OpEnrollMany.
	Targets []Target `json:"targets,omitempty"`
	Session string   `json:"session,omitempty"`
	Request string   `json:"request,omitempty"`
	State   string   `json:"state,omitempty"`
	// Moved says the session is on the asking host now (it moved there): only that host can
	// say so, so the machine is the link's, never the request's.
	Moved bool `json:"moved,omitempty"`
	// All asks a snapshot for every lead of the scope, not the asking host's alone.
	All bool `json:"all,omitempty"`
	// Autopilot is enroll's choice; Imported says it is the import of the old scheduler's work,
	// not a person's choice.
	Autopilot bool `json:"autopilot,omitempty"`
	Imported  bool `json:"imported,omitempty"`
}

// Answer is the operation's lead, with Refusal for an error the caller shows: "full",
// "not-holder", "deferred", "conflict" or "invalid". A lookup and a snapshot say whether the
// scope has cut over, whether the asking host brought its old leads and the old scheduler's
// work in, and which machines the cutover waits for (#8108).
type Answer struct {
	Imports   []ImportResult `json:"imports,omitempty"`
	Lead      *Lead          `json:"lead,omitempty"`
	Made      bool           `json:"made,omitempty"`
	Refusal   string         `json:"refusal,omitempty"`
	Leads     []Lead         `json:"leads,omitempty"`
	Cutover   bool           `json:"cutover,omitempty"`
	Imported  bool           `json:"imported,omitempty"`
	Scheduled bool           `json:"scheduled,omitempty"`
	Waiting   []string       `json:"waiting,omitempty"`
}

// The refusals an Answer carries.
const (
	RefusalFull      = "full"
	RefusalNotHolder = "not-holder"
	RefusalInvalid   = "invalid"
	RefusalDeferred  = "deferred"
	RefusalConflict  = "conflict"
)

// Apply runs request for host on the ledger. A refusal comes back in the answer, so the
// caller on the other side of a link can tell it from a link that failed.
func (l Ledger) Apply(ctx context.Context, host string, request *Request) (Answer, error) {
	var lead Lead
	var err error
	answer := Answer{}
	switch request.Operation {
	case OpLookup:
		err = l.lookup(ctx, host, request.Target, &answer)
	case OpReserve:
		lead, answer.Made, err = l.Reserve(ctx, host, request.Target, request.Session, request.Request)
		if err == nil {
			answer.Lead = &lead
		}
	case OpSet:
		machine := ""
		if request.Moved {
			machine = host
		}
		lead, err = l.Set(ctx, request.Target, request.Session, request.State, machine)
		if err == nil || errors.Is(err, ErrNotHolder) && lead.Session != "" {
			answer.Lead = &lead
		}
	case OpLookupMany:
		answer.Leads, err = l.LookupMany(ctx, request.Targets)
	case OpSnapshot:
		var r Record
		if r, err = l.Snapshot(ctx); err == nil {
			for _, lead := range r.Leads { //nolint:gocritic // rangeValCopy: a map value cannot be addressed, so reading it copies it anyway
				if request.All || lead.Machine == host && lead.Session != "" {
					answer.Leads = append(answer.Leads, lead)
				}
			}
			l.stateOf(r, host, &answer)
		}
	case OpImportMany:
		answer.Imports, err = l.ImportMany(ctx, host, request.Imports)
	case OpEnrollMany:
		err = l.EnrollMany(ctx, request.Targets)
	case OpImport, OpImported, OpConfirm, OpEnroll, OpScheduled:
		lead, err = l.applyMigration(ctx, host, request, &answer)
	default:
		err = ErrInvalid
	}
	switch {
	case errors.Is(err, ErrFull):
		return Answer{Refusal: RefusalFull}, nil
	case errors.Is(err, ErrNotHolder):
		answer.Refusal = RefusalNotHolder
		return answer, nil
	case errors.Is(err, ErrInvalid):
		return Answer{Refusal: RefusalInvalid}, nil
	case errors.Is(err, ErrDeferred):
		return Answer{Refusal: RefusalDeferred}, nil
	case errors.Is(err, ErrConflict):
		answer.Refusal = RefusalConflict
		if lead.Session != "" {
			answer.Lead = &lead
		}
		return answer, nil
	}
	return answer, err
}

// lookup reads the target's lead and the scope's cutover state from the same record.
func (l Ledger) lookup(ctx context.Context, host string, target Target, answer *Answer) error {
	if !target.Valid() {
		return ErrInvalid
	}
	r, err := l.Snapshot(ctx)
	if err != nil {
		return err
	}
	if lead, ok := r.Leads[target.key()]; ok {
		if lead.kept() || (lead.Session != "" && l.now().Sub(lead.At) < KeptEnded) {
			answer.Lead = &lead
		}
	}
	l.stateOf(r, host, answer)
	return nil
}

func (l Ledger) stateOf(r Record, host string, answer *Answer) {
	answer.Cutover = r.Cutover != nil
	_, answer.Imported = r.Imported[host]
	_, answer.Scheduled = r.Scheduled[host]
	if !answer.Cutover {
		answer.Waiting = l.waiting(r, host)
	}
}

// Err is the refusal as the ledger's error, nil for none.
func (a *Answer) Err() error {
	switch a.Refusal {
	case "":
		return nil
	case RefusalFull:
		return ErrFull
	case RefusalNotHolder:
		return ErrNotHolder
	case RefusalDeferred:
		return ErrDeferred
	case RefusalConflict:
		return ErrConflict
	}
	return ErrInvalid
}

// applyMigration runs one operation of the move of the old leads and Autopilot (#8108).
func (l Ledger) applyMigration(ctx context.Context, host string, request *Request, answer *Answer) (Lead, error) {
	var lead Lead
	var err error
	switch request.Operation {
	case OpImport:
		lead, err = l.Import(ctx, host, request.Target, request.Session, request.State)
		if err == nil {
			answer.Lead = &lead
		}
	case OpImported:
		answer.Imported = true
		answer.Cutover, answer.Waiting, err = l.MarkImported(ctx, host)
	case OpConfirm:
		lead, err = l.Confirm(ctx, request.Target, request.Session)
		if err == nil {
			answer.Lead = &lead
		}
	case OpEnroll:
		lead, err = l.Enroll(ctx, request.Target, request.Autopilot, request.Imported)
		if err == nil {
			answer.Lead = &lead
		}
	case OpScheduled:
		answer.Scheduled = true
		err = l.MarkScheduled(ctx, host)
	}
	return lead, err
}
