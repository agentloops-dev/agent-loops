package providers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A Google sign-in and a credential configuration file (#9935, specs/7796-gce-guided-setup
// §2, §3.2, §6). The carrier is a fake: provideroauth and the preset test the flows against
// fake Google servers.

var googleOAuthNames = []string{"GOOGLE_OAUTH_ACCESS_TOKEN", "GOOGLE_OAUTH_EXPIRES_AT", "GOOGLE_OAUTH_REFRESH_TOKEN", "GOOGLE_OAUTH_SCOPE"}

// googleSignInCarrier answers providers/oauth's start and finish as a carrier with a Google
// client, and keeps the finishes it was asked.
func googleSignInCarrier(h *harness) *[]wire.ProviderOAuthCarry {
	var finishes []wire.ProviderOAuthCarry
	n := 0
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersOauth.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderOAuthCarry
		must(h.t, json.Unmarshal(params, &ask))
		if ask.Preset != GooglePreset {
			h.t.Errorf("asked %+v", ask)
		}
		if ask.Op == "start" {
			n++
			state := fmt.Sprintf("g%d", n)
			address := "https://accounts.google.com/o/oauth2/v2/auth?state=" + state
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{URL: &address, State: &state})})
		}
		finishes = append(finishes, ask)
		account := "alex@example.com"
		return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Account: &account, SecretNames: googleOAuthNames})})
	}
	return &finishes
}

func TestAGoogleSignInIsMadeOnItsCarrier(t *testing.T) {
	h := newHarness(t)
	h.carry()
	finishes := googleSignInCarrier(h)
	// A new provider names its project and zone before the person goes to Google.
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": GooglePreset}); err == nil ||
		!strings.Contains(err.Error(), "project and the zone") {
		t.Fatalf("%v", err)
	}
	started := h.must(MethodProvidersOAuthStart, map[string]any{"preset": GooglePreset, "commands": gcpCommands("p")}).(wire.ProviderOAuthStarted)
	if started.State != "g1" || string(started.Machine) != carrier {
		t.Fatalf("%+v", started)
	}
	summary := h.must(MethodProvidersOAuthFinish, map[string]any{"state": "g1", "code": "4/c"}).(ProviderSummary)
	c := summary.Credential
	if c == nil || c.Method != CredentialOAuth || deref(c.Account) != "alex@example.com" || c.State != StateConnected ||
		summary.Name != "Google" || !summary.Secrets["GOOGLE_OAUTH_REFRESH_TOKEN"] {
		t.Fatalf("%+v %+v", c, summary)
	}
	id := string(summary.ID)
	record, _ := h.providers.record(id)
	if strOr(get(record.Commands, "credential")) != CredentialOAuth || strOr(get(record.Commands, "label")) != "agents-"+id ||
		strOr(get(record.Commands, "project")) != "p" {
		t.Fatalf("%+v", record.Commands)
	}
	if len(*finishes) != 1 || deref((*finishes)[0].Code) != "4/c" || string(*(*finishes)[0].Provider) != id {
		t.Fatalf("%+v", *finishes)
	}
	// A second sign-in for the same project is refused before Google.
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": GooglePreset, "commands": gcpCommands("p")}); reason(err) != Exists {
		t.Fatalf("%v", err)
	}
	// Reconnect connects the same provider again, with its own commands.
	h.must(MethodProvidersOAuthStart, map[string]any{"preset": GooglePreset, "id": id})
	again := h.must(MethodProvidersOAuthFinish, map[string]any{"state": "g2", "code": "4/d"}).(ProviderSummary)
	if string(again.ID) != id || again.Credential.Method != CredentialOAuth || len(h.providers.Summaries()) != 1 {
		t.Fatalf("%+v", again)
	}
	// An update keeps the sign-in; a sign-in can't be given by hand.
	kept := h.must(MethodProvidersUpdate, map[string]any{"id": id, "name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "oauth", "label", "agents-"+id)}).(ProviderSummary)
	if kept.Credential.Method != CredentialOAuth || deref(kept.Credential.Account) != "alex@example.com" {
		t.Fatalf("%+v", kept.Credential)
	}
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google 2", "kind": "commands",
		"commands": gcpCommands("q", "credential", "oauth")}); err == nil || !strings.Contains(err.Error(), "Connect Google") {
		t.Fatalf("%v", err)
	}
	// A key replaces the sign-in: its machine forgets the sign-in's tokens.
	keyed := h.must(MethodProvidersUpdate, map[string]any{"id": id, "name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "label", "agents-"+id), "secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}}).(ProviderSummary)
	if keyed.Credential.Method != CredentialServiceAccountKey || keyed.Secrets["GOOGLE_OAUTH_REFRESH_TOKEN"] {
		t.Fatalf("%+v %+v", keyed.Credential, keyed.Secrets)
	}
	var keep wire.ProviderSecretsKeep
	for _, a := range h.router.asks() {
		if a.method == wire.CallProvidersKeepSecrets.Name {
			must(t, json.Unmarshal(a.params, &keep))
		}
	}
	if v, ok := keep.Secrets["GOOGLE_OAUTH_REFRESH_TOKEN"]; !ok || v != "" || keep.Secrets["GOOGLE_SERVICE_ACCOUNT_KEY"] == "" {
		t.Fatalf("the last keep was %+v", keep.Secrets)
	}
	// A carrier too old for a Google sign-in.
	h.router.mu.Lock()
	h.router.lacks = map[string]bool{carrier + " " + wire.CapProvidersCarry13: true}
	h.router.mu.Unlock()
	if _, err := h.call(MethodProvidersOAuthStart, map[string]any{"preset": GooglePreset, "commands": gcpCommands("q")}); err == nil ||
		!strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
}

