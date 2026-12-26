package provideroauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
)

// fakeGitHub is the GitHub App device flow as #9738 found it: a device code the person
// approves, an 8 hour user token with a 6 month refresh token spent once, GET /user, and
// GET /user/installations, empty until the App is installed.
type fakeGitHub struct {
	mu        sync.Mutex
	approved  bool
	denied    bool
	installed bool
	n         int
	access    map[string]bool
	refresh   map[string]bool
	refreshes int
}

func newFakeGitHub(t *testing.T) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{access: map[string]bool{}, refresh: map[string]bool{}}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	return f, s
}

func (f *fakeGitHub) pairLocked() map[string]any {
	f.n++
	a, r := fmt.Sprintf("ghu_%d", f.n), fmt.Sprintf("ghr_%d", f.n)
	f.access[a], f.refresh[r] = true, true
	return map[string]any{"access_token": a, "refresh_token": r, "expires_in": 28800,
		"refresh_token_expires_in": 15724800, "token_type": "bearer", "scope": ""}
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	bearer := func() bool { return f.access[r.Header.Get("Authorization")[len("Bearer "):]] }
	switch r.URL.Path {
	case "/login/device/code":
		answer(map[string]any{"device_code": "dc-1", "user_code": "WDJB-MJHT",
			"verification_uri": "https://github.com/login/device", "expires_in": 900, "interval": 5})
	case "/login/oauth/access_token":
		switch r.Form.Get("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			switch {
			case f.denied:
				answer(map[string]any{"error": "access_denied"})
			case !f.approved:
				answer(map[string]any{"error": "authorization_pending"})
			default:
				// A poll the first wait cancelled can still arrive here: the approval stays.
				answer(f.pairLocked())
			}
		case "refresh_token":
			f.refreshes++
			if !f.refresh[r.Form.Get("refresh_token")] {
				answer(map[string]any{"error": "bad_refresh_token"})
				return
			}
			delete(f.refresh, r.Form.Get("refresh_token"))
			answer(f.pairLocked())
		}
	case "/user":
		if !bearer() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		answer(map[string]any{"login": "agentloops-dev-agent"})
	case "/user/installations":
		if !bearer() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		count := 0
		if f.installed {
			count = 1
		}
		answer(map[string]any{"total_count": count, "installations": []any{}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func githubCarrier(t *testing.T) (*Carrier, *fakeGitHub, *memStore, *clock) {
	t.Helper()
	fake, server := newFakeGitHub(t)
	flow := GitHub()
	device := *flow.Device
	device.Base, device.API = server.URL+"/", server.URL+"/"
	device.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			return nil
		}
	}
	flow.Device, flow.API = &device, server.URL
	store := &memStore{}
	now := &clock{now: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)}
	c := &Carrier{Store: store, Flows: map[string]*Flow{flow.Preset: flow}, HTTP: server.Client(), Now: now.Now}
	return c, fake, store, now
}

