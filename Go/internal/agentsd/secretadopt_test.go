package agentsd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// listedSecret is name's line of list_secrets.
func listedSecret(t *testing.T, d *Daemon, name string) secretListLine {
	t.Helper()
	all, err := d.secretList("")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range all {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("%s is not listed: %+v", name, all)
	return secretListLine{}
}

// checkSignInAsks checks that runtime set-up gives name's value or refuses it as asks says, and
// that list_secrets says the same.
func checkSignInAsks(t *testing.T, d *Daemon, step, name, value string, asks bool) {
	t.Helper()
	runtime := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "claude", "XAI_API_KEY": "grok"}[name]
	got, err := d.signInKey(runtime)
	if err != nil {
		t.Fatal(err)
	}
	refused := got.Value == nil && slices.Contains(got.Refused, name)
	given := got.Value != nil && *got.Value == value
	if asks && !refused || !asks && !given {
		t.Fatalf("%s: runtime set-up for %s should ask (%v): %+v", step, name, asks, got)
	}
	if l := listedSecret(t, d, name); l.NeedsApproval != asks {
		t.Fatalf("%s: list_secrets says needsApproval %v for %s, runtime set-up %v", step, l.NeedsApproval, name, asks)
	}
}

// sealedAskSecret is sealedSecret with Ask before use on, as the control plane seals it.
func sealedAskSecret(t *testing.T, public []byte, user, name string, version int64, value string) wire.SealedUserSecret {
	t.Helper()
	ad := controllink.UserSecretADAsk(user, controllink.MachineRecipient(orgTestHost), name, version, true)
	e, err := controllink.Seal(public, controllink.UserSecretPurpose, ad, []byte(value))
	if err != nil {
		t.Fatal(err)
	}
	return wire.SealedUserSecret{Name: wire.UserSecretName(name), Version: version, Sealed: e, NeedsApproval: new(true)}
}

