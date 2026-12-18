package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports ChangesTests: the agent's reported edits beside git's view since it started, and a
// file's whole diff; and ForkTests: a branch of the conversation as an agent of its own.

func TestChangesAreTheReportedAndTheSeen(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := repo(t)
	must(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, errOnly(git(dir, "add", "a.txt")))
	must(t, errOnly(git(dir, "commit", "-q", "-m", "a")))
	head, _ := git(dir, "rev-parse", "HEAD")
	a := seeded(t, d, dir, func(a *wire.Agent) {
		a.StartingPoint = &wire.StartingPoint{Repository: store.FolderURL(dir), Commit: head}
	})
	// The agent reports one edit to a.txt; the file then has one more line it did not report.
	path := filepath.Join(dir, "a.txt")
	old, nw := "two\n", "TWO\n"
	id, done := "call_1", "completed"
	if _, err := d.Store.Append(a.ID, wire.TranscriptEntry{ID: store.NewUUID(), At: now(), Kind: wire.TranscriptEntryKind{ToolCall: &wire.TranscriptEntryKindToolCall{
		Value: wire.ToolCall{ToolCallID: &id, Title: "Edit", Status: &done, Locations: []wire.ToolCallLocation{},
			Content: []wire.ToolCallContent{{Type: "diff", Path: &path, OldText: &old, NewText: &nw}}}}}}); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(path, []byte("one\nTWO\nthree\n"), 0o644))             //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, "new.md"), []byte("# x\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	var list wire.ChangesList
	mustUnmarshal(t, c.call(t, 1, "changes/list", map[string]any{"agentID": a.ID}), &list)
	if !list.ReportsEdits || list.Git.Shared == nil || list.Git.Shared.Since != head || len(list.Files) != 2 {
		t.Fatalf("%+v", list)
	}
	f := list.Files[0]
	if f.Source != wire.ChangeSourceReportedAndSeen || f.State != wire.ChangeStateModified || *f.Added != 2 || *f.Removed != 1 ||
		!f.BeyondReported || f.EditCount != 1 || *f.FirstLine != 2 {
		t.Fatalf("%+v", f)
	}
	n := list.Files[1]
	if n.Source != wire.ChangeSourceSeen || n.State != wire.ChangeStateUntracked || *n.Added != 1 || *n.RelativePath != "new.md" {
		t.Fatalf("%+v", n)
	}
	var detail wire.ChangedFileDetail
	mustUnmarshal(t, c.call(t, 2, "changes/file", map[string]any{"agentID": a.ID, "path": path, "whole": true}), &detail)
	kinds := make([]string, 0, len(detail.Whole))
	for _, l := range detail.Whole {
		kinds = append(kinds, string(l.Kind)+":"+l.Text)
	}
	if len(detail.Edits) != 1 || strings.Join(kinds, " ") != "context:one removed:two added:TWO added:three" {
		t.Fatalf("%v %+v", kinds, detail.Edits)
	}
	if e := c.callError(t, 3, "changes/file", map[string]any{"agentID": a.ID, "path": filepath.Join(dir, "nope")}); e.Code != wire.FailureNotChanged || e.Message != "nope has not changed." {
		t.Fatalf("%+v", e)
	}
}

func TestReplayAccountsForEdits(t *testing.T) {
	t.Parallel()

	o := "b"
	edits := []wire.ReportedEdit{{OldText: &o, NewText: "B"}}
	if !replayAccounts(edits, "abc", "aBc") || replayAccounts(edits, "abc", "aBcd") || !replayAccounts(nil, "x", "x\n") {
		t.Fatal("replay")
	}
	if !replayAccounts([]wire.ReportedEdit{{NewText: "new\n"}}, "", "new") {
		t.Fatal("a new file without its last newline is accounted for")
	}
}

func TestBranchingFromAPrompt(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	session := "fake-session"
	title := "Plan"
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.RuntimeSessionID, a.Title = &session, &title })
	ask := func(text string) wire.UUID {
		id := store.NewUUID()
		must(t, errOnly(d.Store.Append(a.ID, wire.TranscriptEntry{ID: id, At: now(), Kind: wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: text}}})))
		must(t, errOnly(d.Store.Append(a.ID, wire.TranscriptEntry{ID: store.NewUUID(), At: now(), Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{Text: "Done: " + text}}})))
		return id
	}
	ask("Make the cache")
	second := ask("Make it faster")
	ask("Make it smaller")
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/branchFrom", map[string]any{"agentID": a.ID, "entryID": second}), &id)
	b := d.Store.Agent(id)
	if b == nil || b.RuntimeSessionID != nil || b.BranchedFrom == nil || *b.BranchedFrom != a.ID || *b.Title != "Plan (branch)" {
		t.Fatalf("%+v", b)
	}
	entries, _, _ := d.Store.Transcript(id, 0)
	if len(entries) != 3 || entries[0].Kind.UserMessage.Value != "Make the cache" || entries[2].Kind.RuntimeNote.Value != "Branched from Plan before its prompt 2. The files stay as they are now." {
		t.Fatalf("%+v", entries)
	}
	// Its runtime reads the record ahead of the first prompt, and only until it has a conversation.
	p := d.branchPreface(b)
	if p == nil || !strings.Contains(*p, "Done: Make the cache") || strings.Contains(*p, "Make it faster") {
		t.Fatalf("%v", p)
	}
	other := "theirs"
	b.RuntimeSessionID = &other
	if d.branchPreface(b) != nil || d.branchPreface(&a) != nil {
		t.Fatal("a preface for a conversation of its own")
	}
	if e := c.callError(t, 2, "agents/branchFrom", map[string]any{"agentID": a.ID, "entryID": store.NewUUID()}); e.Message != "That prompt is not in this session's record." {
		t.Fatalf("%+v", e)
	}
}