const googleConfig = `{"type":"external_account","audience":"//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/pool/providers/github",` +
	`"subject_token_type":"urn:ietf:params:oauth:token-type:jwt","token_url":"https://sts.googleapis.com/v1/token",` +
	`"service_account_impersonation_url":"https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/fed@p.iam.gserviceaccount.com:generateAccessToken",` +
	`"credential_source":{"file":"/var/run/token"}}`

func TestAGoogleProviderWithACredentialConfiguration(t *testing.T) {
	h := newHarness(t)
	h.carry()
	federation := gcpCommands("p", "credential", "federation")
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands", "commands": federation,
		"secrets": map[string]string{"GOOGLE_CREDENTIAL_CONFIG": googleConfig}}).(ProviderSummary)
	if c := out.Credential; c == nil || c.Method != CredentialFederation || deref(c.Account) != "fed@p.iam.gserviceaccount.com" ||
		!out.Secrets["GOOGLE_CREDENTIAL_CONFIG"] {
		t.Fatalf("%+v %+v", out.Credential, out.Secrets)
	}
	// An update with no file keeps it, and its account.
	id := string(out.ID)
	kept := h.must(MethodProvidersUpdate, map[string]any{"id": id, "name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "federation", "label", "agents-"+id)}).(ProviderSummary)
	if deref(kept.Credential.Account) != "fed@p.iam.gserviceaccount.com" {
		t.Fatalf("%+v", kept.Credential)
	}
	for words, add := range map[string]map[string]any{
		"not to Google's STS": {"commands": gcpCommands("q", "credential", "federation"),
			"secrets": map[string]string{"GOOGLE_CREDENTIAL_CONFIG": strings.Replace(googleConfig, "sts.googleapis.com", "evil.example", 1)}},
		"Choose the credential configuration file": {"commands": gcpCommands("q", "credential", "federation")},
		"not both": {"commands": gcpCommands("q", "credential", "federation"),
			"secrets": map[string]string{"GOOGLE_CREDENTIAL_CONFIG": googleConfig, "GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}},
		"with credential federation": {"commands": gcpCommands("q"), "secrets": map[string]string{"GOOGLE_CREDENTIAL_CONFIG": googleConfig}},
	} {
		add["name"], add["kind"] = "Google 2", "commands"
		if _, err := h.call(MethodProvidersAdd, add); err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("%s: %v", words, err)
		}
	}
	h.router.mu.Lock()
	h.router.lacks = map[string]bool{carrier + " " + wire.CapProvidersCarry13: true}
	h.router.mu.Unlock()
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google 3", "kind": "commands", "commands": gcpCommands("r", "credential", "federation"),
		"secrets": map[string]string{"GOOGLE_CREDENTIAL_CONFIG": googleConfig}}); err == nil || !strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
}
