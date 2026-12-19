package providers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Google Compute Engine connections (#9932, specs/7796-gce-guided-setup §3, §6). The
// carrier is a fake: the preset's own tests use the fake Google server.

const googleKey = `{"type":"service_account","client_email":"walker@p.iam.gserviceaccount.com","private_key":"-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----\n"}`

func gcpCommands(project string, more ...any) map[string]any {
	c := map[string]any{"preset": GooglePreset, "project": project, "zone": "us-west1-b"}
	for i := 0; i+1 < len(more); i += 2 {
		c[more[i].(string)] = more[i+1]
	}
	return c
}

// googleCarrier answers providers/oauth's discover as a Compute Engine VM with an attached
// identity whose access scopes allow Compute Engine, or not.
func googleCarrier(h *harness, available bool) {
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersOauth.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderOAuthCarry
		must(h.t, json.Unmarshal(params, &ask))
		if ask.Op != "discover" || ask.Preset != GooglePreset {
			h.t.Errorf("asked %+v", ask)
		}
		account, project := "carrier@p.iam.gserviceaccount.com", "p"
		attached := wire.ProviderConnectMethod{Method: CredentialAttached, Available: available, Account: &account, Project: &project}
		if !available {
			attached.Reason = new("This VM’s access scopes leave out Compute Engine.")
		}
		return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Discovered: &wire.ProviderDiscovered{
			Deployment: "https://compute.googleapis.com", Methods: []wire.ProviderConnectMethod{attached,
				{Method: CredentialServiceAccountKey, Available: true}}}})})
	}
}

func TestAGoogleProviderWithAKeyNamesItsAccountAndOwnsItsVMs(t *testing.T) {
	h := newHarness(t)
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands", "commands": gcpCommands("p"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}})
	summary := out.(ProviderSummary)
	c := summary.Credential
	if c == nil || c.Method != CredentialServiceAccountKey || deref(c.Account) != "walker@p.iam.gserviceaccount.com" ||
		c.State != StateConnected || c.CheckedAt == nil || summary.Oauth != nil {
		t.Fatalf("%+v", c)
	}
	id := string(summary.ID)
	record, _ := h.providers.record(id)
	if label := strOr(get(record.Commands, "label")); label != "agents-"+id || len(label) > 63 {
		t.Fatalf("label %q", label)
	}
	data, _ := json.Marshal(record)
	if strings.Contains(string(data), "PRIVATE KEY") || strings.Contains(string(data), `"oauth"`) {
		t.Fatalf("%s", data)
	}
	// An update with no key and no label keeps both, and the account.
	out = h.must(MethodProvidersUpdate, map[string]any{"id": id, "name": "Google", "kind": "commands", "commands": gcpCommands("p")})
	record, _ = h.providers.record(id)
	if strOr(get(record.Commands, "label")) != "agents-"+id || deref(out.(ProviderSummary).Credential.Account) != "walker@p.iam.gserviceaccount.com" {
		t.Fatalf("%+v %+v", record.Commands, out.(ProviderSummary).Credential)
	}
	// One provider for each carrier and project: a second is refused, and names the first.
	_, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google again", "kind": "commands", "commands": gcpCommands("p"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}})
	if reason(err) != Exists || !strings.Contains(err.Error(), "You already have Google for the Google Cloud project p on carrier") {
		t.Fatalf("%v", err)
	}
	// Another project is another provider, and a label given is kept.
	out = h.must(MethodProvidersAdd, map[string]any{"name": "Google 2", "kind": "commands", "commands": gcpCommands("q", "label", "mine"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}})
	record, _ = h.providers.record(string(out.(ProviderSummary).ID))
	if strOr(get(record.Commands, "label")) != "mine" {
		t.Fatalf("%+v", record.Commands)
	}
}

func TestAGoogleProviderWithTheAttachedIdentityKeepsNoSecret(t *testing.T) {
	h := newHarness(t)
	h.carry()
	googleCarrier(h, true)
	found := h.must(MethodProvidersDiscover, map[string]any{"preset": GooglePreset}).(wire.ProviderDiscovered)
	if len(found.Methods) != 2 || found.Methods[0].Method != CredentialAttached || deref(found.Methods[0].Account) != "carrier@p.iam.gserviceaccount.com" ||
		found.Machine == nil || string(*found.Machine) != carrier {
		t.Fatalf("%+v", found)
	}
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "attached")})
	summary := out.(ProviderSummary)
	if c := summary.Credential; c == nil || c.Method != CredentialAttached || deref(c.Account) != "carrier@p.iam.gserviceaccount.com" ||
		len(summary.Secrets) != 0 {
		t.Fatalf("%+v %+v", c, summary.Secrets)
	}
	for _, a := range h.router.asks() {
		if a.method == wire.CallProvidersKeepSecrets.Name {
			t.Fatalf("secrets were kept: %s", a.params)
		}
	}
	// A key with the attached identity is refused.
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google 2", "kind": "commands",
		"commands": gcpCommands("q", "credential", "attached"), "secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}}); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Fatalf("%v", err)
	}
	// A key provider changed to the attached identity: its machine forgets the key.
	keyed := h.must(MethodProvidersAdd, map[string]any{"name": "Google 3", "kind": "commands", "commands": gcpCommands("r"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}}).(ProviderSummary)
	changed := h.must(MethodProvidersUpdate, map[string]any{"id": keyed.ID, "name": "Google 3", "kind": "commands",
		"commands": gcpCommands("r", "credential", "attached")}).(ProviderSummary)
	if changed.Credential.Method != CredentialAttached || changed.Secrets["GOOGLE_SERVICE_ACCOUNT_KEY"] {
		t.Fatalf("%+v %+v", changed.Credential, changed.Secrets)
	}
	asks := h.router.asks()
	last := asks[len(asks)-1]
	for _, a := range asks {
		if a.method == wire.CallProvidersKeepSecrets.Name {
			last = a
		}
	}
	var keep wire.ProviderSecretsKeep
	if json.Unmarshal(last.params, &keep) != nil || keep.Secrets["GOOGLE_SERVICE_ACCOUNT_KEY"] != "" ||
		len(keep.Secrets) != 1 {
		t.Fatalf("the last keep was %s", last.params)
	}
}