// A branch's record goes to its runtime with its first prompt, and is never kept on the
// queued prompt, which every client is sent on each change (#1851).
func TestABranchsRecordIsNotQueued(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	first, second := store.NewUUID(), store.NewUUID()
	if _, err := d.Store.AppendMany(a.ID, []wire.TranscriptEntry{
		{ID: first, At: now(), Kind: wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "Make the cache"}}},
		{ID: store.NewUUID(), At: now(), Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{Text: "Done: " + strings.Repeat("cache ", 20000)}}},
		{ID: second, At: now(), Kind: wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "Make it faster"}}},
	}); err != nil {
		t.Fatal(err)
	}
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/branchFrom", map[string]any{"agentID": a.ID, "entryID": second}), &id)
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": id, "text": "say your brief", "from": "person"})
	queued, ran := false, false
	c.until(t, "the branch's turn end", func(method string, p json.RawMessage) bool {
		if method != "agent/changed" {
			return false
		}
		var b wire.Agent
		if json.Unmarshal(p, &b) != nil {
			return false // another notification, or not this one yet
		}
		if b.ID != id {
			return false
		}
		for _, q := range b.QueuedPrompts {
			queued = true
			if q.Preface != nil || len(p) > 10_000 {
				t.Fatalf("queued with %d bytes: %v", len(p), q.Preface != nil)
			}
		}
		ran = ran || b.State == wire.AgentStateRunning
		return ran && b.State == wire.AgentStateFinished
	})
	if !queued {
		t.Fatal("never saw the prompt queued")
	}
	said := agentMessages(d, id)
	if !strings.Contains(said, "Before: This conversation goes on from an earlier one") || !strings.Contains(said, "Done: cache cache") {
		t.Fatalf("said %.300q", said)
	}
	// Its next prompt has a conversation of its own to go on, and no record.
	c.call(t, 3, "agents/prompt", map[string]any{"agentID": id, "text": "say your brief again", "from": "person"})
	waitFor(t, "the second answer", func() bool { return strings.Count(agentMessages(d, id), "Before: ") == 2 })
	if said := agentMessages(d, id); strings.Count(said, "goes on from an earlier one") != 1 {
		t.Fatalf("told twice")
	}
}

func TestForkingAConversation(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	session := "fake-session"
	title := "Plan"
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.RuntimeSessionID, a.Title = &session, &title })
	d.record(a.ID, runtimeNote("first"))
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/fork", map[string]any{"agentID": a.ID}), &id)
	b := d.Store.Agent(id)
	if b == nil || *b.RuntimeSessionID != "forked-fake-session" || *b.Title != "Plan (branch)" || b.State != wire.AgentStateFinished {
		t.Fatalf("%+v", b)
	}
	if n := notes(d, id); len(n) != 2 || n[0] != "first" || n[1] != "Branched from Plan." {
		t.Fatalf("%q", n)
	}
	none := seeded(t, d, t.TempDir(), nil)
	if e := c.callError(t, 2, "agents/fork", map[string]any{"agentID": none.ID}); e.Code != wire.FailureSessionGone {
		t.Fatalf("%+v", e)
	}
}

// #6870: a session in a worktree made from a base shows only its branch's own files, not what
// main gained between its starting point and the worktree, nor what a merge of main brought in.
func TestChangesOfAWorktreeLeaveOutWhatMainBrought(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	dir := repo(t)
	commit := func(at, name string) {
		must(t, os.WriteFile(filepath.Join(at, name), []byte(name+"\n"), 0o644)) //nolint:gosec // G306: test file
		must(t, errOnly(git(at, "add", name)))
		must(t, errOnly(git(at, "commit", "-q", "-m", name)))
	}
	commit(dir, "base.txt")
	start0, _ := git(dir, "rev-parse", "HEAD")
	main, _ := git(dir, "rev-parse", "--abbrev-ref", "HEAD")
	commit(dir, "other-pr-1.txt") // another PR lands before the move
	wtRoot := filepath.Join(t.TempDir(), "wt")
	must(t, errOnly(git(dir, "worktree", "add", "-b", "work", wtRoot, "HEAD")))
	branch := "work"
	a := seeded(t, d, wtRoot, func(a *wire.Agent) {
		a.StartingPoint = &wire.StartingPoint{Repository: store.FolderURL(wtRoot), Commit: start0}
		a.Worktree = &wire.AgentWorktree{Name: "wt", Root: store.FolderURL(wtRoot), Branch: &branch, Base: &main, MadeByApp: true}
	})
	names := func() []string {
		ctx, _ := d.gitContext(&a)
		got, err := changedSince(ctx)
		must(t, err)
		out := make([]string, 0, len(got))
		for _, c := range got {
			out = append(out, c.path)
		}
		return out
	}
	if got := names(); len(got) != 0 {
		t.Fatalf("after the move the pane shows %v, want nothing", got)
	}
	commit(wtRoot, "own.txt")
	commit(dir, "other-pr-2.txt") // main moves on, and the lane merges it
	must(t, errOnly(git(wtRoot, "merge", "-q", "--no-edit", main)))
	if got := names(); len(got) != 1 || got[0] != "own.txt" {
		t.Fatalf("after the merge of main the pane shows %v, want [own.txt]", got)
	}
}
