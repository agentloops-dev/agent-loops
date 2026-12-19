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
	mu      sync.Mutex
	person  string
	at      time.Time
	ids     []string
	problem string
}

func (c *setupRuntimeCache) get(person string, now time.Time) (ids []string, problem string, hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.person == person && !c.at.IsZero() && now.Sub(c.at) < setupRuntimeCacheFor {
		return c.ids, c.problem, true
	}
	return nil, "", false
}

func (c *setupRuntimeCache) put(person string, ids []string, problem string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.person, c.ids, c.problem, c.at = person, ids, problem, now
}

// drop forgets person's answer, so Try Again asks the person's Macs again (#9560).
func (c *setupRuntimeCache) drop(person string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.person == person {
		c.person, c.ids, c.problem, c.at = "", nil, "", time.Time{}
	}
}

// setupRuntimes is the install list for host (#8247, #7952). A Mac keeps Claude and Codex.
// A remote machine gets each runtime that is working on an online Mac of the same person,
// and each supported runtime that person has an account for on one of their online
// machines. When the person has no online Mac, Claude and Codex take the place of the
// Macs' set. When a Mac is online but does not answer with its runtimes, the list is empty
// and problem says why: the host fails the runtimes step with those words, and Try Again
// asks the Mac again (#9560).
func (s *Service) setupRuntimes(host string) (ids []string, problem string) {
	if macPlatform(s.hostPlatform(host)) {
		return append([]string{}, hostsetup.DefaultRuntimes...), ""
	}
	person := s.ownerOf(host)
	if s.localRuntimes != nil || s.localAccounts != nil {
		return s.remoteSetupRuntimes(person)
	}
	now := time.Now()
	if ids, problem, hit := s.setupRuntimesCache.get(person, now); hit {
		return ids, problem
	}
	ids, problem = s.remoteSetupRuntimes(person)
	s.setupRuntimesCache.put(person, ids, problem, time.Now())
	return ids, problem
}

// remoteSetupRuntimes is what a remote machine of person installs (#7952). Each runtime
// appears once, in serverSetupOrder.
func (s *Service) remoteSetupRuntimes(person string) ([]string, string) {
	have := map[string]bool{}
	working, answered, macs := s.workingRuntimesFor(person)
	for _, id := range working {
		have[id] = true
	}
	if !answered {
		if len(macs) > 0 {
			return nil, s.runtimeChoiceProblem(macs)
		}
		for _, id := range hostsetup.DefaultRuntimes {
			have[id] = true
		}
	}
	for _, id := range s.accountRuntimesFor(person) {
		have[id] = true
	}
	return orderSetupRuntimes(have), ""
}

// runtimeChoiceProblem says that an online Mac did not answer with its runtimes (#9560):
// the person's Mac may have runtimes that the default does not, so the machine does not
// install the default. Try Again runs the runtimes step again, and this asks the Mac again.
func (s *Service) runtimeChoiceProblem(macs []string) string {
	names := make([]string, 0, len(macs))
	for _, id := range macs {
		name := id
		if s.records != nil {
			if h := s.records.Host(id); h != nil && h.Name != "" {
				name = h.Name
			}
		}
		names = append(names, "“"+name+"”")
	}
	subject, again := "Your Mac ", "your Mac"
	if len(names) > 1 {
		subject, again = "Your Macs ", "your Macs"
	}
	return subject + strings.Join(names, ", ") +
		" did not answer with the runtimes it has, so this machine installed none. Try Again asks " + again + " again."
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

// workingRuntimesFor is the runtimes working on person's online Macs. macs is each Mac
// that was asked. answered is false when a Mac did not answer, so the caller keeps Claude
// and Codex only when there was no Mac to ask.
func (s *Service) workingRuntimesFor(person string) (ids []string, answered bool, macs []string) {
	if s.localRuntimes != nil {
		ids := s.localRuntimes(person)
		if ids == nil {
			ids = []string{}
		}
		return ids, true, nil
	}
	if s.router == nil || s.records == nil || person == "" {
		return nil, false, nil
	}
	hosts := s.records.Hosts()
	for i := range hosts {
		h := &hosts[i]
		if s.ownerOf(h.ID) != person || !macPlatform(h.Platform) {
			continue
		}
		state, online := s.router.State(h.ID)
		if !online || !state.online() {
			continue
		}
		macs = append(macs, h.ID)
	}
	ids, answered = s.askMacsForRuntimes(macs)
	return ids, answered, macs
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
	hostsList := s.records.Hosts()
	for i := range hostsList {
		h := &hostsList[i]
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
			for i := range profiles {
				p := &profiles[i]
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
	for i := range list {
		r := &list[i]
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
