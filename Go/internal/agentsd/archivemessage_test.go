package agentsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #9436: the person's words for an archived session unarchive it and start a turn with
// them, once for each send.
func TestAPromptUnarchivesAndStartsAnArchivedSession(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	id := startAgent(t, c, 1, t.TempDir(), "hello")
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	c.call(t, 2, "agents/archive", map[string]any{"agentID": id})
	send := store.NewUUID()
	c.call(t, 3, "agents/prompt", map[string]any{"agentID": id, "text": "one more thing", "from": "person", "sendID": send})
	waitFor(t, "the words in its chat", func() bool {
		u := userMessages(d, id)
		return u[len(u)-1] == "one more thing"
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if a := d.Store.Agent(id); a.ArchivedAt != nil || a.ArchivedReason != nil || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%v %v %v", a.ArchivedAt, a.ArchivedReason, a.QueuedPrompts)
	}
	// The same send again, after another archive: it went already, so nothing changes.
	c.call(t, 4, "agents/archive", map[string]any{"agentID": id})
	c.call(t, 5, "agents/prompt", map[string]any{"agentID": id, "text": "one more thing", "from": "person", "sendID": send})
	if a := d.Store.Agent(id); a.State != wire.AgentStateArchived || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%s %v", a.State, a.QueuedPrompts)
	}
	if u := userMessages(d, id); len(u) != 2 {
		t.Fatal(u)
	}
}

// #9436: words that cannot start the session say why, and leave it archived with nothing
// queued.
func TestAPromptThatCannotResumeLeavesTheSessionArchived(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := filepath.Join(t.TempDir(), "work")
	must(t, os.Mkdir(dir, 0o755)) //nolint:gosec // G301: a test folder
	id := startAgent(t, c, 1, dir, "hello")
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	c.call(t, 2, "agents/archive", map[string]any{"agentID": id})
	must(t, os.RemoveAll(dir))
	e := c.callError(t, 3, "agents/prompt", map[string]any{"agentID": id, "text": "again", "from": "person"})
	if e.Code != wire.FailureFolderGone || !strings.HasSuffix(e.Message, " is not there any more.") {
		t.Fatalf("%+v", e)
	}
	if a := d.Store.Agent(id); a.State != wire.AgentStateArchived || a.ArchivedAt == nil || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%s %v %v", a.State, a.ArchivedAt, a.QueuedPrompts)
	}
}

// #9436: the archive's sweep removed the worktree; the words make it again from its
// branch, as Recreate does, before the turn.
func TestAPromptMakesAnArchivedSessionsWorktreeAgain(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := repo(t)
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(dir)})
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 2, "agents/start", map[string]any{"runtimeID": "claude", "cwd": store.FolderURL(dir),
		"prompt": "Please fix the login bug", "worktree": map[string]any{"new": map[string]any{}}}), &id)
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	root := store.FolderPath(d.Store.Agent(id).Cwd)
	// A commit that is not in main: the sweep keeps the branch.
	if out, err := git(root, "commit", "-q", "--allow-empty", "-m", "work"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	c.call(t, 3, "agents/archive", map[string]any{"agentID": id})
	d.sweeps.Wait()
	if isDir(root) {
		t.Fatal("the archive kept the worktree")
	}
	c.call(t, 4, "agents/prompt", map[string]any{"agentID": id, "text": "one more thing", "from": "person"})
	if !isDir(root) {
		t.Fatal("the worktree was not made again")
	}
	waitFor(t, "the words in its chat", func() bool {
		u := userMessages(d, id)
		return u[len(u)-1] == "one more thing"
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
}

// #9436: message_session unarchives its target and starts it, also one that was stopped
// before its archive; a target that cannot resume stays archived and the sender is told why.
func TestMessageSessionUnarchivesAndStartsItsTarget(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	lost := filepath.Join(dir, "lost")
	archived := func(title string, cwd string) wire.Agent {
		return seeded(t, d, cwd, func(a *wire.Agent) {
			by, at, why := wire.AgentArchivedReasonByAgent, now(), wire.EndedReasonCancelled
			a.Title, a.State, a.ArchivedReason, a.ArchivedAt, a.EndedReason = &title, wire.AgentStateArchived, &by, &at, &why
		})
	}
	lead := seeded(t, d, dir, func(a *wire.Agent) { title := "Lead"; a.Title = &title })
	old := archived("Old", dir)
	gone := archived("Gone", lost)
	// In the lead's folder, in a worktree that is gone and names no branch to make it from.
	d.change(gone.ID, func(a *wire.Agent) {
		a.Worktree = &wire.AgentWorktree{Name: "lost", Root: store.FolderURL(lost), Folder: store.FolderURL(dir)}
	})
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	text, isErr := m.tool(2, "message_session", map[string]any{"to": string(old.ID), "message": "Run the tests too"})
	if isErr || text != "Sent to “Old”, which was archived: it is unarchived and working on it now. A reply, if it sends one, comes to this session as a message."+queuedMessageNote {
		t.Fatal(text)
	}
	waitFor(t, "the message in its chat", func() bool {
		u := userMessages(d, old.ID)
		return len(u) > 0 && u[len(u)-1] == "Run the tests too"
	})
	waitFor(t, "its turn over", func() bool { return d.Store.Agent(old.ID).State == wire.AgentStateFinished })
	if a := d.Store.Agent(old.ID); a.ArchivedAt != nil || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%v %v", a.ArchivedAt, a.QueuedPrompts)
	}
	text, isErr = m.tool(3, "message_session", map[string]any{"to": string(gone.ID), "message": "hi"})
	if !isErr || text != "Nothing was sent: “Gone” is archived and could not be unarchived: "+lost+" is not there any more." {
		t.Fatal(text)
	}
	if a := d.Store.Agent(gone.ID); a.State != wire.AgentStateArchived || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%s %v", a.State, a.QueuedPrompts)
	}
}
