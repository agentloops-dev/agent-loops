package providers

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Google Compute Engine connections (#9932, specs/7796-gce-guided-setup §2, §3, §6): a
// service account's key, which the carrier keeps, or the identity attached to the Compute
// Engine VM that carries the provider, which needs no secret. The control plane keeps the
// method, the account and the state, never the key.

// GooglePreset is the Compute Engine preset (#1346).
const GooglePreset = "gcp-compute-api"

// The credential states (#9932, wire ProviderCredential.state; spec §3.4).
const (
	StateConnected       = "connected"
	StateDisconnected    = "disconnected"
	StateScopeMissing    = "scope_missing"
	StateAPIDisabled     = "api_disabled"
	StatePermission      = "permission_denied"
	StateBillingDisabled = "billing_disabled"
)

// credentialStates are the states a list's failure code sets.
var credentialStates = []string{StateDisconnected, StateScopeMissing, StateAPIDisabled, StatePermission, StateBillingDisabled}

// Exists is the code of an add refused because the carrier has a provider for that project
// already (#9932, spec §6): the client offers the one there is.
const Exists = "exists"

// answerDiscover is providers/discover: a Coder deployment's ways in (#9829), or
// gcp-compute-api's (#9932), which take no deployment.
func (p *Providers) answerDiscover(params json.RawMessage, caller Caller) (any, error) {
	var request wire.ProviderDiscover
	if err := requireParams(params, &request, "ProviderDiscover", "preset"); err != nil {
		return nil, err
	}
	if request.Preset == GooglePreset {
		return p.googleDiscover(&request, caller)
	}
	if deref(request.Deployment) == "" {
		return nil, invalid("Those parameters are not a ProviderDiscover.")
	}
	return p.discover(request, caller)
}

// googleDiscover is providers/discover for gcp-compute-api: the machine that will carry the
// provider says whether it is a Compute Engine VM with an attached identity, and the key is
// always a way.
func (p *Providers) googleDiscover(request *wire.ProviderDiscover, caller Caller) (wire.ProviderDiscovered, error) {
	machine, err := p.carrier(&ProviderAdd{Machine: request.Machine}, nil, caller)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	out, err := p.askGoogle(machine)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	out.Machine, out.MachineName = optional(wire.MachineRef(machine)), optional(p.hostName(machine))
	return out, nil
}

// askGoogle asks machine for its ways to connect Google.
func (p *Providers) askGoogle(machine string) (wire.ProviderDiscovered, error) {
	if !p.router.HostCan(machine, wire.CapProvidersCarry12) {
		return wire.ProviderDiscovered{}, invalid("%s can’t look for its Google identity: update Dragon Rider on it first, or give a service account key.",
			p.hostName(machine))
	}
	raw, err := Ask(p.router, machine, p.hostName(machine), wire.CallProvidersOauth.Name,
		wire.ProviderOAuthCarry{Op: "discover", Preset: GooglePreset}, time.Minute)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	var carried wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &carried) != nil || carried.Discovered == nil {
		return wire.ProviderDiscovered{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(machine))
	}
	return *carried.Discovered, nil
}

// attachedOf is the attached way in found, or nil.
func attachedOf(found *wire.ProviderDiscovered) *wire.ProviderConnectMethod {
	for i := range found.Methods {
		if found.Methods[i].Method == CredentialAttached {
			return &found.Methods[i]
		}
	}
	return nil
}

