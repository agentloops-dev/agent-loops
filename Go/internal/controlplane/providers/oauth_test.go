package providers

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// An OAuth connection is started and finished on the machine that will carry the
// provider; the control plane routes the two steps, keeps neither the verifier nor a token,
// and adds the provider with the account the machine says (#6072).
func TestAnOAuthConnectionIsMadeOnItsMachine(t *testing.T) {
	h := newHarness(t)
	h.carry()
	var finished wire.ProviderOAuthCarry
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersOauth.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderOAuthCarry
		must(t, json.Unmarshal(params, &ask))
		if ask.Op == "start" {
			address, state := "https://cloud.digitalocean.com/v1/oauth/authorize?state=s1", "s1"
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{URL: &address, State: &state})})
		}
		finished = ask
		account, team := "agents@example.com", "My Team"
		return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Account: &account, Team: &team,
			SecretNames: []string{"DIGITALOCEAN_API_TOKEN", "DIGITALOCEAN_OAUTH_REFRESH_TOKEN"}})})
	}
	out := h.must(MethodProvidersOAuthStart, map[string]any{"preset": "digitalocean-api"})
	started := out.(wire.ProviderOAuthStarted)
	if started.State != "s1" || string(started.Machine) != carrier || !strings.HasPrefix(started.URL, "https://cloud.digitalocean.com/") {
		t.Fatalf("%+v", started)
	}
	out = h.must(MethodProvidersOAuthFinish, map[string]any{"state": "s1", "code": "the-code"})
	summary := out.(ProviderSummary)
	if summary.Name != "DigitalOcean" || deref(summary.Preset) != "digitalocean-api" || summary.Oauth == nil ||
		deref(summary.Oauth.Account) != "agents@example.com" || deref(summary.Oauth.Team) != "My Team" ||
		summary.Oauth.State != "connected" || !summary.Secrets["DIGITALOCEAN_OAUTH_REFRESH_TOKEN"] ||
		summary.Credential == nil || summary.Credential.Method != CredentialOAuth || deref(summary.Credential.Team) != "My Team" {
		t.Fatalf("%+v", summary)
	}
	if finished.Op != "finish" || deref(finished.Code) != "the-code" || deref(finished.State) != "s1" ||
		finished.Provider == nil || string(*finished.Provider) != string(summary.ID) {
		t.Fatalf("the finish asked %+v", finished)
	}
	// No secret value went to the machine from here: it had them already.
	for _, a := range h.router.asks() {
		if a.method == wire.CallProvidersKeepSecrets.Name {
			t.Fatalf("secrets were sent: %s", a.params)
		}
		var carry wire.ProviderCarry
		if a.method == wire.CallProvidersCarry.Name && json.Unmarshal(a.params, &carry) == nil && len(carry.Secrets) > 0 {
			t.Fatalf("a call carried secrets: %s", a.params)
		}
	}
	// A state is spent once.
	_, err := h.call(MethodProvidersOAuthFinish, map[string]any{"state": "s1", "code": "the-code"})
	if reason(err) != "expired" {
		t.Fatalf("%v", err)
	}
}

func TestAnOAuthDenyAndAMachineTooOld(t *testing.T) {
	h := newHarness(t)
	h.carry()
	// DigitalOcean's Deny has no state.
	_, err := h.call(MethodProvidersOAuthFinish, map[string]any{"error": "access_denied"})
	if reason(err) != "denied" {
		t.Fatalf("%v", err)
	}
	// The machine's own reason comes through.
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		var ask wire.ProviderOAuthCarry
		_ = json.Unmarshal(params, &ask)
		if ask.Op == "start" {
			address, state := "https://example.com/a", "s2"
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{URL: &address, State: &state})})
		}
		words, code := "DigitalOcean gave Dragon Rider less than it needs.", "scope_missing"
		return rawOf(wire.ProviderCarried{Error: &words, Code: &code})
	}
	h.must(MethodProvidersOAuthStart, map[string]any{"preset": "digitalocean-api"})
	_, err = h.call(MethodProvidersOAuthFinish, map[string]any{"state": "s2", "code": "c"})
	if reason(err) != "scope_missing" {
		t.Fatalf("%v", err)
	}
	if len(h.providers.Summaries()) != 0 {
		t.Fatal("a provider was added")
	}
	// A preset with no sign-in, and a machine too old to keep one.
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": "aws-ec2-api"}); err == nil {
		t.Fatal("a preset with no flow started")
	}
	h.router.mu.Lock()
	if h.router.lacks == nil {
		h.router.lacks = map[string]bool{}
	}
	h.router.lacks[carrier+" "+wire.CapProvidersCarry3] = true
	h.router.mu.Unlock()
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": "digitalocean-api"}); err == nil ||
		!strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
}