func TestGitHubDeviceFlowPendingThenConnected(t *testing.T) {
	c, fake, store, _ := githubCarrier(t)
	started, err := c.StartDevice(context.Background(), CodespacesPreset)
	if err != nil {
		t.Fatal(err)
	}
	if started.UserCode != "WDJB-MJHT" || started.URL != "https://github.com/login/device" || started.State == "" ||
		started.Interval != 5*time.Second {
		t.Fatalf("started = %+v", started)
	}
	// Not typed yet: pending, and the device code stays for the next try.
	if _, err := c.FinishDevice(context.Background(), "cs", started.State, 20*time.Millisecond); code(err) != Pending {
		t.Fatalf("first finish = %v, want pending", err)
	}
	if len(store.Values("cs")) != 0 {
		t.Fatal("a pending finish kept secrets")
	}
	fake.mu.Lock()
	fake.approved = true
	fake.mu.Unlock()
	got, err := c.FinishDevice(context.Background(), "cs", started.State, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Account != "agentloops-dev-agent" || got.Installed {
		t.Fatalf("connected = %+v, want the login and not installed", got)
	}
	v := store.Values("cs")
	if v[workspacecommands.GitHubSecret] == "" || v["GITHUB_OAUTH_REFRESH_TOKEN"] == "" ||
		v["GITHUB_OAUTH_EXPIRES_AT"] != "2026-12-26T20:00:00Z" || v["GITHUB_OAUTH_REFRESH_EXPIRES_AT"] == "" {
		t.Fatalf("kept = %v", v)
	}
	if !c.Connected(v) {
		t.Fatal("the kept pair is not a connection")
	}
	// The state is spent.
	if _, err := c.FinishDevice(context.Background(), "cs", started.State, time.Second); code(err) != Expired {
		t.Fatalf("second finish = %v, want expired", err)
	}
	fake.mu.Lock()
	fake.installed = true
	fake.mu.Unlock()
	if installed, err := c.Installed(context.Background(), "cs"); err != nil || !installed {
		t.Fatalf("installed = %v, %v", installed, err)
	}
}

func TestGitHubDeviceFlowDenied(t *testing.T) {
	c, fake, _, _ := githubCarrier(t)
	fake.denied = true
	started, err := c.StartDevice(context.Background(), CodespacesPreset)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.FinishDevice(context.Background(), "cs", started.State, time.Second); code(err) != Denied {
		t.Fatalf("finish = %v, want denied", err)
	}
}

func TestGitHubDeviceCodeEnds(t *testing.T) {
	c, _, _, now := githubCarrier(t)
	started, err := c.StartDevice(context.Background(), CodespacesPreset)
	if err != nil {
		t.Fatal(err)
	}
	now.add(11 * time.Minute)
	if _, err := c.FinishDevice(context.Background(), "cs", started.State, time.Second); code(err) != Expired {
		t.Fatalf("finish = %v, want expired", err)
	}
	if _, _, err := c.Start(CodespacesPreset, ""); err == nil {
		t.Fatal("a consent page started for a device flow")
	}
}

func TestGitHubRefreshBeforeExpiry(t *testing.T) {
	c, fake, store, now := githubCarrier(t)
	connectGitHub(t, c, fake)
	if refreshed, err := c.Fresh(context.Background(), "cs"); err != nil || refreshed {
		t.Fatalf("fresh token refreshed: %v, %v", refreshed, err)
	}
	before := store.Values("cs")[workspacecommands.GitHubSecret]
	now.add(8*time.Hour - 4*time.Minute)
	if refreshed, err := c.Fresh(context.Background(), "cs"); err != nil || !refreshed {
		t.Fatalf("refresh = %v, %v", refreshed, err)
	}
	if v := store.Values("cs"); v[workspacecommands.GitHubSecret] == before || v["GITHUB_OAUTH_REFRESH_TOKEN"] == "" {
		t.Fatalf("after refresh = %v", v)
	}
	// The old refresh token is spent; one that GitHub refuses, with no newer pair, disconnects.
	now.add(8 * time.Hour)
	fake.mu.Lock()
	fake.refresh = map[string]bool{}
	fake.mu.Unlock()
	if _, err := c.Fresh(context.Background(), "cs"); code(err) != Disconnected {
		t.Fatalf("refused refresh = %v, want disconnected", err)
	}
	if store.reloads != 1 {
		t.Fatalf("reloads = %d, want 1 before it says disconnected", store.reloads)
	}
}

func TestGitHubPastedTokenReplacesConnection(t *testing.T) {
	c, fake, store, _ := githubCarrier(t)
	connectGitHub(t, c, fake)
	if err := store.Set("cs", c.Pasted(map[string]string{workspacecommands.GitHubSecret: "ghp_classic"})); err != nil {
		t.Fatal(err)
	}
	v := store.Values("cs")
	if v[workspacecommands.GitHubSecret] != "ghp_classic" || c.Connected(v) || len(v) != 1 {
		t.Fatalf("after a pasted token = %v", v)
	}
	// A public client has no revoke: forgetting is all.
	if err := c.Revoke(context.Background(), "cs"); err != nil {
		t.Fatal(err)
	}
}

func connectGitHub(t *testing.T, c *Carrier, fake *fakeGitHub) {
	t.Helper()
	started, err := c.StartDevice(context.Background(), CodespacesPreset)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.approved = true
	fake.mu.Unlock()
	if _, err := c.FinishDevice(context.Background(), "cs", started.State, time.Second); err != nil {
		t.Fatal(err)
	}
}
