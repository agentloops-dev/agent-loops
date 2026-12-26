package controlplane

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/usersettings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Sealing again (#3397, specs/3397-client-sealing). A person's own secrets are sealed to
// their machines and their clients. The control plane opens none of them. When a machine or a
// client that may hold one has no copy (it joined, or was paired, after the value was
// sealed), the control plane says control/sealingWanted to the clients that can seal again;
// one that is online calls sealing/work, opens its own copy, seals it to each recipient
// missing, and gives the copies back with sealing/add.

// sealingDebounce gathers the asks of machines that join at once into one notice.
const sealingDebounce = 2 * time.Second

// sealingWants is who is to be told control/sealingWanted, once the debounce ends.
type sealingWants struct {
	mu      sync.Mutex
	people  map[string]bool
	pending bool
	// asked is each copy already asked for, by item, version and recipient, so a copy that
	// no online client can make is asked for once, not at each sealing/work.
	asked map[string]bool
}

// mostAsked bounds sealingWants.asked; past it, it starts again.
const mostAsked = 10000

// keyed says a record's key is a P-256 public key, X9.63, as a recipient needs.
func keyed(publicKey []byte) bool { return len(publicKey) == 65 && publicKey[0] == 4 }

// clientRecipients are the clients of the people whose ones pass, with a key that has
// not run out.
func (s *Service) clientRecipients(of func(person string) bool) []wire.SealRecipient {
	now := time.Now()
	var out []wire.SealRecipient
	clients := s.records.Clients()
	for i := range clients {
		c := &clients[i]
		if !keyed(c.PublicKey) || c.Expires != nil && c.Expires.Before(now) || !of(s.PersonOf(c.ID)) {
			continue
		}
		out = append(out, wire.SealRecipient{ID: controllink.ClientRecipient(c.ID), Name: c.Name, PublicKey: c.PublicKey})
	}
	return out
}

// machineRecipients are the machines that pass, with a key.
func (s *Service) machineRecipients(takes func(host string) bool) []wire.SealRecipient {
	var out []wire.SealRecipient
	hosts := s.records.Hosts()
	for i := range hosts {
		h := &hosts[i]
		if !keyed(h.PublicKey) || !takes(h.ID) {
			continue
		}
		// Its owner, so a client knows whose lock to check its key in (#3491, D8).
		out = append(out, wire.SealRecipient{ID: controllink.MachineRecipient(h.ID), Name: cmpOr(h.Name, h.ID), PublicKey: h.PublicKey,
			Owner: optional(s.ownerOf(h.ID))})
	}
	return out
}

func sortedRecipients(list []wire.SealRecipient) []wire.SealRecipient {
	if list == nil {
		return []wire.SealRecipient{}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// userRecipients are what a person's secret is sealed to: their machines that take
// secrets, and their clients.
func (s *Service) userRecipients(user string) []wire.SealRecipient {
	out := s.machineRecipients(func(host string) bool { return s.takesUserSecrets(host) && s.ownerOf(host) == user })
	out = append(out, s.clientRecipients(func(person string) bool { return person == user })...)
	return sortedRecipients(out)
}

func recipientIDs(list []wire.SealRecipient) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, r := range list {
		out[r.ID] = true
	}
	return out
}

func (m *Methods) sealingMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	user := m.callerPerson(from)
	switch method {
	case "sealing/work":
		return m.s.sealingWork(ctx, user, from.Client)
	case "sealing/add":
		return m.sealingAdd(ctx, user, params, from)
	}
	return nil, notFound(method)
}

// sealingAdd is sealing/add: it keeps the copies a client sealed of the person's own
// secrets, then tells who must know.
func (m *Methods) sealingAdd(ctx context.Context, user string, params json.RawMessage, from Caller) (any, error) {
	request, err := require[wire.SealingAdd](params, "SealingAdd")
	if err != nil {
		return nil, err
	}
	if len(request.Items) > usersettings.MaxSecrets {
		return nil, fail(invalidParams, "Too many items.")
	}
	secrets := false
	for _, item := range request.Items {
		switch item.Item {
		case wire.SealingItemKindUserSecret:
			added, err := m.sealUserSecret(ctx, user, item)
			if err != nil {
				return nil, err
			}
			secrets = secrets || added
		default:
			return nil, fail(invalidParams, "%q is not something to seal.", item.Item)
		}
	}
	if secrets {
		m.s.userChanged(user, nil, true, from.Client)
	}
	return wire.Empty{}, nil
}

// sealUserSecret keeps the copies of one of the person's secrets, and says whether it
// added any.
func (m *Methods) sealUserSecret(ctx context.Context, user string, item wire.SealingAddItem) (bool, error) {
	values := map[string]wire.SealedEnvelope{}
	for recipient, byField := range item.Values {
		if e, ok := byField["value"]; ok && len(byField) == 1 {
			values[recipient] = e
		}
	}
	added, err := m.s.users.AddSealed(ctx, user, item.ID, item.Version, values, recipientIDs(m.s.userRecipients(user)))
	if err != nil {
		return false, userFailure(err)
	}
	return added, nil
}

// sealingWork is sealing/work for one client: each value it has a copy of whose
// recipients do not all have one. A client that has no copy of one it may hold asks the
// others to seal it for this client.
func (s *Service) sealingWork(ctx context.Context, user, client string) (wire.SealingWork, error) {
	out := wire.SealingWork{Items: []wire.SealingItem{}}
	me := controllink.ClientRecipient(client)
	items, lacks, err := s.users.Work(ctx, user, me, s.userRecipients(user))
	if err != nil {
		return out, userFailure(err)
	}
	out.Items = append(out.Items, items...)
	s.wantSealingBy(user, lacks...)
	return out, nil
}

// newAsksLocked keeps the asks not made before, and says whether there were any.
func (s *Service) newAsksLocked(asks []string) bool {
	if s.sealingWants.asked == nil || len(s.sealingWants.asked) > mostAsked {
		s.sealingWants.asked = map[string]bool{}
	}
	fresh := false
	for _, a := range asks {
		if !s.sealingWants.asked[a] {
			s.sealingWants.asked[a] = true
			fresh = true
		}
	}
	return fresh
}

// wantSealingBy asks a person's clients to seal the copies of theirs asks names.
func (s *Service) wantSealingBy(user string, asks ...string) {
	s.sealingWants.mu.Lock()
	if !s.newAsksLocked(asks) {
		s.sealingWants.mu.Unlock()
		return
	}
	if s.sealingWants.people == nil {
		s.sealingWants.people = map[string]bool{}
	}
	s.sealingWants.people[user] = true
	s.sealingWantsLocked()
}

// sealingWantsLocked tells, once the debounce ends, everyone asked for since.
func (s *Service) sealingWantsLocked() {
	defer s.sealingWants.mu.Unlock()
	if s.sealingWants.pending {
		return
	}
	s.sealingWants.pending = true
	time.AfterFunc(sealingDebounce, func() {
		s.sealingWants.mu.Lock()
		people := s.sealingWants.people
		s.sealingWants.people, s.sealingWants.pending = nil, false
		s.sealingWants.mu.Unlock()
		for _, person := range slices.Sorted(maps.Keys(people)) {
			s.router.TellPerson(person, wire.NotifyControlSealingWanted.Name, wire.Empty{})
		}
	})
}

// takesUserSecrets says a machine opens the secrets its person's clients seal to it.
func (s *Service) takesUserSecrets(host string) bool {
	h := s.records.Host(host)
	return h != nil && slices.Contains(hostCapabilities(h), wire.CapHostUserSettings2)
}

// machineOfRecipient is the machine a recipient names, or "".
func machineOfRecipient(recipient string) string {
	host, _ := strings.CutPrefix(recipient, "m:")
	if host == recipient {
		return ""
	}
	return host
}

// cmpOr is a, or b when a is empty.
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
