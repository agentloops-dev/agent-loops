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
)

// Request is one operation on a scope's ledger. The host comes from the authenticated link,
// never from the request.
type Request struct {
	Project   string `json:"project,omitempty"`
	Operation string `json:"operation"`
	Target    Target `json:"target,omitzero"`
	// Targets are OpLookupMany's, at most MaxLookup.
	Targets []Target `json:"targets,omitempty"`
	Session string   `json:"session,omitempty"`
	Request string   `json:"request,omitempty"`
	State   string   `json:"state,omitempty"`
	// Moved says the session is on the asking host now (it moved there): only that host can
	// say so, so the machine is the link's, never the request's.
	Moved bool `json:"moved,omitempty"`
}

// Answer is the operation's lead, with Refusal for an error the caller shows: "full",
// "not-holder" or "invalid".
type Answer struct {
	Lead    *Lead  `json:"lead,omitempty"`
	Made    bool   `json:"made,omitempty"`
	Refusal string `json:"refusal,omitempty"`
	Leads   []Lead `json:"leads,omitempty"`
}

// The refusals an Answer carries.
const (
	RefusalFull      = "full"
	RefusalNotHolder = "not-holder"
	RefusalInvalid   = "invalid"
)

// Apply runs request for host on the ledger. A refusal comes back in the answer, so the
// caller on the other side of a link can tell it from a link that failed.
func (l Ledger) Apply(ctx context.Context, host string, request Request) (Answer, error) {
	var lead Lead
	var err error
	answer := Answer{}
	switch request.Operation {
	case OpLookup:
		var ok bool
		lead, ok, err = l.Lookup(ctx, request.Target)
		if err == nil && ok {
			answer.Lead = &lead
		}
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
			for _, lead := range r.Leads {
				if lead.Machine == host {
					answer.Leads = append(answer.Leads, lead)
				}
			}
		}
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
	}
	return answer, err
}

// Err is the refusal as the ledger's error, nil for none.
func (a Answer) Err() error {
	switch a.Refusal {
	case "":
		return nil
	case RefusalFull:
		return ErrFull
	case RefusalNotHolder:
		return ErrNotHolder
	}
	return ErrInvalid
}