// googleSave sets a gcp-compute-api provider's credential, label and secrets before it is
// checked and kept (#9932): the label is agents-<id> unless one is given or it had one;
// the carrier has one provider for each project; attached asks the carrier whose identity
// it has and forgets a key it kept. Any other provider is left as it is.
func (p *Providers) googleSave(record *ProviderRecord, request *ProviderAdd, before *ProviderRecord, given map[string]string) error {
	commands, ok := obj(valueOf(request.Commands))
	if !ok || strOr(commands["preset"]) != GooglePreset {
		return nil
	}
	commands = cloneMap(commands)
	if strOr(commands["label"]) == "" {
		switch {
		case before != nil && before.preset() == GooglePreset:
			// It keeps the VMs it has: one made before #9932 lists the label agents.
			if label := strOr(get(before.Commands, "label")); label != "" {
				commands["label"] = label
			}
		default:
			commands["label"] = DefaultGoogleLabel(record.ID)
		}
	}
	if err := p.refuseSecondProject(record, commands); err != nil {
		return err
	}
	credential := &Credential{State: StateConnected, CheckedAt: new(records.Now())}
	key := request.Secrets[workspacecommands.GoogleSecret]
	switch method := strOr(commands["credential"]); method {
	case workspacecommands.GCPCredentialAttached:
		if key != "" {
			return invalid("Give a service account key or use this machine’s identity, not both.")
		}
		found, err := p.askGoogle(deref(record.Machine))
		if err != nil {
			return err
		}
		attached := attachedOf(&found)
		switch {
		case attached == nil:
			return invalid("%s isn’t a Compute Engine VM with a service account: give a service account key.", p.hostName(deref(record.Machine)))
		case !attached.Available:
			return invalid("%s", deref(attached.Reason))
		}
		credential.Method, credential.Account = CredentialAttached, deref(attached.Account)
		// No secret: a key it kept is forgotten on its machine.
		if slices.Contains(record.SecretNames, workspacecommands.GoogleSecret) {
			given[workspacecommands.GoogleSecret] = ""
			record.SecretNames = slices.DeleteFunc(slices.Clone(record.SecretNames), func(n string) bool { return n == workspacecommands.GoogleSecret })
		}
	case "", CredentialServiceAccountKey:
		credential.Method = CredentialServiceAccountKey
		switch {
		case key != "":
			credential.Account = workspacecommands.GoogleKeyAccount(key)
		case before != nil && before.Credential != nil && before.Credential.Method == CredentialServiceAccountKey:
			credential.Account = before.Credential.Account
		}
	default:
		return invalid("A Google Compute Engine provider’s credential is serviceAccountKey or attached, not %s.", method)
	}
	record.Credential = credential
	request.Commands = jsonValue(commands)
	return nil
}

// DefaultGoogleLabel is the label a new gcp-compute-api provider's VMs carry (#9932): its own,
// so each provider owns its VMs. Spec §3.1 says agents-<first 8 characters of the id>; an
// id here starts with its name, so the whole id is used, which is unique and at most 29
// characters of a-z, 0-9 and dashes.
func DefaultGoogleLabel(id string) string { return "agents-" + id }

// refuseSecondProject refuses a gcp-compute-api provider for a project its carrier has a
// provider for already (spec §6): a retry updates that one, and never makes a second.
func (p *Providers) refuseSecondProject(record *ProviderRecord, commands map[string]any) error {
	project := strOr(commands["project"])
	held := ""
	p.mu.Lock()
	for _, h := range p.providers { //nolint:gocritic // a map's values cannot be addressed
		other := h.record
		if other.ID != record.ID && (other.Forgotten == nil || !*other.Forgotten) && other.preset() == GooglePreset &&
			deref(other.Machine) == deref(record.Machine) && strOr(get(other.Commands, "project")) == project {
			held = other.Name
			break
		}
	}
	p.mu.Unlock()
	if held == "" {
		return nil
	}
	return coded(Exists, "You already have "+held+" for the Google Cloud project "+project+" on "+
		p.hostName(deref(record.Machine))+": use it.")
}

// summaryCredential is a summary's credential (#9932): the one kept, with its state from
// the last list. A gcp-compute-api provider kept before #9932 reads as its key's, account
// unknown.
func summaryCredential(r *ProviderRecord, l *listed) *wire.ProviderCredential {
	c := r.Credential
	if c == nil && r.preset() == GooglePreset {
		c = &Credential{Method: CredentialServiceAccountKey}
		if strOr(get(r.Commands, "credential")) == workspacecommands.GCPCredentialAttached {
			c.Method = CredentialAttached
		}
	}
	if c == nil {
		return nil
	}
	out := &wire.ProviderCredential{Method: c.Method, Account: optional(c.Account), State: StateConnected}
	if c.Team != "" {
		out.Team = &c.Team
	}
	if slices.Contains(credentialStates, l.code) {
		out.State = l.code
	}
	switch {
	case !l.checkedAt.IsZero():
		out.CheckedAt = dateOf(l.checkedAt)
	case c.CheckedAt != nil:
		out.CheckedAt = dateOf(c.CheckedAt.Time)
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
