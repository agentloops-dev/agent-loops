package agentsd

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #7471: a server's Codex signs in on the server: a card with the URL and the code, answered
// from any client.
func TestAServersCodexSignsInFromACard(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	setFor(t, &codexFinishWait, 200*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	id := startAgent(t, c, 1, t.TempDir(), "")
	// Its first turn ends before the control plane comes: a Claude turn queued with no
	// sign-in would wait and show a Claude card of its own (#7609).
	waitFor(t, "the first turn", func() bool { return len(d.Store.Agent(id).QueuedPrompts) == 0 })
	d.SetJoinedControl()

	d.raiseSignInCard(id, "codex")
	card := theCard(t, d)
	if card.Mode.URL == nil || card.Mode.URL.Value != "https://auth.openai.com/codex/device" ||
		card.Message == nil || !strings.Contains(*card.Message, "ABCD-EFGH1") {
		t.Fatalf("%+v", card)
	}
	// Again while it is open: the same card.
	d.raiseSignInCard(id, "codex") // returns at once: a card is open
	if got := d.pendingElicitations(); len(got) != 1 {
		t.Fatalf("%d cards", len(got))
	}

	answer := wire.RequestsAnswer{ID: card.ID, Answer: wire.RequestAnswer{Form: &wire.RequestFormAnswer{Action: wire.AnswerElicitationRequestActionAccept}}}
	if _, err := d.answerRequest(answer, nil); err == nil || !strings.Contains(err.Error(), "still waiting") {
		t.Fatalf("Done before the code: %v", err)
	}
	if len(d.pendingElicitations()) != 1 {
		t.Fatal("the card went before the sign-in was made")
	}
	must(t, os.WriteFile(filepath.Join(home, "entered"), nil, 0o600))
	var err error
	waitFor(t, "signed in", func() bool {
		_, err = d.answerRequest(answer, nil)
		return err == nil || !strings.Contains(err.Error(), "still waiting")
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.pendingElicitations()) != 0 {
		t.Fatal("the card stayed")
	}
	if !d.ownCodexSignIn() {
		t.Fatal("not signed in")
	}
	env, err := d.withRuntimeOwnEnv(runtimeByID("codex"), t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasVariable(env, "CODEX_HOME") {
		t.Fatalf("Codex has no home: %q", env)
	}
}

func TestDismissingTheCodexCardStopsTheSignIn(t *testing.T) {
	flaky.UnderLoad(t, "#10696")
	fakeRuntimes(t)
	fakeSignInTools(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	id := startAgent(t, c, 1, t.TempDir(), "")
	d.raiseSignInCard(id, "codex")
	card := theCard(t, d)
	answer := wire.RequestsAnswer{ID: card.ID, Answer: wire.RequestAnswer{Form: &wire.RequestFormAnswer{Action: wire.AnswerElicitationRequestActionCancel}}}
	if _, err := d.answerRequest(answer, nil); err != nil {
		t.Fatal(err)
	}
	d.headlessMu.Lock()
	n := len(d.headless)
	d.headlessMu.Unlock()
	if n != 0 || len(d.pendingElicitations()) != 0 {
		t.Fatalf("sign-ins %d, cards %d", n, len(d.pendingElicitations()))
	}
}

func TestAServersGrokSignsInFromACard(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	setFor(t, &codexFinishWait, 200*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	id := startAgent(t, c, 1, t.TempDir(), "")
	// Its first turn ends before the control plane comes: a Claude turn queued with no
	// sign-in would wait and show a Claude card of its own (#7609).
	waitFor(t, "the first turn", func() bool { return len(d.Store.Agent(id).QueuedPrompts) == 0 })
	d.SetJoinedControl()

	d.raiseSignInCard(id, "grok")
	card := theCard(t, d)
	if card.Mode.URL == nil || card.Mode.URL.Value != "https://accounts.x.ai/oauth2/device?user_code=2XA5-5PJM" ||
		card.Message == nil || !strings.Contains(*card.Message, "2XA5-5PJM") || !strings.Contains(*card.Message, "Sign Grok in") {
		t.Fatalf("%+v", card)
	}
	answer := wire.RequestsAnswer{ID: card.ID, Answer: wire.RequestAnswer{Form: &wire.RequestFormAnswer{Action: wire.AnswerElicitationRequestActionAccept}}}
	if _, err := d.answerRequest(answer, nil); err == nil || !strings.Contains(err.Error(), "still waiting") {
		t.Fatalf("Done before the code: %v", err)
	}
	must(t, os.WriteFile(filepath.Join(home, "entered"), nil, 0o600))
	signInFromTheCard(t, d, answer)
	if !grokSessionSignIn() || d.needsSignIn("grok") != nil {
		t.Fatal("not signed in")
	}
}

// cardAgent is a session that ended its turn, for a card to go in its chat. It starts no
// turn: a turn's work (its starting point and its cost, which each run git, #10175) could
// still run at Shutdown on a busy machine, and the expiry tests need none of it.
func cardAgent(t *testing.T, d *Daemon) wire.UUID {
	t.Helper()
	id := store.NewUUID()
	must(t, d.Store.Save(wire.Agent{ID: id, RuntimeID: "claude", Cwd: store.FolderURL(t.TempDir()), State: wire.AgentStateFinished,
		EndedReason: reason(wire.EndedReasonEndTurn), CreatedAt: wire.DateOf(nowFunc()), LastActivityAt: wire.DateOf(nowFunc())}))
	return id
}

func TestExpiredGrokCardIsReplacedWithoutAnotherTurn(t *testing.T) {
	fakeRuntimes(t)
	fakeSignInTools(t)
	setFor(t, &headlessSignInTime, 800*time.Millisecond)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	id := cardAgent(t, d)
	d.raiseSignInCard(id, "grok")
	first := theCard(t, d)

	var replacement wire.ElicitationRequest
	waitFor(t, "a replacement device-code card", func() bool {
		for _, card := range d.pendingElicitations() {
			if card.ID != first.ID {
				replacement = card
				return true
			}
		}
		return false
	})
	if replacement.Mode.URL == nil || replacement.Mode.URL.Value != first.Mode.URL.Value {
		t.Fatalf("replacement card %+v, first card %+v", replacement, first)
	}
}

func TestExpiredCodexCardIsReplacedWithoutAnotherTurn(t *testing.T) {
	fakeRuntimes(t)
	fakeSignInTools(t)
	setFor(t, &headlessSignInTime, 800*time.Millisecond)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	id := cardAgent(t, d)
	d.raiseSignInCard(id, "codex")
	first := theCard(t, d)

	var replacement wire.ElicitationRequest
	waitFor(t, "a replacement device-code card", func() bool {
		for _, card := range d.pendingElicitations() {
			if card.ID != first.ID {
				replacement = card
				return true
			}
		}
		return false
	})
	if replacement.Mode.URL == nil || replacement.Mode.URL.Value != first.Mode.URL.Value {
		t.Fatalf("replacement card %+v, first card %+v", replacement, first)
	}
	for _, card := range d.pendingElicitations() {
		if card.ID == first.ID {
			t.Fatal("expired card stayed open")
		}
	}
}

// theCard waits for the one card the daemon shows.
func theCard(t *testing.T, d *Daemon) wire.ElicitationRequest {
	t.Helper()
	var card wire.ElicitationRequest
	waitFor(t, "shown the card", func() bool {
		got := d.pendingElicitations()
		if len(got) > 0 {
			card = got[0]
		}
		return len(got) > 0
	})
	return card
}

// #7506: a server that still uses the Mac's Claude shows a card with the link and a field for
func assertNoClaudeSignInLeak(t *testing.T, roots []string, signInFile string) {
	t.Helper()
	for _, dir := range roots {
		files, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		must(t, filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || path == signInFile || strings.HasSuffix(path, ".local/bin/claude") {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			if b, err := files.ReadFile(rel); err == nil && (bytes.Contains(b, []byte("sk-ant-oat01-abc_DEF-123")) || bytes.Contains(b, []byte(`"good"`))) {
				t.Errorf("the token or the code is in %s", path)
			}
			return nil
		}))
		if err := files.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
