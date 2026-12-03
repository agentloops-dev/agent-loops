package agentsd

import (
	"os"
	"path/filepath"
	"slices"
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
