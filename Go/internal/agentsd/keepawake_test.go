package agentsd

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// sessions is a fake keepAwakeSession: each session's codespace and token, and how many run.
type sessions struct {
	mu      sync.Mutex
	started []string
	running int
}

func fakeSessions(t *testing.T, lease time.Duration) *sessions {
	t.Helper()
	s := &sessions{}
	was, wasLease := keepAwakeSession, keepAwakeLease
	keepAwakeSession = func(ctx context.Context, codespace, token string) error {
		s.mu.Lock()
		s.started = append(s.started, codespace+" "+token)
		s.running++
		s.mu.Unlock()
		<-ctx.Done()
		s.mu.Lock()
		s.running--
		s.mu.Unlock()
		return nil
	}
	keepAwakeLease = lease
	t.Cleanup(func() { keepAwakeSession, keepAwakeLease = was, wasLease })
	return s
}

func (s *sessions) state() ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.started...), s.running
}

func waitUntil(t *testing.T, ok func() bool) bool {
	t.Helper()
	for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(5 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return false
}

// keepAwake holds one session with the provider's token, however often it is asked; letSleep
// ends it (#4637).
func TestACarriedCodespaceIsKeptAwakeUntilLetSleep(t *testing.T) {
	s := fakeSessions(t, time.Hour)
	d, _ := carriedDaemon(t)
	ask(t, d, wire.CallProvidersKeepSecrets.Name, wire.ProviderSecretsKeep{Provider: "p1",
		Secrets: map[string]string{"GITHUB_TOKEN": "ghp_kept"}})
	for range 3 {
		if out := ask(t, d, wire.CallProvidersSSH.Name, wire.ProviderSSH{Provider: "p1", Op: "keepAwake",
			Destination: "cs.fuzzy.main", Codespace: new("fuzzy")}); out.Error != nil {
			t.Fatal(*out.Error)
		}
	}
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 1 }) {
		t.Fatal("no session")
	}
	if started, _ := s.state(); !reflect.DeepEqual(started, []string{"fuzzy ghp_kept"}) {
		t.Fatalf("%v", started)
	}
	ask(t, d, wire.CallProvidersSSH.Name, wire.ProviderSSH{Provider: "p1", Op: "letSleep",
		Destination: "cs.fuzzy.main", Codespace: new("fuzzy")})
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 0 }) {
		t.Fatal("the session still runs")
	}
	if got := d.carried().awake.holding(); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

// A keepAwake that is not asked again ends with its lease, so a control plane that has gone
// keeps no codespace up; one asked again keeps its session.
func TestAKeepAwakeEndsWithItsLease(t *testing.T) {
	flaky.UnderLoad(t, "#10760")
	s := fakeSessions(t, 300*time.Millisecond)
	d, _ := carriedDaemon(t)
	ask(t, d, wire.CallProvidersKeepSecrets.Name, wire.ProviderSecretsKeep{Provider: "p1",
		Secrets: map[string]string{"GITHUB_TOKEN": "ghp_kept"}})
	keep := func() {
		ask(t, d, wire.CallProvidersSSH.Name, wire.ProviderSSH{Provider: "p1", Op: "keepAwake",
			Destination: "cs.fuzzy.main", Codespace: new("fuzzy")})
	}
	keep()
	for range 4 {
		time.Sleep(150 * time.Millisecond)
		keep()
	}
	if started, running := s.state(); len(started) != 1 || running != 1 {
		t.Fatalf("renewed: %v, %d running", started, running)
	}
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 0 }) {
		t.Fatal("still running after its lease")
	}
}

