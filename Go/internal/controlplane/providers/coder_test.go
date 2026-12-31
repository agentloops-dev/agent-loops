package providers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeCoderCarrier answers providers/oauth for coder-api as a carrier would, for user,
// and records each ask.
func fakeCoderCarrier(t *testing.T, h *harness, user *string, asked *[]wire.ProviderOAuthCarry) {
	t.Helper()
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersOauth.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderOAuthCarry
		must(t, json.Unmarshal(params, &ask))
		*asked = append(*asked, ask)
		coder := wire.ProviderCoder{Deployment: "https://coder.example.com", UserId: *user, Username: new("alex-" + *user),
			Method: deref(ask.Method), State: "checking", Capabilities: []string{"list", "start", "stop", "ssh"}}
		switch ask.Op {
		case "discover":
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Discovered: &wire.ProviderDiscovered{
				Deployment: "https://coder.example.com", Methods: []wire.ProviderConnectMethod{{Method: "oauth", Available: true}}}})})
		case "stage":
			id := "staged-" + *user
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Staged: &id, Coder: &coder})})
		case "start":
			address, state := "https://coder.example.com/oauth2/authorize?state=c1", "c1"
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{URL: &address, State: &state})})
		case "finish":
			coder.Method, coder.State = "oauth", "connected"
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Coder: &coder,
				SecretNames: []string{"CODER_SESSION_TOKEN", "CODER_CONNECTION"}})})
		}
		return rawOf(wire.ProviderCarried{Error: new("no such step")})
	}
}

// A Coder token is checked and staged on the carrier, then providers/add names it: the
// control plane never has the token after it passed it on, keeps whose it is, and refuses a
// second provider for the same deployment and Coder user (#9829).
func TestACoderTokenIsStagedThenAdded(t *testing.T) {
	h := newHarness(t)
	h.carry()
	user := "u1"
	var asked []wire.ProviderOAuthCarry
	fakeCoderCarrier(t, h, &user, &asked)

	found := h.must(MethodProvidersDiscover, map[string]any{"preset": "coder-api", "deployment": "coder.example.com"}).(wire.ProviderDiscovered)
	if len(found.Methods) != 1 || string(deref(found.Machine)) != carrier {
		t.Fatalf("%+v", found)
	}
	staged := h.must(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
		"method": "token", "token": "key-secret"}).(wire.ProviderStaged)
	if staged.Staged != "staged-u1" || string(staged.Machine) != carrier || staged.Coder.UserId != "u1" {
		t.Fatalf("%+v", staged)
	}
	summary := h.must(MethodProvidersAdd, map[string]any{"name": "Coder", "kind": "commands", "staged": staged.Staged}).(ProviderSummary)
	if summary.Coder == nil || summary.Coder.UserId != "u1" || summary.Coder.State != "connected" ||
		deref(summary.Preset) != "coder-api" || !summary.Secrets["CODER_SESSION_TOKEN"] || !summary.Secrets["CODER_CONNECTION"] {
		t.Fatalf("%+v %+v", summary, summary.Coder)
	}
	var kept *wire.ProviderSecretsKeep
	for _, a := range h.router.asks() {
		if a.method == wire.CallProvidersKeepSecrets.Name {
			var k wire.ProviderSecretsKeep
			must(t, json.Unmarshal(a.params, &k))
			kept = &k
		}
		if strings.Contains(string(a.params), "key-secret") && a.method != wire.CallProvidersOauth.Name {
			t.Fatalf("the token went on in %s: %s", a.method, a.params)
		}
	}
	if kept == nil || deref(kept.Staged) != "staged-u1" || kept.Secrets[stagedSecret] != "" {
		t.Fatalf("kept %+v", kept)
	}
	// The record keeps whose it is, and no token.
	r, _ := h.providers.record(string(summary.ID))
	data, _ := json.Marshal(r)
	if r.Coder == nil || r.Coder.Deployment != "https://coder.example.com" || strings.Contains(string(data), "key-secret") {
		t.Fatalf("%s", data)
	}
	// A staged ID is spent once.
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Coder 2", "kind": "commands", "staged": staged.Staged}); reason(err) != "expired" {
		t.Fatalf("%v", err)
	}
	// The same deployment and user is the one provider.
	if _, err := h.call(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
		"method": "token", "token": "other"}); err == nil || !strings.Contains(err.Error(), "already connected") {
		t.Fatalf("%v", err)
	}
	// A rotation for the same account is staged for the provider; another account is refused.
	if _, err := h.call(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
		"method": "token", "token": "rotated", "id": string(summary.ID)}); err != nil {
		t.Fatal(err)
	}
	user = "u2"
	if _, err := h.call(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
		"method": "token", "token": "another", "id": string(summary.ID)}); err == nil || !strings.Contains(err.Error(), "another provider") {
		t.Fatalf("%v", err)
	}
	// Its carrier offline is said as the connection's state.
	h.router.setOnline(carrier, false)
	for _, s := range h.providers.Summaries() {
		if s.ID == summary.ID && (s.Coder == nil || s.Coder.State != "carrier_offline") {
			t.Fatalf("%+v", s.Coder)
		}
	}
}