func TestTheAttachedIdentityIsRefusedWhenItCannotBeUsed(t *testing.T) {
	h := newHarness(t)
	h.carry()
	googleCarrier(h, false)
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "attached")}); err == nil || err.Error() != "This VM’s access scopes leave out Compute Engine." {
		t.Fatalf("%v", err)
	}
	// A machine that is not a Compute Engine VM says only the key.
	h.router.asking = func(string, string, json.RawMessage) json.RawMessage {
		return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderOAuthCarried{Discovered: &wire.ProviderDiscovered{
			Deployment: "https://compute.googleapis.com", Methods: []wire.ProviderConnectMethod{{Method: CredentialServiceAccountKey, Available: true}}}})})
	}
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "attached")}); err == nil || !strings.Contains(err.Error(), "isn’t a Compute Engine VM") {
		t.Fatalf("%v", err)
	}
	if _, err := h.call(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands",
		"commands": gcpCommands("p", "credential", "password")}); err == nil || !strings.Contains(err.Error(), "attached, oauth or federation") {
		t.Fatalf("%v", err)
	}
	// A carrier too old to look for its identity.
	h.router.mu.Lock()
	h.router.lacks = map[string]bool{carrier + " " + wire.CapProvidersCarry12: true}
	h.router.mu.Unlock()
	if _, err := h.call(MethodProvidersDiscover, map[string]any{"preset": GooglePreset}); err == nil ||
		!strings.Contains(err.Error(), "update Dragon Rider") {
		t.Fatalf("%v", err)
	}
	// A Coder discover still needs its deployment.
	if _, err := h.call(MethodProvidersDiscover, map[string]any{"preset": "coder-api"}); err == nil {
		t.Fatal("a Coder discover with no deployment was taken")
	}
}

// The state is the last list's (spec §3.4): a refusal says what to fix, and a good list
// or any other failure leaves it connected.
func TestAGoogleCredentialStateComesFromTheLastList(t *testing.T) {
	r := ProviderRecord{Commands: gcpCommands("p"), Credential: &Credential{Method: CredentialServiceAccountKey, Account: "a@p"}}
	at := time.Now()
	for code, want := range map[string]string{"": StateConnected, "api_disabled": StateAPIDisabled,
		"permission_denied": StatePermission, "billing_disabled": StateBillingDisabled, "scope_missing": StateScopeMissing,
		"disconnected": StateDisconnected, "unreachable": StateConnected} {
		if s := summaryCredential(&r, &listed{code: code, checkedAt: at}); s.State != want || s.CheckedAt == nil {
			t.Errorf("%q: %+v", code, s)
		}
	}
	// A gcp-compute-api provider kept before #9932 is its key's, account unknown.
	old := ProviderRecord{Commands: gcpCommands("p")}
	if s := summaryCredential(&old, &listed{}); s == nil || s.Method != CredentialServiceAccountKey || s.Account != nil {
		t.Fatalf("%+v", s)
	}
	if summaryCredential(&ProviderRecord{Commands: map[string]any{"preset": "doctl"}}, &listed{}) != nil {
		t.Fatal("a pasted token has a credential")
	}
}

// A record written before #9932 has oauth, not credential: it reads as method oauth, and
// is written with both, so an older build still sees it (spec §3.1).
func TestAnOlderOAuthRecordReadsAsTheCredential(t *testing.T) {
	var r ProviderRecord
	must(t, json.Unmarshal([]byte(`{"id":"do-1","name":"DigitalOcean","kind":"commands","secretNames":[],"capabilities":[],"contract":1,"rev":1,`+
		`"commands":{"preset":"digitalocean-api"},"oauth":{"account":"a@example.com","team":"T"}}`), &r))
	if r.Credential == nil || r.Credential.Method != CredentialOAuth || r.Credential.Account != "a@example.com" ||
		r.Credential.Team != "T" || len(r.Extra) != 0 {
		t.Fatalf("%+v %v", r.Credential, r.Extra)
	}
	data, _ := json.Marshal(r)
	var back map[string]json.RawMessage
	must(t, json.Unmarshal(data, &back))
	if string(back["oauth"]) != `{"account":"a@example.com","team":"T"}` || !strings.Contains(string(back["credential"]), `"method":"oauth"`) {
		t.Fatalf("%s", data)
	}
	// The credential adds at most 300 bytes to the record (spec §3.1).
	c, _ := json.Marshal(&Credential{Method: CredentialServiceAccountKey, Account: strings.Repeat("a", 30) + "@" + strings.Repeat("p", 30) + ".iam.gserviceaccount.com",
		State: StatePermission, CheckedAt: new(records.At(time.Now()))})
	if len(c) > 300 {
		t.Fatalf("%d bytes: %s", len(c), c)
	}
}
