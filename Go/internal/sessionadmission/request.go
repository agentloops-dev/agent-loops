package sessionadmission

import "context"

const (
	Snapshot      = "snapshot"
	Enroll        = "enroll"
	ReservePlaces = "reserve"
	ReleasePlaces = "release"
	Cancel        = "cancel"
	Configure     = "configure"
)

// Request carries admission metadata only. Host identity comes from the authenticated link.
type Request struct {
	Project     string           `json:"project"`
	Operation   string           `json:"operation"`
	Limits      Limits           `json:"limits,omitzero"`
	Inventory   map[string]Claim `json:"inventory,omitempty"`
	Reservation Reserve          `json:"reservation,omitzero"`
}

type Answer struct {
	Starts    map[string]Start `json:"starts,omitempty"`
	Preparing bool             `json:"preparing,omitempty"`
	Active    bool             `json:"active,omitempty"`
	Ready     bool             `json:"ready,omitempty"`
	Limits    Limits           `json:"limits,omitzero"`
	Working   int              `json:"working,omitempty"`
	Total     int              `json:"total,omitempty"`
	Claim     Claim            `json:"claim,omitzero"`
	Claims    map[string]Claim `json:"claims,omitempty"`
	Wait      string           `json:"wait,omitempty"`
}

func (l Ledger) Apply(ctx context.Context, host string, owners []string, request Request) (Answer, error) { //nolint:gocritic // hugeParam: one copy per RPC call, and its callers are outside this package

	switch request.Operation {
	case Configure:
		if err := l.Configure(ctx, request.Limits); err != nil {
			return Answer{}, err
		}
	case Enroll:
		if err := l.Enroll(ctx, host, owners, request.Limits, request.Inventory); err != nil {
			return Answer{}, err
		}
	case ReservePlaces:
		claim, err := l.Reserve(ctx, host, &request.Reservation)
		switch err {
		case ErrTotal:
			// The refusal names the limit and the count (#8542).
			r, snapErr := l.Snapshot(ctx)
			if snapErr != nil {
				return Answer{}, snapErr
			}
			return Answer{Wait: err.Error(), Limits: r.Limits, Total: len(r.Sessions)}, nil
		case ErrWorking, ErrQueue, ErrMachine, ErrWorkflow:
			return Answer{Wait: err.Error()}, nil
		}
		return Answer{Claim: claim}, err
	case ReleasePlaces:
		r := request.Reservation
		return Answer{}, l.Release(ctx, host, r.Session, r.Token, r.Total)
	case Cancel:
		r := request.Reservation
		return Answer{}, l.CancelStart(ctx, host, r.Session, r.Token)
	case Snapshot:
		if err := l.Activate(ctx, owners); err != nil {
			return Answer{}, err
		}
	default:
		return Answer{}, ErrInvalid
	}
	r, err := l.Snapshot(ctx)
	if err != nil {
		return Answer{}, err
	}
	_, ready := r.Ready[host]
	answer := Answer{Preparing: r.Preparing, Active: r.Active, Ready: ready, Limits: r.Limits, Working: r.Working(), Total: len(r.Sessions), Starts: r.Starts}
	for id, claim := range r.Sessions {
		if claim.Host == host {
			if answer.Claims == nil {
				answer.Claims = make(map[string]Claim)
			}
			answer.Claims[id] = claim
		}
	}
	return answer, nil
}
