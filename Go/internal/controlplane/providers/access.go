package providers

import (
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Who may use a provider (#1761): an admin sees every provider and starts machines from it.

// eachPerson is a router that tells each person's sessions their own copy of a notice.
type eachPerson interface {
	BroadcastControlEach(method string, params func(person string) any)
}

// isAdmin says the person is an admin. With no hook (a test), everyone is.
func (p *Providers) isAdmin(person string) bool {
	return p.hooks.IsAdmin == nil || p.hooks.IsAdmin(person)
}

// MayUse says the person may start machines from the provider: they are an admin.
func (p *Providers) MayUse(person string, _ *ProviderRecord) bool {
	return p.isAdmin(person)
}

// sees says the person is shown the provider at all.
func (p *Providers) sees(person string, r *ProviderRecord) bool {
	return p.isAdmin(person) || p.MayUse(person, r)
}

// record is the provider of that id as it is kept, or false.
func (p *Providers) record(id string) (ProviderRecord, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	held, ok := p.providers[id]
	return held.record, ok
}

// SummariesFor is the providers a person is shown: an admin, every one, with a member's
// view of only the workspaces of their own machines and those on none.
func (p *Providers) SummariesFor(person string) []ProviderSummary {
	admin := p.isAdmin(person)
	chosen := p.defaultProvider(person)
	out := []ProviderSummary{}
	ss := p.Summaries()
	awsMaking := p.awsSetupRows(person)
	for i := range ss {
		s := &ss[i]
		r, ok := p.record(string(s.ID))
		if !ok || !p.sees(person, &r) {
			continue
		}
		mayUse := p.MayUse(person, &r)
		s.MayUse = &mayUse
		if string(s.ID) == chosen {
			s.Default = new(true)
		}
		if !admin && p.hooks.OwnerOf != nil {
			mine := []MachineInfo{}
			for i := range s.Workspaces {
				w := &s.Workspaces[i]
				if maker, failed := p.failedOwner(string(s.ID), w.ID); failed {
					if maker == person {
						mine = append(mine, *w)
					}
					continue
				}
				if w.Host == nil || *w.Host == "" || p.hooks.OwnerOf(string(*w.Host)) == person {
					mine = append(mine, *w)
				}
			}
			s.Workspaces = mine
		}
		for i := range s.Workspaces {
			p.showPendingJoin(string(s.ID), person, &s.Workspaces[i])
		}
		s.Workspaces = append(s.Workspaces, awsMaking[string(s.ID)]...)
		out = append(out, *s)
	}
	return out
}

func (p *Providers) showPendingJoin(provider, person string, row *MachineInfo) {
	if p.hooks.PendingJoin == nil || row.Host != nil {
		return
	}
	host := p.pendingJoinHost(provider, row.ID)
	if host == "" {
		return
	}
	setup, known := p.hooks.PendingJoin(host, person)
	if !known {
		return
	}
	row.Setup, row.Joining, row.NotJoined = setup, nil, nil
	if setup == nil {
		return
	}
	row.SetupId = &host
	for i := range setup.Steps {
		step := &setup.Steps[i]
		if step.ID == wire.MachineSetupStepIDJoin {
			if step.State == wire.MachineSetupStateFailed {
				row.NotJoined = step.Error
			} else {
				row.Joining = new(true)
			}
			break
		}
	}
}

func (p *Providers) pendingJoinHost(provider, workspace string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.joining {
		if j.provider == provider && j.workspace == workspace {
			return j.host
		}
	}
	for i := len(p.notJoined) - 1; i >= 0; i-- {
		j := p.notJoined[i]
		if j.provider == provider && j.workspace == workspace {
			return j.host
		}
	}
	return ""
}

// adminMethods change a provider itself: only an admin's (#1761).
var adminMethods = map[string]bool{
	MethodProvidersAdd: true, MethodProvidersUpdate: true, MethodProvidersRemove: true,
	MethodProvidersOAuthStart: true, MethodProvidersOAuthFinish: true,
	MethodProvidersDiscover: true, MethodProvidersStage: true,
	MethodProvidersAWSConnectStart: true, MethodProvidersAWSConnectCheck: true, MethodProvidersAWSConnectCancel: true,
}

// refuse says why the caller may not ask method of a provider, or nil when they may.
func (p *Providers) refuse(method string, params []byte, caller Caller) error {
	if adminMethods[method] {
		if !p.isAdmin(caller.Person) {
			return fail(CodeNotPermitted, "Only an admin can change a machine provider.")
		}
		return nil
	}
	var named struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Host     string `json:"host"`
	}
	// The params are optional: none, or ones that do not read, are the defaults.
	_ = decodeJSON(params, &named)
	provider := ""
	switch method {
	case MethodProvidersOptions, MethodProvidersCreate, MethodProvidersDeleteWorkspace, MethodProvidersAWSInstances:
		provider = named.ID
	case MethodHostsLink:
		provider = named.Provider
	case MethodHostsStart:
		if h := p.records.Host(named.Host); h != nil {
			if link := LinkOf(h); link != nil {
				provider = link.Provider
			}
		}
	default:
		return nil
	}
	r, ok := p.record(provider)
	if !ok {
		return nil
	}
	if !p.sees(caller.Person, &r) {
		return invalid("There is no such provider.")
	}
	if !p.MayUse(caller.Person, &r) {
		return fail(CodeNotPermitted, "%s is for admins only.", r.Name)
	}
	return nil
}

// tellProviders tells each person's sessions the providers they are shown.
func (p *Providers) tellProviders() {
	if each, ok := p.router.(eachPerson); ok {
		each.BroadcastControlEach(NoticeProvidersChanged, func(person string) any {
			return wire.ProviderList{Providers: p.SummariesFor(person)}
		})
		return
	}
	p.router.BroadcastControl(NoticeProvidersChanged, map[string]any{"providers": p.Summaries()})
}

// Republish tells each person the providers they are shown again: after a role changed,
// what each is shown may have.
func (p *Providers) Republish() { p.tellProviders() }