// #8298: a person adopts an agent's secret and changes Ask before use. Until the person's own
// copy comes here, this machine keeps the agent's copy with the flag the agent saved it with;
// list_secrets and runtime set-up both say the person's current setting, in both directions,
// and a secret of this machine only keeps its own. Every value is synthetic.
func TestAnAdoptedSecretUsesThePersonsAskBeforeUse(t *testing.T) {
	t.Parallel()

	root, home := t.TempDir(), t.TempDir()
	personalHomeFor(t, home)
	_, public := machineKeys(t, root)
	d, _ := start(t, root)
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	withPersonsApp(t, d)

	const name, value = "CLAUDE_CODE_OAUTH_TOKEN", "synthetic-8298-oauth-not-real"
	const machineOnly, machineValue = "XAI_API_KEY", "synthetic-8298-xai-not-real"
	// A connector names it, so it stays on this machine and is never offered.
	if err := os.MkdirAll(filepath.Join(home, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".agents", "mcp.json"), []byte(`{"mcpServers":{
		"xai":{"url":"https://example.invalid/mcp","headers":{"Authorization":"Bearer ${XAI_API_KEY}"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.saveSecret(machineOnly, machineValue, false); err != nil {
		t.Fatal(err)
	}
	if err := d.saveAgentSecret("", name, value, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the offer", func() bool { return sealedSecretsHere(home)[name].Offer != "" })

	send := func(secrets []wire.SealedUserSecret, waiting ...wire.UserSecretAbout) {
		t.Helper()
		d.Told(wire.NotifyMachineUserSettings.Name, mustJSON(wire.MachineUserSettings{User: "sam", Secrets: secrets, Waiting: waiting}))
	}
	listed := func(n string) secretListLine { return listedSecret(t, d, n) }
	check := func(step string, asks bool) {
		t.Helper()
		checkSignInAsks(t, d, step, name, value, asks)
		// A secret of this machine only keeps its own setting.
		checkSignInAsks(t, d, step+", the machine's own", machineOnly, machineValue, false)
	}
	check("offered", false)

	// Adopted, and the person turned Ask before use on; the person's copy is not here yet.
	send(nil, wire.UserSecretAbout{Name: name, NeedsApproval: new(true)})
	if s, ok := sealedSecretsHere(home)[name]; !ok || s.From != sealedFromAgent || !s.NoAsk {
		t.Fatalf("the agent's copy is not the one kept while the person's comes: %+v", s)
	}
	check("adopted, turned on", true)

	// Turned off again, still on its way.
	send(nil, wire.UserSecretAbout{Name: name, NeedsApproval: new(false)})
	check("adopted, turned off", false)

	// The person's copy comes, with Ask before use on; then the person turns it off.
	send([]wire.SealedUserSecret{sealedAskSecret(t, public, "sam", name, 1, value)})
	if s := sealedSecretsHere(home)[name]; s.From != sealedFromUser || s.NoAsk {
		t.Fatalf("%+v", s)
	}
	check("the person's copy, on", true)
	send([]wire.SealedUserSecret{sealedSecret(t, public, "sam", name, 2, value)})
	check("the person's copy, off", false)

	// The sync state does not read: the person's setting is not known. The person's own copy
	// keeps the flag it was sealed with; a value that is not the person's asks.
	if err := os.WriteFile(d.userSettingsSyncPath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.userScopeMu.Lock()
	d.userMark = nil
	d.userScopeMu.Unlock()
	if got, err := d.signInKey("claude"); err != nil || got.Value == nil || *got.Value != value {
		t.Fatalf("the person's own copy: %+v %v", got, err)
	}
	if got, err := d.signInKey("grok"); err != nil || got.Value != nil || len(got.Refused) != 1 || !listed(machineOnly).NeedsApproval {
		t.Fatalf("a value whose setting cannot be known was given: %+v %v", got, err)
	}
}

// checkAgentActionAsks checks that an agent's own uses of name follow asks: agents-secret
// gives the value or refuses it, fill_secret and set_ci_secret ask a person (secretIsSealed),
// and a stdio MCP server never gets a value that asks.
func checkAgentActionAsks(t *testing.T, d *Daemon, a wire.Agent, step, name, value string, asks bool) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	t.Helper()
	if got := d.secretIsSealed(a.ID, name); got != asks {
		t.Fatalf("%s: %s asks before use for an agent's action: %v, want %v", step, name, got, asks)
	}
	got, status, words := d.secretForCommand(a.ID, name)
	if asks && (status != http.StatusForbidden || got != "") || !asks && (status != http.StatusOK || got != value) {
		t.Fatalf("%s: agents-secret %s should ask (%v): status %d, %q", step, name, asks, status, words)
	}
	inServer := false
	list := d.sessionEntries(folderPath(&a), a.ID)
	for i := range list {
		e := &list[i]
		if b, _ := json.Marshal(e.server); strings.Contains(string(b), value) {
			inServer = true
		}
	}
	if inServer == asks {
		t.Fatalf("%s: a stdio MCP server has %s: %v, should ask: %v", step, name, inServer, asks)
	}
}

// #8338: an agent's actions with a secret follow the person's current Ask before use, as
// runtime set-up does (#8298): after adoption, in both directions, and asking when the sync
// state does not read. Every value is synthetic.
func TestAgentActionsUseThePersonsAskBeforeUse(t *testing.T) {
	t.Parallel()

	root, home := t.TempDir(), t.TempDir()
	personalHomeFor(t, home)
	_, public := machineKeys(t, root)
	d, _ := start(t, root)
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	withPersonsApp(t, d)
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })

	const name, value = "SHOP_API_KEY", "synthetic-8338-shop-not-real"
	if err := d.saveAgentSecret("", name, value, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the offer", func() bool { return sealedSecretsHere(home)[name].Offer != "" })
	// A stdio server that names it, written after the offer so the secret is still offered.
	must(t, os.MkdirAll(filepath.Join(home, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(home, ".agents", "mcp.json"),
		[]byte(`{"mcpServers":{"shop":{"command":"shop-mcp","env":{"KEY":"${SHOP_API_KEY}"}}}}`), 0o600))

	send := func(secrets []wire.SealedUserSecret, waiting ...wire.UserSecretAbout) {
		t.Helper()
		d.Told(wire.NotifyMachineUserSettings.Name, mustJSON(wire.MachineUserSettings{User: "sam", Secrets: secrets, Waiting: waiting}))
	}
	check := func(step string, asks bool) {
		t.Helper()
		checkAgentActionAsks(t, d, a, step, name, value, asks)
	}
	check("offered", false)

	// Adopted, and the person turned Ask before use on; this copy still has it off.
	send(nil, wire.UserSecretAbout{Name: name, NeedsApproval: new(true)})
	if s := sealedSecretsHere(home)[name]; s.From != sealedFromAgent || !s.NoAsk {
		t.Fatalf("the agent's copy is not the one kept while the person's comes: %+v", s)
	}
	check("adopted, turned on", true)
	send(nil, wire.UserSecretAbout{Name: name, NeedsApproval: new(false)})
	check("adopted, turned off", false)

	// The person's copy comes with it on, then the person turns it off.
	send([]wire.SealedUserSecret{sealedAskSecret(t, public, "sam", name, 1, value)})
	check("the person's copy, on", true)
	send([]wire.SealedUserSecret{sealedSecret(t, public, "sam", name, 2, value)})
	check("the person's copy, off", false)

	// A secret of this machine only, flag off, and a sync state that does not read: the
	// person's setting cannot be known, so it asks.
	const machineOnly, machineValue = "LOCAL_TOOL_KEY", "synthetic-8338-local-not-real"
	if err := d.saveSecret(machineOnly, machineValue, false); err != nil {
		t.Fatal(err)
	}
	if _, status, _ := d.secretForCommand(a.ID, machineOnly); status != http.StatusOK {
		t.Fatalf("a machine's own secret with the flag off: status %d", status)
	}
	must(t, os.WriteFile(d.userSettingsSyncPath(), []byte("{not json"), 0o600))
	d.userScopeMu.Lock()
	d.userMark = nil
	d.userScopeMu.Unlock()
	if !d.secretIsSealed(a.ID, machineOnly) {
		t.Fatal("a value whose setting cannot be known does not ask")
	}
	if got, status, _ := d.secretForCommand(a.ID, machineOnly); status != http.StatusForbidden || got != "" {
		t.Fatalf("agents-secret gave a value whose setting cannot be known: status %d", status)
	}
	// A name that is not set is not set, also then.
	if _, status, _ := d.secretForCommand(a.ID, "NOT_SET_8338"); status != http.StatusNotFound {
		t.Fatalf("a name that is not set: status %d", status)
	}
}
