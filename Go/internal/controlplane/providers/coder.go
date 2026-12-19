package providers

import (
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Guided Coder connections (#9829, epic #7791). The machine that carries the provider reads
// the deployment's sign-in methods, checks and keeps the credential, and runs Coder OAuth;
// the control plane routes, and keeps only who the credential is for (CoderConnection). It
// keeps no token, refresh token or client secret (Principle 6).

const (
	MethodProvidersDiscover = "providers/discover"
	MethodProvidersStage    = "providers/stage"
)

// stagedSecret is the key a check's secrets carry a staged credential's ID under, for
// Carried to send as ProviderCarry.staged: no secret has this name.
const stagedSecret = "@staged"

// CoderConnection is a guided Coder provider's connection (ProviderRecord.coder): the
// deployment and the Coder account it is bound to, the method and what it may do. Never a
// token. A provider is one deployment and one Coder user (#7791).
type CoderConnection struct {
	Deployment   string         `json:"deployment"`
	UserID       string         `json:"userId"`
	Username     string         `json:"username,omitempty"`
	Name         string         `json:"name,omitempty"`
	Method       string         `json:"method"`
	Scopes       []string       `json:"scopes,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
	CheckedAt    *wire.Date     `json:"checkedAt,omitempty"`
	ExpiresAt    *wire.Date     `json:"expiresAt,omitempty"`
}

func coderConnection(c *wire.ProviderCoder) *CoderConnection {
	if c == nil {
		return nil
	}
	return &CoderConnection{Deployment: c.Deployment, UserID: c.UserId, Username: deref(c.Username), Name: deref(c.Name),
		Method: c.Method, Scopes: c.Scopes, Capabilities: c.Capabilities, CheckedAt: c.CheckedAt, ExpiresAt: c.ExpiresAt}
}

// summaryCoder is a summary's coder: its state from its machine and its last list.
func (p *Providers) summaryCoder(r *ProviderRecord, l *listed) *wire.ProviderCoder {
	c := r.Coder
	if c == nil {
		return nil
	}
	state := coderconnect.StateConnected
	switch {
	case deref(r.Machine) != "" && !p.router.Online(deref(r.Machine)):
		state = coderconnect.StateCarrierOffline
	case l.code == coderconnect.Disconnected, l.code == coderconnect.Expired, l.code == coderconnect.NeedsPermission,
		l.code == coderconnect.Unreachable:
		state = l.code
	}
	out := &wire.ProviderCoder{Deployment: c.Deployment, UserId: c.UserID, Method: c.Method, State: state, Scopes: c.Scopes,
		Capabilities: c.Capabilities, CheckedAt: c.CheckedAt, ExpiresAt: c.ExpiresAt}
	out.Username, out.Name = optional(c.Username), optional(c.Name)
	return out
}

// coderStaged is a credential a carrier keeps for 10 minutes: whose and where, no secret.
type coderStaged struct {
	machine, person string
	coder           wire.ProviderCoder
	until           time.Time
}

// maxStaged bounds the staged credentials the control plane routes at once.
const maxStaged = 100

type coderStages struct {
	mu   sync.Mutex
	held map[string]coderStaged
}

func (s *coderStages) put(id string, c *coderStaged) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string]coderStaged{}
	}
	for k := range s.held {
		if time.Now().After(s.held[k].until) {
			delete(s.held, k)
		}
	}
	if len(s.held) >= maxStaged {
		return invalid("Too many Coder connections are unfinished: wait 10 minutes.")
	}
	s.held[id] = *c
	return nil
}

func (s *coderStages) get(id string) (coderStaged, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.held[id]
	if ok && time.Now().After(c.until) {
		delete(s.held, id)
		return coderStaged{}, false
	}
	return c, ok
}

func (s *coderStages) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.held, id)
}

// coderCarrier is the machine for a Coder connect: the provider's (with id), the named one,
// or the caller's first online one, which must have providers.carry/8.
func (p *Providers) coderCarrier(machine *wire.MachineRef, id *wire.ProviderID, caller Caller) (string, *ProviderRecord, error) {
	var before *ProviderRecord
	if id != nil && *id != "" {
		r, ok := p.record(string(*id))
		if !ok {
			return "", nil, invalid("There is no such provider.")
		}
		if r.preset() != coderconnect.Preset {
			return "", nil, invalid("%s isn't a Coder provider.", r.Name)
		}
		before = &r
	}
	host, err := p.carrier(&ProviderAdd{Machine: machine}, before, caller)
	if err != nil {
		return "", nil, err
	}
	if !p.router.HostCan(host, wire.CapProvidersCarry8) {
		return "", nil, invalid("%s can’t connect Coder: update Dragon Rider on it first.", p.hostName(host))
	}
	return host, before, nil
}

// discover is providers/discover.
func (p *Providers) discover(request wire.ProviderDiscover, caller Caller) (wire.ProviderDiscovered, error) { //nolint:gocritic // as the other answers
	host, _, err := p.coderCarrier(request.Machine, nil, caller)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	raw, err := Ask(p.router, host, p.hostName(host), wire.CallProvidersOauth.Name, wire.ProviderOAuthCarry{Op: "discover",
		Preset: coderconnect.Preset, Deployment: &request.Deployment, Create: request.Create}, time.Minute)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	var carried wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &carried) != nil || carried.Discovered == nil {
		return wire.ProviderDiscovered{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(host))
	}
	out := *carried.Discovered
	out.Machine, out.MachineName = optional(wire.MachineRef(host)), optional(p.hostName(host))
	return out, nil
}

// stage is providers/stage: the token goes on to the machine, which checks and keeps it for
// 10 minutes; here is only whose it is and where.
func (p *Providers) stage(request wire.ProviderStage, caller Caller) (wire.ProviderStaged, error) { //nolint:gocritic // as the other answers
	host, before, err := p.coderCarrier(request.Machine, request.ID, caller)
	if err != nil {
		return wire.ProviderStaged{}, err
	}
	method := request.Method
	raw, err := Ask(p.router, host, p.hostName(host), wire.CallProvidersOauth.Name, wire.ProviderOAuthCarry{Op: "stage",
		Preset: coderconnect.Preset, Deployment: &request.Deployment, Method: &method, Token: request.Token,
		Create: request.Create}, time.Minute)
	if err != nil {
		return wire.ProviderStaged{}, err
	}
	var carried wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &carried) != nil || carried.Coder == nil || deref(carried.Staged) == "" {
		return wire.ProviderStaged{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(host))
	}
	exceptID := ""
	if before != nil {
		exceptID = before.ID
		if err := sameCoderAccount(before, carried.Coder); err != nil {
			return wire.ProviderStaged{}, err
		}
	}
	if err := p.uniqueCoder(carried.Coder.Deployment, carried.Coder.UserId, exceptID); err != nil {
		return wire.ProviderStaged{}, err
	}
	id := *carried.Staged
	if err := p.coderStages.put(id, &coderStaged{machine: host, person: caller.Person, coder: *carried.Coder,
		until: time.Now().Add(oauthLife)}); err != nil {
		return wire.ProviderStaged{}, err
	}
	return wire.ProviderStaged{Staged: id, Machine: wire.MachineRef(host), MachineName: optional(p.hostName(host)),
		Coder: *carried.Coder}, nil
}

// sameCoderAccount refuses a credential for another deployment or Coder user than the
// provider's: its workspace IDs belong to its account, so that is a new provider (#7791).
func sameCoderAccount(before *ProviderRecord, c *wire.ProviderCoder) error {
	if before.Coder == nil {
		return nil
	}
	if before.Coder.Deployment != c.Deployment || before.Coder.UserID != c.UserId {
		return invalid("%s is %s on %s; that credential is %s on %s. Connect that account as another provider.",
			before.Name, before.Coder.Username, before.Coder.Deployment, deref(c.Username), c.Deployment)
	}
	return nil
}

// uniqueCoder refuses a second provider for one deployment and Coder user.
func (p *Providers) uniqueCoder(deployment, userID, except string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range p.providers { //nolint:gocritic // a map's values cannot be addressed
		c := h.record.Coder
		if h.record.ID != except && c != nil && c.Deployment == deployment && c.UserID == userID {
			return invalid("%s is already connected as %s, for %s on %s: connect it again there.", h.record.Name,
				h.record.Name, c.Username, deployment)
		}
	}
	return nil
}

// stagedSave readies a providers/add or providers/update that names a staged credential:
// its machine is the one that keeps it, its commands the coder-api preset at its deployment,
// and its check uses it. It gives what the record's coder is.
func (p *Providers) stagedSave(request *ProviderAdd, before *ProviderRecord, caller Caller) (*CoderConnection, error) {
	id := deref(request.Staged)
	s, ok := p.coderStages.get(id)
	if !ok || s.person != caller.Person {
		return nil, coded(coderconnect.Expired, "That Coder credential was given too long ago, or by someone else: give it again.")
	}
	machine := wire.MachineRef(s.machine)
	if request.Machine != nil && *request.Machine != machine {
		return nil, invalid("That Coder credential is kept on %s: carry the provider there.", p.hostName(s.machine))
	}
	request.Machine = &machine
	except := ""
	if before != nil {
		except = before.ID
		if err := sameCoderAccount(before, &s.coder); err != nil {
			return nil, err
		}
	}
	if err := p.uniqueCoder(s.coder.Deployment, s.coder.UserId, except); err != nil {
		return nil, err
	}
	if request.Commands == nil || before == nil {
		request.Commands = jsonValue(map[string]any{"preset": coderconnect.Preset, "url": s.coder.Deployment})
	}
	connection := coderConnection(&s.coder)
	return connection, nil
}

// coderOAuthStart is providers/oauthStart for coder-api.
func (p *Providers) coderOAuthStart(request wire.ProviderOAuthStart, caller Caller) (wire.ProviderOAuthStarted, error) { //nolint:gocritic // as the other answers
	deployment, err := coderconnect.Normalize(deref(request.Deployment))
	if err != nil {
		return wire.ProviderOAuthStarted{}, invalid("%s", errorWords(err))
	}
	if request.ID == nil || *request.ID == "" {
		if err := p.room(); err != nil {
			return wire.ProviderOAuthStarted{}, err
		}
	}
	host, before, err := p.coderCarrier(request.Machine, request.ID, caller)
	if err != nil {
		return wire.ProviderOAuthStarted{}, err
	}
	ask := wire.ProviderOAuthCarry{Op: "start", Preset: coderconnect.Preset, Deployment: &deployment, ClientId: request.ClientId,
		ClientSecret: request.ClientSecret, Create: request.Create}
	if request.Origin != nil && *request.Origin != "" {
		ask.Origin = request.Origin
	}
	raw, err := Ask(p.router, host, p.hostName(host), wire.CallProvidersOauth.Name, ask, time.Minute)
	if err != nil {
		return wire.ProviderOAuthStarted{}, err
	}
	var started wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &started) != nil || deref(started.URL) == "" || deref(started.State) == "" {
		return wire.ProviderOAuthStarted{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(host))
	}
	provider := ""
	if before != nil {
		provider = before.ID
	}
	p.oauth.put(*started.State, &oauthStarted{machine: host, person: caller.Person, preset: coderconnect.Preset,
		provider: provider, deployment: deployment, until: time.Now().Add(oauthLife)})
	return wire.ProviderOAuthStarted{URL: *started.URL, State: *started.State, Machine: wire.MachineRef(host),
		MachineName: optional(p.hostName(host))}, nil
}

// coderName is a new Coder provider's name: Coder and the deployment's host.
func coderName(deployment string) string {
	if u, err := url.Parse(deployment); err == nil && u.Host != "" {
		return "Coder " + strings.TrimPrefix(u.Host, "www.")
	}
	return "Coder"
}

// coderOAuthFinish is providers/oauthFinish for a coder-api start: its machine spends the
// code and keeps the credential, then the provider is added (or connected again) bound to
// the deployment and the Coder user it is for.
func (p *Providers) coderOAuthFinish(started *oauthStarted, request wire.ProviderOAuthFinish, caller Caller) (ProviderSummary, error) { //nolint:gocritic // as the other answers
	request2 := ProviderAdd{Kind: KindCommands, Commands: jsonValue(map[string]any{"preset": coderconnect.Preset, "url": started.deployment})}
	updating := started.provider != ""
	var before *ProviderRecord
	if updating {
		r, ok := p.record(started.provider)
		if !ok {
			return ProviderSummary{}, invalid("There is no such provider.")
		}
		before = &r
		id := wire.ProviderID(r.ID)
		request2.ID, request2.Name, request2.Commands = &id, r.Name, jsonValue(r.Commands)
	} else {
		if err := p.room(); err != nil {
			return ProviderSummary{}, err
		}
		request2.Name = strings.TrimSpace(deref(request.Name))
		if request2.Name == "" {
			request2.Name = coderName(started.deployment)
		}
	}
	id, _, _, err := p.saving(&request2, updating)
	if err != nil {
		return ProviderSummary{}, err
	}
	pid := wire.ProviderID(id)
	state := deref(request.State)
	raw, err := Ask(p.router, started.machine, p.hostName(started.machine), wire.CallProvidersOauth.Name,
		wire.ProviderOAuthCarry{Op: "finish", Preset: coderconnect.Preset, Provider: &pid, State: &state,
			Code: request.Code, Error: request.Error}, 3*time.Minute)
	if err != nil {
		return ProviderSummary{}, err
	}
	var connected wire.ProviderOAuthCarried
	if json.Unmarshal(raw, &connected) != nil || connected.Coder == nil {
		return ProviderSummary{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(started.machine))
	}
	forgetNew := func() {
		if !updating {
			// Its machine kept a credential for a provider that was not added: revoked and forgotten.
			p.forget(&ProviderRecord{ID: id, Machine: &started.machine})
		}
	}
	except := ""
	if before != nil {
		except = before.ID
		if err := sameCoderAccount(before, connected.Coder); err != nil {
			return ProviderSummary{}, err
		}
	}
	if err := p.uniqueCoder(connected.Coder.Deployment, connected.Coder.UserId, except); err != nil {
		forgetNew()
		return ProviderSummary{}, err
	}
	m := wire.MachineRef(started.machine)
	request2.Machine = &m
	summary, err := p.saveConnected(request2, updating, caller, &connectedSave{id: id, machine: started.machine,
		names: connected.SecretNames, coder: coderConnection(connected.Coder)})
	if err != nil {
		forgetNew()
	}
	return summary, err
}
