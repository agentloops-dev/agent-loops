package controlplane

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// setupRuntimeCacheFor is how long one answer about the person's Macs and accounts is kept.
// machine/setupWork is polled about every 5 seconds, and each ask waits up to 3 seconds.
const setupRuntimeCacheFor = 30 * time.Second

// serverSetupOrder is the runtimes a remote machine can install (#8247). Copilot and
// Cursor stay out: a server does not run their install scripts.
var serverSetupOrder = []string{"claude", "codex", "grok", "opencode", "antigravity"}

// setupRuntimeCache is the last answer for one person.
type setupRuntimeCache struct {
	mu     sync.Mutex
	person string
	at     time.Time
	ids    []string
}

func (c *setupRuntimeCache) get(person string, now time.Time) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.person == person && !c.at.IsZero() && now.Sub(c.at) < setupRuntimeCacheFor {
		return c.ids, true
	}
	return nil, false
}

func (c *setupRuntimeCache) put(person string, ids []string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.person, c.ids, c.at = person, ids, now
}

// setupRuntimes is the install list for host (#8247, #7952). A Mac keeps Claude and Codex.
// A remote machine gets each runtime that is working on an online Mac of the same person,
// and each supported runtime that person has an account for on one of their online
// machines. When no Mac answers, Claude and Codex take the place of the Macs' set.
func (s *Service) setupRuntimes(host string) []string {
	if macPlatform(s.hostPlatform(host)) {
		return append([]string{}, hostsetup.DefaultRuntimes...)
	}
	person := s.ownerOf(host)
	if s.localRuntimes != nil || s.localAccounts != nil {
		return s.remoteSetupRuntimes(person)
	}
	now := time.Now()
	if ids, hit := s.setupRuntimesCache.get(person, now); hit {
		return ids
	}
	ids := s.remoteSetupRuntimes(person)
	s.setupRuntimesCache.put(person, ids, time.Now())
	return ids
}

// remoteSetupRuntimes is what a remote machine of person installs (#7952). Each runtime
// appears once, in serverSetupOrder.
func (s *Service) remoteSetupRuntimes(person string) []string {
	have := map[string]bool{}
	working, answered := s.workingRuntimesFor(person)
	for _, id := range working {
		have[id] = true
	}
	if !answered {
		for _, id := range hostsetup.DefaultRuntimes {
			have[id] = true
		}
	}
	for _, id := range s.accountRuntimesFor(person) {
		have[id] = true
	}
	return orderSetupRuntimes(have)
}

func (s *Service) hostPlatform(host string) string {
	if s.records == nil {
		return ""
	}
	h := s.records.Host(host)
	if h == nil {
		return ""
	}
	return h.Platform
}

// macPlatform reports a host platform string from agentsd: "macOS arm64" or "macOS x86-64".
func macPlatform(platform string) bool {
	return strings.HasPrefix(strings.ToLower(platform), "macos")
}

// workingRuntimesFor is the runtimes working on person's online Macs. The bool is false
// when no Mac could be asked, so the caller keeps Claude and Codex.
func (s *Service) workingRuntimesFor(person string) ([]string, bool) {
	if s.localRuntimes != nil {
		ids := s.localRuntimes(person)
		if ids == nil {
			ids = []string{}
		}
		return ids, true
	}
	if s.router == nil || s.records == nil || person == "" {
		return nil, false
	}
	var macs []string
	for _, h := range s.records.Hosts() {
		if s.ownerOf(h.ID) != person || !macPlatform(h.Platform) {
			continue
		}
		state, online := s.router.State(h.ID)
		if !online || !state.online() {
			continue
		}
		macs = append(macs, h.ID)
	}
	return s.askMacsForRuntimes(macs)
}

// accountRuntimesFor is each supported runtime person has an account for on one of their
// online machines (#7952). The account lookup is the host's runtimes/accountProfiles.
// A runtime a server cannot install stays out, as workingSetupRuntimes keeps it out.
func (s *Service) accountRuntimesFor(person string) []string {
	if s.localAccounts != nil {
		return s.localAccounts(person)
	}
	if s.router == nil || s.records == nil || person == "" {
		return nil
	}
	var hosts []string
	for _, h := range s.records.Hosts() {
		if s.ownerOf(h.ID) != person {
			continue
		}
		state, online := s.router.State(h.ID)
		if !online || !state.online() {
			continue
		}
		hosts = append(hosts, h.ID)
	}
	return s.askHostsForAccounts(hosts)
}

func (s *Service) askHostsForAccounts(hosts []string) []string {
	if len(hosts) == 0 || s.router == nil {
		return nil
	}
	var mu sync.Mutex
	have := map[string]bool{}
	var wg sync.WaitGroup
	for _, id := range hosts {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			reply := s.router.Ask(id, wire.CallRuntimesAccountProfiles.Name, map[string]any{}, runtimePatience)
			if reply == nil || len(reply.Error) > 0 {
				return
			}
			var profiles []wire.AccountProfile
			if json.Unmarshal(reply.Result, &profiles) != nil {
				return
			}
			mu.Lock()
			for _, p := range profiles {
				if p.RuntimeID != "" {
					have[p.RuntimeID] = true
				}
			}
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return orderSetupRuntimes(have)
}

func (s *Service) askMacsForRuntimes(hosts []string) ([]string, bool) {
	if len(hosts) == 0 || s.router == nil {
		return nil, false
	}
	var mu sync.Mutex
	have := map[string]bool{}
	var answered bool
	var wg sync.WaitGroup
	for _, id := range hosts {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			reply := s.router.Ask(id, wire.CallRuntimesList.Name, map[string]any{}, runtimePatience)
			if reply == nil || len(reply.Error) > 0 {
				return
			}
			var list []wire.RuntimeStatus
			if json.Unmarshal(reply.Result, &list) != nil {
				return
			}
			mu.Lock()
			answered = true
			for _, runtimeID := range workingSetupRuntimes(list) {
				have[runtimeID] = true
			}
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	if !answered {
		return nil, false
	}
	return orderSetupRuntimes(have), true
}

// workingSetupRuntimes is the installable runtimes in list that are present. Available
// counts when allowance is spent (IsOut). NeedsSignIn counts, so setup can ask the person
// to sign in on the new machine. A missing runtime does not.
func workingSetupRuntimes(list []wire.RuntimeStatus) []string {
	have := map[string]bool{}
	for _, r := range list {
		if r.Availability.Available == nil && r.Availability.NeedsSignIn == nil {
			continue
		}
		have[r.Runtime.ID] = true
	}
	return orderSetupRuntimes(have)
}

func orderSetupRuntimes(have map[string]bool) []string {
	ids := []string{}
	for _, id := range serverSetupOrder {
		if have[id] {
			ids = append(ids, id)
		}
	}
	return ids
}
