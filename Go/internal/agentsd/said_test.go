package agentsd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The session search over what was said (#1585): agents/said finds the session and its line,
// a reply's chunks are one message, said.json is brought up to date from where it stopped and
// kept within saidBytes, and agents/list's query keeps the sessions that match.
func TestSaidSearch(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	title := "Parser work"
	first := seeded(t, d, dir, func(a *wire.Agent) { a.Title = &title }).ID
	other := seeded(t, d, dir, nil).ID
	say := func(id wire.UUID, kind wire.TranscriptEntryKind) {
		must(t, errOnly(d.Store.Append(id, wire.TranscriptEntry{ID: store.NewUUID(), At: now(), Kind: kind})))
	}
	reply := func(text string) wire.TranscriptEntryKind {
		m := "m1"
		return wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: &m, Text: text}}
	}
	say(first, wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "Make the build faster"}})
	say(first, reply("I moved the cache.\nThe bui"))
	say(first, reply("ld is warm now."))
	say(other, wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "Write the docs"}})

	search := func(n int, text string) wire.SaidSearchResult {
		var r wire.SaidSearchResult
		mustUnmarshal(t, c.call(t, n, "agents/said", map[string]any{"text": text}), &r)
		return r
	}
	got := search(1, "build is WARM")
	if len(got.Matches) != 1 || got.Matches[0].AgentID != first || got.Matches[0].Line != "The build is warm now." {
		t.Fatalf("%+v", got)
	}
	// Up to date from where it stopped: a new message is found, the old ones kept.
	say(other, reply("The docs build too."))
	if got := search(2, "build"); len(got.Matches) != 2 {
		t.Fatalf("both said build: %+v", got)
	}
	b, _ := os.ReadFile(saidFile(d.Store.Loc, first))
	if !strings.Contains(string(b), "Make the build faster") {
		t.Fatalf("said.json %s", b)
	}
	// agents/list's query keeps a session for its title or for what it said.
	var listed []wire.Agent
	mustUnmarshal(t, c.call(t, 3, "agents/list", map[string]any{"includeArchived": true, "query": "docs"}), &listed)
	if len(listed) != 1 || listed[0].ID != other {
		t.Fatalf("listed %+v", listed)
	}
	mustUnmarshal(t, c.call(t, 4, "agents/list", map[string]any{"includeArchived": true, "query": "parser"}), &listed)
	if len(listed) != 1 || listed[0].ID != first {
		t.Fatalf("by title %+v", listed)
	}
}

func TestBoundSaid(t *testing.T) {
	t.Parallel()

	big := strings.Repeat("x", saidBytes/2+1)
	kept := boundSaid([]string{"old", big, big})
	if len(kept) != 1 || kept[0] != big {
		t.Fatalf("kept %d", len(kept))
	}
}

// P20261019-1: a search does not push an open chat's line index out of the store's cache, as it
// did when said() asked LineEnds for every session it read (the cache keeps 32): the chat's
// next page would scan its transcript from byte 0 again. The chat's transcript is rewritten in
// place at the same size with one line fewer, so a cached index still counts the old lines and
// a fresh scan does not.
func TestSaidSearchKeepsTheOpenChatsLineIndex(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	user := func(text string) wire.TranscriptEntry {
		return wire.TranscriptEntry{ID: store.NewUUID(), At: now(), Kind: wire.TranscriptEntryKind{
			UserMessage: &wire.TranscriptEntryKindUserMessage{Value: text}}}
	}
	for range 40 {
		id := seeded(t, d, dir, nil).ID
		must(t, errOnly(d.Store.Append(id, user("Make the build faster"))))
	}
	open := seeded(t, d, dir, nil).ID
	must(t, errOnly(d.Store.Append(open, user("Write the docs"))))
	must(t, errOnly(d.Store.Append(open, user("And the tests"))))
	ends, err := d.Store.LineEnds(open)
	if err != nil || ends.Total() != 2 {
		t.Fatalf("ends %v %v", ends, err)
	}
	path := d.Store.Loc.Transcript(string(open))
	b, _ := os.ReadFile(path)
	b[bytes.IndexByte(b, '\n')] = ' '
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	var said wire.SaidSearchResult
	mustUnmarshal(t, c.call(t, 1, "agents/said", map[string]any{"text": "build"}), &said)
	var listed []wire.Agent
	mustUnmarshal(t, c.call(t, 2, "agents/list", map[string]any{"includeArchived": true, "query": "build"}), &listed)
	if len(said.Matches) != 40 || len(listed) != 40 {
		t.Fatalf("%d said, %d listed", len(said.Matches), len(listed))
	}
	if ends, _ := d.Store.LineEnds(open); ends.Total() != 2 {
		t.Fatalf("the search pushed the open chat's line index out: %d lines on a fresh scan", ends.Total())
	}
}

// A project's search reads the project's sessions (#9212): with `project`, agents/said and
// agents/list{query} find a session older than the machine's newest saidSessions, which
// another project's newer sessions would push out of a search of the whole machine.
func TestSaidSearchReadsTheAskedProject(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	one, other := wire.NewProjectID(), wire.NewProjectID()
	dirOne, dirOther := t.TempDir(), t.TempDir()
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(dirOne), "project": one})
	c.call(t, 2, "folders/add", map[string]any{"folder": store.FolderURL(dirOther), "project": other})
	say := func(id wire.UUID, text string) {
		must(t, errOnly(d.Store.Append(id, wire.TranscriptEntry{ID: store.NewUUID(), At: now(),
			Kind: wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: text}}})))
	}
	old := seeded(t, d, dirOne, func(a *wire.Agent) { a.LastActivityAt = now() - 3600 }).ID
	say(old, "Look at zebra3 again")
	for range saidSessions {
		say(seeded(t, d, dirOther, nil).ID, "Nothing here")
	}

	var said wire.SaidSearchResult
	mustUnmarshal(t, c.call(t, 3, "agents/said", map[string]any{"text": "zebra3"}), &said)
	if len(said.Matches) != 0 {
		t.Fatalf("the machine's newest %d hold no zebra3: %+v", saidSessions, said)
	}
	mustUnmarshal(t, c.call(t, 4, "agents/said", wire.SaidSearchRequest{Text: "zebra3", Project: &one}), &said)
	if len(said.Matches) != 1 || said.Matches[0].AgentID != old {
		t.Fatalf("the project's search: %+v", said)
	}
	mustUnmarshal(t, c.call(t, 5, "agents/said", wire.SaidSearchRequest{Text: "nothing here", Project: &one}), &said)
	if len(said.Matches) != 0 {
		t.Fatalf("another project's sessions: %+v", said)
	}
	query := "zebra3"
	var listed []wire.Agent
	mustUnmarshal(t, c.call(t, 6, "agents/list", wire.ListRequest{IncludeArchived: true, Lean: true, Query: &query, Project: &one}), &listed)
	if len(listed) != 1 || listed[0].ID != old {
		t.Fatalf("agents/list for the project: %+v", listed)
	}
}
