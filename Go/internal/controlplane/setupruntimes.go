package controlplane

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// setupRuntimeCacheFor is how long one answer about the person's Macs is kept.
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
	ok     bool
}

func (c *setupRuntimeCache) get(person string, now time.Time) ([]string, bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.person == person && !c.at.IsZero() && now.Sub(c.at) < setupRuntimeCacheFor {
		return c.ids, c.ok, true
	}
	return nil, false, false
}

func (c *setupRuntimeCache) put(person string, ids []string, ok bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.person, c.ids, c.ok, c.at = person, ids, ok, now
}

// setupRuntimes is the install list for host (#8247). A Mac keeps Claude and Codex. A
// remote machine gets each runtime that is working on an online Mac of the same person.
// When no Mac answers, the list is Claude and Codex.
func (s *Service) setupRuntimes(host string) []string {
	if macPlatform(s.hostPlatform(host)) {
		return append([]string{}, hostsetup.DefaultRuntimes...)
	}
	ids, ok := s.localWorkingRuntimes(s.ownerOf(host))
	if !ok {
		return append([]string{}, hostsetup.DefaultRuntimes...)
	}
	return ids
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

// localWorkingRuntimes is the runtimes to install for person. The bool is false when no
// Mac could be asked, so the caller keeps Claude and Codex.
func (s *Service) localWorkingRuntimes(person string) ([]string, bool) {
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
	now := time.Now()
	if ids, ok, hit := s.setupRuntimesCache.get(person, now); hit {
		return ids, ok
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
	ids, ok := s.askMacsForRuntimes(macs)
	s.setupRuntimesCache.put(person, ids, ok, time.Now())
	return ids, ok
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
