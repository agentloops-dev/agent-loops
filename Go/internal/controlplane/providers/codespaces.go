package providers

import (
	"context"
	"encoding/json"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// checkInstalled asks the carrier of a codespaces-api provider whose GitHub App had no
// installation for the person (#9739) whether it has one now, and when it has, keeps the
// credential connected. A carrier that can't say leaves it as it is, for the next list.
func (p *Providers) checkInstalled(r *ProviderRecord) {
	machine := deref(r.Machine)
	if machine == "" || !p.router.HostCan(machine, wire.CapProvidersCarry16) {
		return
	}
	pid := wire.ProviderID(r.ID)
	raw, err := Ask(p.router, machine, p.hostName(machine), wire.CallProvidersOauth.Name,
		wire.ProviderOAuthCarry{Op: "check", Preset: r.preset(), Provider: &pid}, time.Minute)
	if err != nil {
		return
	}
	var checked wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &checked) != nil || checked.Installed == nil || !*checked.Installed {
		return
	}
	p.setCredentialState(r.ID, StateConnected)
}

// setCredentialState keeps the provider's credential in state, when it has one in another.
func (p *Providers) setCredentialState(id, state string) {
	p.mu.Lock()
	held, ok := p.providers[id]
	p.mu.Unlock()
	if !ok || held.record.Credential == nil || held.record.Credential.State == state {
		return
	}
	r := held.record
	credential := *r.Credential
	credential.State, credential.CheckedAt = state, new(records.Now())
	r.Credential = &credential
	r.Rev++
	data, err := encodeWithin(&r, &held.record)
	if err != nil {
		return
	}
	tag, err := p.store.Put(context.Background(), ProviderKey(id), data, store.Matching(held.etag))
	if err != nil {
		if store.IsConflict(err) {
			p.load()
		}
		return
	}
	p.mu.Lock()
	p.providers[id] = heldProvider{r, tag}
	p.mu.Unlock()
	p.log("provider: " + id + " credential " + state)
	p.changed()
}
