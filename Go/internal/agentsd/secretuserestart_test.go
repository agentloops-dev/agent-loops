package agentsd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/skillcatalog"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10673: a request for an Ask before use secret's use (fill_secret, browser_passkey) that
// waits while the daemon restarts is there after it, with its id and its card, and the
// person's answer to it after the restart lets the agent's next call through. The record
// holds the request, never the value.
func TestAPendingSecretUseOutlivesARestart(t *testing.T) {
	_, left := formHolds(t)
	fakeBrowser(t)
	page := &fillPage{}
	setFor(t, &openBrowserSession, func(context.Context, browserStart) (browserSession, error) { return page, nil })
	home := t.TempDir()
	personalHomeFor(t, home)
	must(t, os.MkdirAll(filepath.Dir(skillcatalog.SecretsPath(home)), 0o700))
	root := t.TempDir()

	d, _ := start(t, root)
	if err := d.saveSecret("GITLAB_PASSWORD", filledValue, true); err != nil {
		t.Fatal(err)
	}
	agent := seeded(t, d, t.TempDir(), nil).ID
	m := appClient(t, d, agent)
	m.post("initialize", map[string]any{}, 1)
	left()
	got := replyOf(t, fillAsync(m, 2))
	r := openSecretUse(t, d)
	if got.IsError || !strings.Contains(replyText(got), string(r.ID)) || page.value != "" {
		t.Fatalf("%+v %q", got, page.value)
	}
	d.Shutdown()

	b, err := os.ReadFile(filepath.Join(root, "requests", string(r.ID)+".json"))
	if err != nil {
		t.Fatalf("the request is not on disk: %v", err)
	}
	if strings.Contains(string(b), filledValue) {
		t.Fatal("the request's record holds the secret's value")
	}

	d2, c2 := start(t, root)
	t.Cleanup(d2.Shutdown)
	d2.PickUpAfterRestart()
	after := d2.request(r.ID)
	if after == nil || after.State != wire.RequestStateOpen || after.Detail.SecretUse == nil ||
		after.Detail.SecretUse.Name != "GITLAB_PASSWORD" || after.Detail.SecretUse.Place != "shop.example.com" {
		t.Fatalf("after the restart: %+v", after)
	}
	// Its card: a need on attention/pending, which both clients draw.
	var pending wire.AttentionPending
	if err := json.Unmarshal(c2.call(t, 2, "attention/pending", nil), &pending); err != nil {
		t.Fatal(err)
	}
	cards := 0
	for i := range pending.Needs {
		if n := &pending.Needs[i]; n.ID.Request != nil && *n.ID.Request == r.ID && n.Kind == wire.NeedKindRequest {
			cards++
		}
	}
	if cards != 1 {
		t.Fatalf("%d cards for the request after the restart: %+v", cards, pending.Needs)
	}

	// Asked again after the restart: the same request, not a second one.
	if words, err := d2.askSecretUse(agent, "GITLAB_PASSWORD", wire.SecretUseFill, "shop.example.com", 0); err != nil || !strings.Contains(words, string(r.ID)) {
		t.Fatalf("a new request after the restart: %q %v", words, err)
	}
	// Allowed once, and the daemon restarts again before the agent calls: the use is still
	// allowed after it, once (#10673's lost answers).
	answerUse(t, d2, *after, secretUseOnce)
	if done := d2.request(r.ID); done == nil || done.State != wire.RequestStateAnswered {
		t.Fatalf("%+v", done)
	}
	d2.Shutdown()
	if b, err := os.ReadFile(filepath.Join(root, secretUseOnceFile)); err != nil || strings.Contains(string(b), filledValue) {
		t.Fatalf("%v %s", err, b)
	}
	d3, _ := start(t, root)
	t.Cleanup(d3.Shutdown)
	if words, err := d3.askSecretUse(agent, "GITLAB_PASSWORD", wire.SecretUseFill, "shop.example.com", 0); err != nil || words != "" {
		t.Fatalf("the use allowed once before the restart: %q %v", words, err)
	}
	if words, _ := d3.askSecretUse(agent, "GITLAB_PASSWORD", wire.SecretUseFill, "shop.example.com", 0); !strings.Contains(words, "wait_for_event") {
		t.Fatalf("once was two uses: %q", words)
	}
	if kept, err := d3.secretUseOnceKept.Read(); err != nil || len(kept) != 0 {
		t.Fatalf("a taken use is kept: %+v %v", kept, err)
	}
}

// An archived session's uses allowed once go from the file, and a restart does not bring
// them back.
func TestAnArchivedSessionsOnceUsesGo(t *testing.T) {
	home := t.TempDir()
	personalHomeFor(t, home)
	must(t, os.MkdirAll(filepath.Dir(skillcatalog.SecretsPath(home)), 0o700))
	root := t.TempDir()
	d, _ := start(t, root)
	if err := d.saveSecret("GITLAB_PASSWORD", filledValue, true); err != nil {
		t.Fatal(err)
	}
	agent := seeded(t, d, t.TempDir(), nil).ID
	if words, err := d.askSecretUse(agent, "GITLAB_PASSWORD", wire.SecretUseFill, "shop.example.com", 0); err != nil || words == "" {
		t.Fatalf("%q %v", words, err)
	}
	answerUse(t, d, openSecretUse(t, d), secretUseOnce)
	d.forgetSessionSecretUses(agent)
	if kept, err := d.secretUseOnceKept.Read(); err != nil || len(kept) != 0 {
		t.Fatalf("kept after the archive: %+v %v", kept, err)
	}
	d.Shutdown()
	d2, _ := start(t, root)
	t.Cleanup(d2.Shutdown)
	if words, _ := d2.askSecretUse(agent, "GITLAB_PASSWORD", wire.SecretUseFill, "shop.example.com", 0); !strings.Contains(words, "wait_for_event") {
		t.Fatalf("allowed after the archive and a restart: %q", words)
	}
}
