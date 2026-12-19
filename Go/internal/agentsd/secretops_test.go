package agentsd

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// secretEvents is the events of one name, oldest first.
func secretEvents(d *Daemon, name string) []wire.Event {
	d.eventMu.Lock()
	defer d.eventMu.Unlock()
	var out []wire.Event
	for i := range d.eventList {
		e := &d.eventList[i]
		if e.Name == name {
			out = append(out, *e)
		}
	}
	return out
}

// toldSecretOps hears each machine/secretOps call the daemon makes.
func toldSecretOps(d *Daemon) func() []wire.SecretOperation {
	var mu sync.Mutex
	var told []wire.SecretOperation
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if call, ok := params.(wire.MachineSecretOpsCall); ok && method == wire.CallMachineSecretOps.Name {
			mu.Lock()
			told = append(told, call.Ops...)
			mu.Unlock()
		}
		return json.RawMessage(`{}`), nil
	})
	return func() []wire.SecretOperation {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(told)
	}
}

// Each read and change of a secret is recorded (#4156): an event on the machine's stream, an
// operation for the control plane's audit (the reads a minute's batch, with a count), and the
// secret's last operation, removed with the secret. Neither the value nor its last four
// characters is in any of them.
func TestEachUseOfASecretIsRecorded(t *testing.T) {
	// The test sends the batch itself, after the last read (#6298): on a timer, a slow runner
	// split the MCP server's three reads over two batches, nine operations, not eight.
	setFor(t, &secretOpsBatch, time.Hour)
	home := t.TempDir()
	personalHomeFor(t, home)
	must(t, os.MkdirAll(filepath.Join(home, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(home, ".agents", "mcp.json"), []byte(`{"mcpServers":{
		"notes":{"url":"https://notes.example.com/${API_TOKEN}"},
		"docs":{"url":"https://docs.example.com/mcp","headers":{"Authorization":"Bearer ${DOCS_KEY}"}}}}`), 0o600))
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	told := toldSecretOps(d)
	// Each value's hint holds a character that is not in the base32 of rand.Text (#7440).
	values := []string{"flagged-4156-QX8Z", "docs-first-4156-WV9K", "docs-second-4156-JM8P", "session-4156-RB0T"}

	if err := d.saveSecret("API_TOKEN", values[0], true); err != nil {
		t.Fatal(err)
	}
	if err := d.saveSecret("DOCS_KEY", values[1], false); err != nil {
		t.Fatal(err)
	}
	if err := d.saveSecret("DOCS_KEY", values[2], false); err != nil {
		t.Fatal(err)
	}
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	if err := d.setSessionSecret(a.ID, "SESSION_KEY", values[3], "", false); err != nil {
		t.Fatal(err)
	}
	checkSecretChangesRecorded(t, d, a.ID)

	// The start gives the session its own secret and the docs server's header; the flagged
	// one waits for agentsd to fill it on each request.
	d.mcpServersFor(a.ID)
	reads := func() map[string]string { return secretReadsByName(d) }
	if got := reads(); len(got) != 2 || got["SESSION_KEY"] != "env session "+string(a.ID) || got["DOCS_KEY"] != "env docs "+string(a.ID) {
		t.Fatal(got)
	}
	p := onlySecretProxy(d)
	if _, words := d.secretProxyValues(p); words == "" {
		t.Fatal("not asked")
	}
	answerUse(t, d, openSecretUse(t, d), secretUseSession)
	for range 3 {
		if _, words := d.secretProxyValues(p); words != "" {
			t.Fatal(words)
		}
	}
	if got := reads()["API_TOKEN"]; got != "mcp notes "+string(a.ID) {
		t.Fatal(got)
	}
	// A deny is recorded too.
	go func() { _, _ = d.askSecretUse(a.ID, "API_TOKEN", wire.SecretUseFill, "Example.com", time.Second) }() // the deny's error: the events below check it
	answerUse(t, d, openSecretUse(t, d), secretUseDeny)
	if denied := secretEvents(d, "secret.denied"); len(denied) != 1 || denied[0].Details["place"] != "example.com" || denied[0].Details["use"] != "fill" {
		t.Fatalf("%+v", denied)
	}

	// The audit: the changes and the deny at once, the reads in one batch, the MCP server's
	// three as one with a count.
	d.flushSecretOps()
	var ops []wire.SecretOperation
	waitFor(t, "the changes, the deny and the reads' batch", func() bool {
		ops = told()
		return len(ops) >= 8
	})
	if len(ops) != 8 {
		t.Fatalf("%d operations told, not 8: %+v", len(ops), ops)
	}
	checkMCPReadsBatched(t, ops, a.ID)

	// The last operation of each, kept on disk.
	if op, ok := d.secretLastOp("DOCS_KEY"); !ok || op.What != wire.SecretOperationWhatRead || *op.Use != wire.SecretOperationUseEnv || *op.Place != "docs" {
		t.Fatalf("%+v", op)
	}
	if err := d.removeSessionSecret(a.ID, "SESSION_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.secretLastOp("SESSION_KEY"); ok {
		t.Fatal("a removed secret kept its last operation")
	}
	raw, err := os.ReadFile(filepath.Join(d.Store.Loc.Root, "secret-ops.json"))
	if err != nil || !strings.Contains(string(raw), "DOCS_KEY") || strings.Contains(string(raw), "SESSION_KEY") {
		t.Fatal(string(raw), err)
	}

	// Never a value, never its hint.
	checkNoSecretHints(t, d, told(), raw, values)
}

// The reads' batch goes to the audit on its timer, with nothing else to send it.
func TestTheReadsBatchGoesOnItsTimer(t *testing.T) {
	setFor(t, &secretOpsBatch, 10*time.Millisecond)
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	told := toldSecretOps(d)
	d.secretRead("", "API_TOKEN", wire.SecretOperationUseCommand, terminalPlace)
	waitFor(t, "the read told", func() bool { return len(told()) == 1 })
	if op := told()[0]; op.Name != "API_TOKEN" || op.What != wire.SecretOperationWhatRead || op.Count != nil {
		t.Fatalf("%+v", op)
	}
}

// checkSecretChangesRecorded checks the secret.changed events of the secrets that
// TestEachUseOfASecretIsRecorded saves: in order, the last one the session's.
func checkSecretChangesRecorded(t *testing.T, d *Daemon, agent wire.UUID) {
	t.Helper()
	changed := secretEvents(d, "secret.changed")
	changes := make([]string, 0, len(changed))
	for i := range changed {
		e := &changed[i]
		changes = append(changes, e.Details["name"]+" "+e.Details["change"])
	}
	if strings.Join(changes, ", ") != "API_TOKEN added, DOCS_KEY added, DOCS_KEY replaced, SESSION_KEY added" ||
		changed[3].Details["agent"] != string(agent) || changed[3].Details["machine"] == "" {
		t.Fatalf("%v %+v", changes, changed)
	}
}

// secretReadsByName is the use, place and agent of the last secret.read event of each secret.
func secretReadsByName(d *Daemon) map[string]string {
	out := map[string]string{}
	list := secretEvents(d, "secret.read")
	for i := range list {
		e := &list[i]
		out[e.Details["name"]] = e.Details["use"] + " " + e.Details["place"] + " " + e.Details["agent"]
	}
	return out
}

// onlySecretProxy is the daemon's secret proxy (the last one, when there are more).
func onlySecretProxy(d *Daemon) *secretProxy {
	var p *secretProxy
	d.secretProxyMu.Lock()
	for _, x := range d.secretProxies {
		p = x
	}
	d.secretProxyMu.Unlock()
	return p
}

// checkMCPReadsBatched checks that ops has the MCP server's reads as one operation with a
// count of 3, for agent.
func checkMCPReadsBatched(t *testing.T, ops []wire.SecretOperation, agent wire.UUID) {
	t.Helper()
	var mcp *wire.SecretOperation
	for i, op := range ops {
		if op.What == wire.SecretOperationWhatRead && op.Use != nil && *op.Use == wire.SecretOperationUseMCP {
			mcp = &ops[i]
		}
	}
	if mcp == nil || mcp.Count == nil || *mcp.Count != 3 || *mcp.Place != "notes" || *mcp.Agent != agent {
		t.Fatalf("%+v", ops)
	}
}

// checkNoSecretHints checks that no value's last four characters are in the events, the
// audit told or the record raw, in any field.
func checkNoSecretHints(t *testing.T, d *Daemon, told []wire.SecretOperation, raw []byte, values []string) {
	t.Helper()
	d.eventMu.Lock()
	events, _ := json.Marshal(d.eventList)
	d.eventMu.Unlock()
	sent, _ := json.Marshal(told)
	if found := secretHintIn(values, map[string][]byte{"the events": events, "the audit": sent, "the record": raw}); found != "" {
		t.Fatal(found)
	}
}

// secretHintIn says which of blobs holds the hint (the last four characters) of one of
// values, or "" when none does. A hint made only of rand.Text's base32 (A–Z, 2–7) is
// refused: a random operation id holds one by chance, about 1 run in 2,000 (#7440).
func secretHintIn(values []string, blobs map[string][]byte) string {
	for _, v := range values {
		hint := v[len(v)-4:]
		if strings.Trim(hint, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == "" {
			return "the hint " + hint + " is all base32: a random id can hold it"
		}
		for what, b := range blobs {
			if strings.Contains(string(b), hint) {
				return what + " have " + hint
			}
		}
	}
	return ""
}

// The hint check finds a hint in any field, and refuses a hint that a random id can hold.
func TestSecretHintIn(t *testing.T) {
	t.Parallel()

	id := rand.Text()
	place := "docs-RB0T"
	op, _ := json.Marshal(wire.SecretOperation{ID: &id, Name: "DOCS_KEY", Place: &place})
	if got := secretHintIn([]string{"session-4156-RB0T"}, map[string][]byte{"the audit": op}); got != "the audit have RB0T" {
		t.Fatal(got)
	}
	// #7440: an id from rand.Text that holds the old hint RB5T.
	id = "ABCDEFGHIJKLMNOPQRB5TUVWXY"
	op, _ = json.Marshal(wire.SecretOperation{ID: &id, Name: "DOCS_KEY"})
	if got := secretHintIn([]string{"session-4156-RB5T"}, map[string][]byte{"the audit": op}); !strings.Contains(got, "all base32") {
		t.Fatal(got)
	}
}

// set_ci_secret's read names the repo it went to.
func TestACISecretsReadIsRecorded(t *testing.T) {
	t.Parallel()

	d, _, _, _ := forgeDaemon(t)
	a := seeded(t, d, gitFolder(t, "git@github.com:alexec/newapp.git"), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	if err := d.saveSecret("SENTRY_TOKEN", "sntrys_4156-not-real", false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.setCISecret(a.ID, ciArgs("name", "SENTRY_AUTH_TOKEN", "secret", "SENTRY_TOKEN")); err != nil {
		t.Fatal(err)
	}
	read := secretEvents(d, "secret.read")
	if len(read) != 1 || read[0].Details["name"] != "SENTRY_TOKEN" || read[0].Details["use"] != "ci" || read[0].Details["place"] != "alexec/newapp" {
		t.Fatalf("%+v", read)
	}
}

// A sync of the person's secrets says what it added, replaced and removed here.
func TestUserSecretChanges(t *testing.T) {
	t.Parallel()

	before := userSettingsSyncState{Secrets: []string{"A", "B", "C"}, Versions: map[string]int64{"A": 1, "B": 2, "C": 1}}
	after := userSettingsSyncState{Secrets: []string{"A", "B", "D"}, Versions: map[string]int64{"A": 1, "B": 3, "D": 1}}
	changes := userSecretChanges(&before, &after)
	got := make([]string, 0, len(changes))
	for _, c := range changes {
		got = append(got, c.name+" "+string(c.what))
	}
	if strings.Join(got, ", ") != "B replaced, D added, C removed" {
		t.Fatal(got)
	}
}

// #9290: a read by a session whose folder is in a project adds the project to the secret's
// list, once each and the first first; a session in no project adds none. The list is on the
// machine's own secret's row and goes with the secret when it is removed. The file holds only
// names and project ids.
func TestSecretSaysWhichProjectsUsedIt(t *testing.T) {
	setFor(t, &secretOpsBatch, time.Hour)
	home := t.TempDir()
	personalHomeFor(t, home)
	must(t, os.MkdirAll(filepath.Join(home, ".agents"), 0o700))
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	value := "projects-9290-QX8Z"
	if err := d.saveSecret("API_TOKEN", value, false); err != nil {
		t.Fatal(err)
	}
	shop, ops := wire.NewProjectID(), wire.NewProjectID()
	in := func(project string) wire.UUID {
		dir := t.TempDir()
		if project != "" {
			must(t, setFolderConfig(dir, "project", project))
		}
		return seeded(t, d, dir, nil).ID
	}
	a, b, c, none := in(shop), in(ops), in(shop), in("")
	for _, agent := range []wire.UUID{a, b, c, none, a} {
		d.secretRead(agent, "API_TOKEN", wire.SecretOperationUseFill, "example.com")
	}
	if got := d.secretUsedIn("API_TOKEN"); !slices.Equal(got, []string{shop, ops}) {
		t.Fatalf("used in %v, want [%s %s]", got, shop, ops)
	}
	list, err := d.localSecretList()
	must(t, err)
	if len(list.Secrets) != 1 || !slices.Equal(list.Secrets[0].UsedIn, []string{shop, ops}) {
		t.Fatalf("%+v", list.Secrets)
	}
	raw, err := os.ReadFile(d.secretProjectsPath())
	must(t, err)
	if strings.Contains(string(raw), value) || strings.Contains(string(raw), string(a)) {
		t.Fatalf("the file holds a value or a session: %s", raw)
	}
	d.secretChanged("", "API_TOKEN", wire.SecretOperationWhatRemoved, false)
	if got := d.secretUsedIn("API_TOKEN"); got != nil {
		t.Fatalf("a removed secret's list stays: %v", got)
	}
}

// #9495: a secret that secret-ops.json drops as one of its oldest keeps its "Used in" list
// while this machine holds it; a list of a secret it does not hold goes at the next save.
func TestSecretKeepsItsProjectsWhenItsLastOpGoes(t *testing.T) {
	setFor(t, &secretOpsBatch, time.Hour)
	home := t.TempDir()
	personalHomeFor(t, home)
	must(t, os.MkdirAll(filepath.Join(home, ".agents"), 0o700))
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	must(t, d.saveSecret("OLD_TOKEN", "projects-9495-A1", false))
	must(t, d.saveSecret("NEW_TOKEN", "projects-9495-B2", false))
	shop, ops := wire.NewProjectID(), wire.NewProjectID()
	in := func(project string) wire.UUID {
		dir := t.TempDir()
		must(t, setFolderConfig(dir, "project", project))
		return seeded(t, d, dir, nil).ID
	}
	d.secretRead(in(shop), "OLD_TOKEN", wire.SecretOperationUseFill, "example.com")
	// What trimOldest does to the oldest past secretOpsMost; and a list of a name not held.
	d.secretOps.mu.Lock()
	delete(d.secretOpsLocked(), "OLD_TOKEN")
	d.secretProjectsLocked()["GONE_TOKEN"] = []string{shop}
	d.secretOps.mu.Unlock()
	d.secretRead(in(ops), "NEW_TOKEN", wire.SecretOperationUseFill, "example.com")
	if got := d.secretUsedIn("OLD_TOKEN"); !slices.Equal(got, []string{shop}) {
		t.Fatalf("OLD_TOKEN used in %v, want [%s]", got, shop)
	}
	if got := d.secretUsedIn("NEW_TOKEN"); !slices.Equal(got, []string{ops}) {
		t.Fatalf("NEW_TOKEN used in %v, want [%s]", got, ops)
	}
	if got := d.secretUsedIn("GONE_TOKEN"); got != nil {
		t.Fatalf("a secret not held keeps its list: %v", got)
	}
	raw, err := os.ReadFile(d.secretProjectsPath())
	must(t, err)
	if !strings.Contains(string(raw), "OLD_TOKEN") || strings.Contains(string(raw), "GONE_TOKEN") {
		t.Fatalf("file: %s", raw)
	}
}