// Coder OAuth is started and finished on the carrier with the deployment and the admin's
// client; the provider is named for the deployment and bound to the Coder user (#9829).
func TestACoderOAuthConnection(t *testing.T) {
	h := newHarness(t)
	h.carry()
	user := "u1"
	var asked []wire.ProviderOAuthCarry
	fakeCoderCarrier(t, h, &user, &asked)
	started := h.must(MethodProvidersOAuthStart, map[string]any{"preset": "coder-api", "deployment": "Coder.Example.com/",
		"clientId": "app", "clientSecret": "s3cret"}).(wire.ProviderOAuthStarted)
	if started.State != "c1" {
		t.Fatalf("%+v", started)
	}
	if a := asked[0]; a.Op != "start" || deref(a.Deployment) != "https://coder.example.com" || deref(a.ClientId) != "app" ||
		deref(a.ClientSecret) != "s3cret" {
		t.Fatalf("%+v", a)
	}
	summary := h.must(MethodProvidersOAuthFinish, map[string]any{"state": "c1", "code": "the-code"}).(ProviderSummary)
	if summary.Name != "Coder coder.example.com" || summary.Coder == nil || summary.Coder.Method != "oauth" ||
		summary.Coder.UserId != "u1" || deref(summary.Preset) != "coder-api" {
		t.Fatalf("%+v %+v", summary, summary.Coder)
	}
	r, _ := h.providers.record(string(summary.ID))
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "s3cret") || !strings.Contains(string(data), `"url":"https://coder.example.com"`) {
		t.Fatalf("%s", data)
	}
	// A carrier too old for Coder is refused before anything is asked.
	h.router.mu.Lock()
	h.router.lacks = map[string]bool{carrier + " " + wire.CapProvidersCarry8: true}
	h.router.mu.Unlock()
	if _, err := h.call(MethodProvidersDiscover, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com"}); err == nil ||
		!strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
}

// A staged credential reaches the carrier as ProviderCarry.staged, not as a secret.
func TestCarriedSendsAStagedCredentialApart(t *testing.T) {
	router := newFakeRouter()
	router.setOnline(carrier, true)
	var sent wire.ProviderCarry
	router.asking = func(_, _ string, params json.RawMessage) json.RawMessage {
		must(t, json.Unmarshal(params, &sent))
		return rawOf(wire.ProviderCarried{Result: rawOf(Checked{})})
	}
	machine := carrier
	c := &Carried{Record: ProviderRecord{ID: "p", Machine: &machine}, Router: router,
		Secrets: map[string]string{stagedSecret: "staged-1", "OTHER": "x"}}
	_, _ = c.Check()
	if deref(sent.Staged) != "staged-1" || sent.Secrets[stagedSecret] != "" || sent.Secrets["OTHER"] != "x" {
		t.Fatalf("%+v", sent)
	}
}

// Reconnect with its carrier offline moves the provider to the online machine the person
// chose, by a token or by Sign In, and keeps its ID and its linked machines (#10585).
func TestACoderReconnectMovesToAnOnlineCarrier(t *testing.T) {
	for _, way := range []string{"token", "oauth"} {
		t.Run(way, func(t *testing.T) {
			h := newHarness(t)
			h.carry()
			user := "u1"
			var asked []wire.ProviderOAuthCarry
			fakeCoderCarrier(t, h, &user, &asked)
			staged := h.must(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
				"method": "token", "token": "key-secret"}).(wire.ProviderStaged)
			added := h.must(MethodProvidersAdd, map[string]any{"name": "Coder", "kind": "commands", "staged": staged.Staged}).(ProviderSummary)
			id := string(added.ID)
			h.link(id, other, "scratch-1")

			h.router.setOnline(carrier, false)
			h.router.setOnline(devbox, true)
			if way == "token" {
				again := h.must(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
					"method": "token", "token": "rotated", "id": id, "machine": devbox}).(wire.ProviderStaged)
				if string(again.Machine) != devbox {
					t.Fatalf("staged on %s", again.Machine)
				}
				h.must(MethodProvidersUpdate, map[string]any{"id": id, "name": "Coder", "kind": "commands",
					"machine": devbox, "staged": again.Staged})
			} else {
				started := h.must(MethodProvidersOAuthStart, map[string]any{"preset": "coder-api",
					"deployment": "https://coder.example.com", "id": id, "machine": devbox}).(wire.ProviderOAuthStarted)
				if string(started.Machine) != devbox {
					t.Fatalf("started on %s", started.Machine)
				}
				h.must(MethodProvidersOAuthFinish, map[string]any{"state": started.State, "code": "the-code"})
			}
			s := summaryOf(t, h, id)
			if s.Machine == nil || string(*s.Machine) != devbox || s.MachineOffline != nil || s.Coder == nil ||
				s.Coder.UserId != "u1" {
				t.Fatalf("%+v %+v", s, s.Coder)
			}
			if link := LinkOf(h.records.Host(other)); link == nil || link.Provider != id {
				t.Fatalf("the linked machine lost its provider: %+v", link)
			}
			if len(h.providers.Summaries()) != 1 {
				t.Fatalf("%d providers", len(h.providers.Summaries()))
			}
		})
	}
}
