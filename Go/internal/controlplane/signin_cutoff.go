package controlplane

import (
	"context"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/signin"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// joinCutoffsPrefix keeps, for each provider that can add people without an invite, when a
// removed person's tombstone with a sign-in of it first aged out (#6756). An account has no
// age that the control plane can check, so from then on an account of that provider that
// nobody has needs an admin's invite: a removed person's old sign-in stays refused with no
// record of it. Google is the only such provider.
// store-bounds: kind=document; size=1KiB a record; count=1; age=until-deleted; applied=on write
const joinCutoffsPrefix = "v1/signin/cutoffs/"

func joinCutoffKey(provider string) string { return joinCutoffsPrefix + provider + ".json" }

// joinCutoff is one provider's cutoff.
type joinCutoff struct {
	At records.Stamp `json:"at"`
}

// closeJoins writes Google's cutoff when one of those sign-ins is Google's: Google adds
// people without an invite, by an allowed domain. Call it before the tombstone that refuses the sign-ins is deleted, so
// that no reader finds neither.
func closeJoins(ctx context.Context, s store.Store, signIns []records.SignIn, at records.Stamp) error {
	for _, in := range signIns {
		if in.Provider != signin.Google {
			continue
		}
		data, err := records.Encode(joinCutoff{At: at})
		if err != nil {
			return err
		}
		if _, err := s.Put(ctx, joinCutoffKey(in.Provider), data, store.Absent); err != nil && !store.IsConflict(err) {
			return err
		}
	}
	return nil
}

// joinsClosed refuses an account that nobody has, when its provider has a cutoff. Ask it
// only after reading the people: the cutoff is written before a tombstone goes.
func (si *signIns) joinsClosed(ctx context.Context, provider string) error {
	object, err := si.s.cfg.Store.Get(ctx, joinCutoffKey(provider))
	if err != nil {
		return fail(storeUnavailable, "The sign-in settings could not be read: %v", err)
	}
	if object == nil {
		return nil
	}
	return fail(notPermitted, "This provider no longer adds people to this control plane by itself. Ask an admin for an invite. Pair with its code, and then add this sign-in under Account.")
}
