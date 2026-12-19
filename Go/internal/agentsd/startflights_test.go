package agentsd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func startArgs(t *testing.T, args map[string]any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func errText(err error) string {
	_, msg := errMessage(err)
	return msg
}

func sessionsStartedBy(d *Daemon, lead wire.UUID) []wire.Agent {
	var mine []wire.Agent
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: a test
		if a.StartedByAgent != nil && *a.StartedByAgent == lead {
			mine = append(mine, a)
		}
	}
	return mine
}

// #9763: a start that outlasts the caller's wait says so, is listed, and the same call
// gives back the one session.
func TestASlowStartIsListedAndTheSameCallGivesItBack(t *testing.T) {
	flaky.UnderLoad(t, "#9908")
	fakeRuntimes(t)
	fakeCapacity(t)
	was := startHoldLimit
	startHoldLimit = 50 * time.Millisecond
	defer func() { startHoldLimit = was }()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	lead := seeded(t, d, dir, nil)
	release := make(chan struct{})
	d.starts.slow = func() { <-release }
	args := startArgs(t, map[string]any{"prompt": "Fix it", "labels": []string{"b", "a"}})

	text, err := d.startSession(lead.ID, args)
	if err != nil || !strings.HasPrefix(text, "The session is still starting, and has no id yet. Do not start another") {
		t.Fatal(text, err)
	}
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	line := "- “Fix it” — starting, with no id yet. Labels: b, a."
	for i, listArgs := range []map[string]any{{}, {"started_by": "me"}} {
		if text, _ := m.tool(2+i, "list_sessions", listArgs); !strings.Contains(text, line) {
			t.Fatal(text)
		}
	}
	// The same call, with the labels in another order, is the same start.
	again := startArgs(t, map[string]any{"prompt": " Fix it ", "labels": []string{"a", "b"}})
	if text, err := d.startSession(lead.ID, again); err != nil || !strings.HasPrefix(text, "The session is still starting") {
		t.Fatal(text, err)
	}
	close(release)
	text, err = d.startSession(lead.ID, again)
	if err != nil || !strings.HasPrefix(text, "This is the session that the same start_session call started before, not a new one. Started “Fix it” (id ") {
		t.Fatal(text, err)
	}
	mine := sessionsStartedBy(d, lead.ID)
	if len(mine) != 1 || !strings.Contains(text, string(mine[0].ID)) {
		t.Fatalf("%d sessions, %s", len(mine), text)
	}
	if text, _ := m.tool(9, "list_sessions", map[string]any{}); strings.Contains(text, "Still starting") {
		t.Fatal(text)
	}
	// Another prompt is another session.
	if text, err := d.startSession(lead.ID, startArgs(t, map[string]any{"prompt": "Fix more"})); err != nil || !strings.HasPrefix(text, "Started “Fix more”") {
		t.Fatal(text, err)
	}
	// Once the session has stopped, the same call starts a new one.
	waitFor(t, "the first at rest", func() bool { return d.Store.Agent(mine[0].ID).State == wire.AgentStateFinished })
	stopped := *d.Store.Agent(mine[0].ID)
	stopped.State = wire.AgentStateStopped
	if err := d.Store.Save(stopped); err != nil {
		t.Fatal(err)
	}
	if text, err := d.startSession(lead.ID, again); err != nil || !strings.HasPrefix(text, "Started “Fix it” (id ") {
		t.Fatal(text, err)
	}
}

// A start that fails is forgotten: the same call tries again.
func TestAFailedStartIsTriedAgain(t *testing.T) {
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	lead := seeded(t, d, folder(t, c, 1), nil)
	args := startArgs(t, map[string]any{"prompt": "x", "runtime": "nope"})
	for range 2 {
		if _, err := d.startSession(lead.ID, args); err == nil || !strings.HasPrefix(errText(err), `Nothing was started: there is no runtime called "nope"`) {
			t.Fatal(err)
		}
	}
	d.starts.mu.Lock()
	defer d.starts.mu.Unlock()
	if len(d.starts.byKey) != 0 {
		t.Fatalf("%d starts kept", len(d.starts.byKey))
	}
}

// #9763: a worktree that a session, or a start still going, uses is refused, by its name
// or its branch. The starter's own worktree and a stopped session's are not.
func TestAStartRefusesAWorktreeInUse(t *testing.T) {
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	lead := seeded(t, d, dir, nil)
	branch, title := "agents/fix-1", "Lane"
	lane := seeded(t, d, dir, func(a *wire.Agent) {
		a.Title, a.State = &title, wire.AgentStateRunning
		a.Worktree = &wire.AgentWorktree{Name: "fix-1", Branch: &branch, Folder: store.FolderURL(dir), Root: store.FolderURL(dir + "/.agents/worktrees/fix-1")}
	})
	refused := "Nothing was started: “Lane” (id " + string(lane.ID) + ") uses the worktree "
	for _, written := range []string{"fix-1", "agents/fix-1", "origin/agents/fix-1"} {
		_, err := d.startSession(lead.ID, startArgs(t, map[string]any{"prompt": "Fix 1 again", "worktree": written}))
		if err == nil || !strings.HasPrefix(errText(err), refused+written+", and two sessions cannot share one.") {
			t.Fatal(written, err)
		}
	}
	// The lane's own helper may share its worktree, and so may a start after the lane stopped:
	// both go on to the worktree itself, which this folder (no git repository) does not have.
	notGit := "Nothing was started: this folder is not a git repository, so it has no worktrees"
	if _, err := d.startSession(lane.ID, startArgs(t, map[string]any{"prompt": "Help", "worktree": "fix-1"})); err == nil || errText(err) != notGit {
		t.Fatal(err)
	}
	lane.State = wire.AgentStateStopped
	if err := d.Store.Save(lane); err != nil {
		t.Fatal(err)
	}
	if _, err := d.startSession(lead.ID, startArgs(t, map[string]any{"prompt": "Fix 1 again", "worktree": "fix-1"})); err == nil || errText(err) != notGit {
		t.Fatal(err)
	}
	// A start still going holds its worktree too; "new" is never held.
	release := make(chan struct{})
	d.starts.slow = func() { <-release }
	was := startHoldLimit
	startHoldLimit = 50 * time.Millisecond
	defer func() { startHoldLimit = was }()
	if text, err := d.startSession(lead.ID, startArgs(t, map[string]any{"prompt": "Fix 2", "worktree": "fix-2"})); err != nil || !strings.HasPrefix(text, "The session is still starting") {
		t.Fatal(text, err)
	}
	_, err := d.startSession(lead.ID, startArgs(t, map[string]any{"prompt": "Fix 2, second lane", "worktree": "agents/fix-2"}))
	if err == nil || !strings.HasPrefix(errText(err), "Nothing was started: a start that is still going (“Fix 2”) uses the worktree agents/fix-2") {
		t.Fatal(err)
	}
	close(release)
}