func TestAnOAuthConnectionSaysWhenItIsDisconnected(t *testing.T) {
	r := ProviderRecord{Credential: &Credential{Method: CredentialOAuth, Account: "a@example.com"}}
	if s := summaryOAuth(&r, &listed{}); s == nil || s.State != "connected" {
		t.Fatalf("%+v", s)
	}
	if s := summaryOAuth(&r, &listed{code: "disconnected"}); s.State != "disconnected" {
		t.Fatalf("%+v", s)
	}
	if summaryOAuth(&ProviderRecord{}, &listed{}) != nil {
		t.Fatal("a pasted token is an OAuth connection")
	}
	// A pasted token replaces the connection's own secrets, but not the token's name.
	got := withoutOAuthNames([]string{"DIGITALOCEAN_API_TOKEN", "DIGITALOCEAN_OAUTH_REFRESH_TOKEN", "DIGITALOCEAN_OAUTH_SCOPE"})
	if !slices.Equal(got, []string{"DIGITALOCEAN_API_TOKEN"}) {
		t.Fatalf("%v", got)
	}
}

func reason(err error) string {
	var f *ProviderFailure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

// A codespaces-api provider connects with the GitHub App's device flow (#9739): the start
// gives the code to type, a finish before it is typed answers pending and keeps the state,
// and the provider is added with the login and not_installed until a list finds the App
// installed.
func TestACodespacesDeviceFlowWaitsForItsCode(t *testing.T) {
	h := newHarness(t)
	h.carry()
	finishes, installed := 0, false
	var asked []wire.ProviderOAuthCarry
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersOauth.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderOAuthCarry
		must(t, json.Unmarshal(params, &ask))
		asked = append(asked, ask)
		switch ask.Op {
		case "start":
			address, state, userCode, interval := "https://github.com/login/device", "d1", "WDJB-MJHT", int64(5)
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{URL: &address, State: &state,
				UserCode: &userCode, Interval: &interval})})
		case "finish":
			finishes++
			if finishes == 1 {
				words, code := "Type the code on GitHub, then come back.", "pending"
				return rawOf(wire.ProviderCarried{Error: &words, Code: &code})
			}
			login, no := "agentloops-dev-agent", false
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Account: &login, Installed: &no,
				SecretNames: []string{"GITHUB_TOKEN", "GITHUB_OAUTH_REFRESH_TOKEN"}})})
		case "check":
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Installed: &installed})})
		}
		return rawOf(wire.ProviderCarried{})
	}
	out := h.must(MethodProvidersOAuthStart, map[string]any{"preset": "codespaces-api", "flow": "device"})
	started := out.(wire.ProviderOAuthStarted)
	if started.State != "d1" || started.URL != "https://github.com/login/device" || deref(started.UserCode) != "WDJB-MJHT" ||
		started.ExpiresAt == nil || started.Interval == nil || *started.Interval != 5 {
		t.Fatalf("%+v", started)
	}
	if _, err := h.call(MethodProvidersOAuthFinish, map[string]any{"state": "d1"}); reason(err) != "pending" {
		t.Fatalf("first finish: %v", err)
	}
	if len(h.providers.Summaries()) != 0 {
		t.Fatal("a pending finish added a provider")
	}
	out = h.must(MethodProvidersOAuthFinish, map[string]any{"state": "d1"})
	summary := out.(ProviderSummary)
	if summary.Name != "GitHub" || deref(summary.Preset) != "codespaces-api" || summary.Credential == nil ||
		summary.Credential.Method != CredentialOAuth || deref(summary.Credential.Account) != "agentloops-dev-agent" ||
		summary.Credential.State != StateNotInstalled || !summary.Secrets["GITHUB_OAUTH_REFRESH_TOKEN"] {
		t.Fatalf("%+v %+v", summary, summary.Credential)
	}
	for _, a := range asked {
		if a.Op == "finish" && (a.Wait == nil || *a.Wait <= 0 || a.Code != nil) {
			t.Fatalf("the finish asked %+v", a)
		}
	}
	// A list checks the installation again while there is none.
	h.providers.Refresh(string(summary.ID))
	if c := summaryOf(t, h, string(summary.ID)).Credential; c == nil || c.State != StateNotInstalled {
		t.Fatalf("before the install: %+v", c)
	}
	installed = true
	h.providers.Refresh(string(summary.ID))
	if c := summaryOf(t, h, string(summary.ID)).Credential; c == nil || c.State != StateConnected {
		t.Fatalf("after the install: %+v", c)
	}
	checks := 0
	for _, a := range asked {
		if a.Op == "check" {
			checks++
		}
	}
	h.providers.Refresh(string(summary.ID))
	for _, a := range asked {
		if a.Op == "check" {
			checks--
		}
	}
	if checks != 0 {
		t.Fatal("a connected provider's list checked the installation")
	}
}

// A carrier too old for the device flow is said before any code is asked for (#9739).
func TestACodespacesDeviceFlowNeedsANewCarrier(t *testing.T) {
	h := newHarness(t)
	h.carry()
	if h.router.lacks == nil {
		h.router.lacks = map[string]bool{}
	}
	h.router.lacks[carrier+" "+wire.CapProvidersCarry16] = true
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": "codespaces-api"}); err == nil ||
		!strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": "digitalocean-api", "flow": "device"}); err == nil {
		t.Fatal("DigitalOcean started a device flow")
	}
}