// A provider forgotten here ends its sessions; one with no token here starts none.
func TestAForgottenProviderLetsItsCodespacesSleep(t *testing.T) {
	s := fakeSessions(t, time.Hour)
	d, _ := carriedDaemon(t)
	if out := ask(t, d, wire.CallProvidersSSH.Name, wire.ProviderSSH{Provider: "p1", Op: "keepAwake",
		Destination: "cs.fuzzy.main", Codespace: new("fuzzy")}); out.Error == nil {
		t.Fatal("kept awake with no token")
	}
	ask(t, d, wire.CallProvidersKeepSecrets.Name, wire.ProviderSecretsKeep{Provider: "p1",
		Secrets: map[string]string{"GITHUB_TOKEN": "ghp_kept"}})
	ask(t, d, wire.CallProvidersSSH.Name, wire.ProviderSSH{Provider: "p1", Op: "keepAwake",
		Destination: "cs.fuzzy.main", Codespace: new("fuzzy")})
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 1 }) {
		t.Fatal("no session")
	}
	ask(t, d, wire.CallProvidersForget.Name, wire.ProviderForget{Provider: "p1"})
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 0 }) {
		t.Fatal("the session still runs")
	}
}

// A keepAwake that comes after the lease's timer fired, and before its callback took the
// lock, renews the session: the callback finds the new deadline and sets the timer for what
// is left (#8912, tla/KeepAwakeBugLostRenewal.cfg). Before, it ended the renewed session.
func TestARenewalBetweenTheFireAndItsCallbackKeepsTheSession(t *testing.T) {
	s := fakeSessions(t, time.Hour)
	a := &awake{}
	t.Cleanup(func() { a.letSleep("fuzzy") })
	a.keepAwake("p1", "fuzzy", "ghp_kept")
	a.mu.Lock()
	first := a.held["fuzzy"]
	// The lease has passed: the timer fires now and its callback waits for the lock.
	first.until = time.Now().Add(-time.Second)
	a.mu.Unlock()
	a.keepAwake("p1", "fuzzy", "ghp_kept") // the control plane asks again first
	a.leaseEnded("fuzzy", first)           // then the callback takes the lock
	if got := a.holding(); !reflect.DeepEqual(got, []string{"fuzzy"}) {
		t.Fatalf("the renewed session ended: holding %v", got)
	}
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 1 }) {
		t.Fatal("the renewed session does not run")
	}

	// With no ask since, the lease's end ends it.
	a.mu.Lock()
	first.until = time.Now().Add(-time.Second)
	a.mu.Unlock()
	a.leaseEnded("fuzzy", first)
	if got := a.holding(); len(got) != 0 {
		t.Fatalf("still holding %v after its lease", got)
	}
	if !waitUntil(t, func() bool { _, running := s.state(); return running == 0 }) {
		t.Fatal("the session still runs after its lease")
	}
}

// A session made again after one ends takes the newest token the asks gave: a GitHub App
// user token is refreshed every 8 hours (#9739).
func TestAKeptAwakeSessionTakesTheRefreshedToken(t *testing.T) {
	was, wasLease, wasRetry := keepAwakeSession, keepAwakeLease, keepAwakeRetry
	t.Cleanup(func() { keepAwakeSession, keepAwakeLease, keepAwakeRetry = was, wasLease, wasRetry })
	keepAwakeLease, keepAwakeRetry = time.Hour, time.Millisecond
	var mu sync.Mutex
	var tokens []string
	ended := make(chan struct{})
	keepAwakeSession = func(ctx context.Context, _, token string) error {
		mu.Lock()
		tokens = append(tokens, token)
		first := len(tokens) == 1
		mu.Unlock()
		if first {
			<-ended
			return context.Canceled
		}
		<-ctx.Done()
		return nil
	}
	a := &awake{}
	a.keepAwake("cs", "agents-1", "ghu_old")
	if !waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(tokens) == 1 }) {
		t.Fatal("no session")
	}
	a.keepAwake("cs", "agents-1", "ghu_new")
	close(ended)
	if !waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(tokens) >= 2 }) {
		t.Fatal("the session was not made again")
	}
	a.letSleep("agents-1")
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(tokens[:2], []string{"ghu_old", "ghu_new"}) {
		t.Fatalf("tokens = %v", tokens)
	}
}
