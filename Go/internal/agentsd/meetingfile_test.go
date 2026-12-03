package agentsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMeetingFileSlug(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"Planning":                  "planning",
		"meeting-2026-12-01-1":      "meeting-2026-12-01-1",
		"  Q4 / Roadmap: review!  ": "q4-roadmap-review",
		"../../etc/passwd":          "etc-passwd",
		"Café ☕":                    "caf",
		"☕":                         "meeting",
		strings.Repeat("ab ", 100):  strings.TrimSuffix(strings.Repeat("ab-", 27), "-"),
	} {
		if got := meetingFileSlugOf(title); got != want {
			t.Errorf("meetingFileSlugOf(%q) = %q, want %q", title, got, want)
		}
	}
}

// #8016: each meeting keeps one Markdown file in its folder's docs/meetings, with its notes
// and each issue once. A repeated title, or a person's own file, gets the next free name, and
// the notes and the issues stay in the file when they change at different times. A write that
// fails is kept on the meeting.
func TestMeetingFileKeepsNotesAndIssues(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	c.call(t, 1, "preferences/set", map[string]any{meetingFlag: true})
	startIn := func(id int, folder, title string) wire.Meeting {
		var started wire.MeetingStarted
		mustUnmarshal(t, c.call(t, id, "meetings/start", map[string]any{"folder": "file://" + folder, "title": title,
			"sources": []string{"mic"}, "runtimeID": "claude"}), &started)
		return started.Meeting
	}
	setNotes := func(id int, m wire.Meeting, markdown string, base int64) {
		c.call(t, id, "meetings/setNotes", map[string]any{"meetingID": m.ID, "markdown": markdown, "baseRevision": base})
	}
	read := func(m wire.Meeting) wire.Meeting {
		got, err := d.meetings().Meeting(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	text := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// A person's own file has the first name: the meeting takes the next.
	if err := os.MkdirAll(filepath.Join(folder, "docs", "meetings"), 0o750); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(folder, "docs", "meetings", "planning.md")
	if err := os.WriteFile(own, []byte("# Mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := startIn(2, folder, "Planning")
	if read(first).NotesFile != nil {
		t.Error("a meeting with no notes and no issues has a file")
	}
	setNotes(3, first, "- Ship the scratch build.", 0)
	if got := deref(read(first).NotesFile); got != "docs/meetings/planning-2.md" {
		t.Fatalf("first file = %q", got)
	}
	if b, _ := os.ReadFile(own); string(b) != "# Mine\n" {
		t.Errorf("the person's own file changed: %q", b)
	}

	// The same title again gets a name of its own.
	second := startIn(4, folder, "Planning")
	setNotes(5, second, "- Second meeting.", 0)
	if got := deref(read(second).NotesFile); got != "docs/meetings/planning-3.md" {
		t.Fatalf("second file = %q", got)
	}

	// An issue added later keeps the notes; two items of one issue list it once.
	if _, err := d.meetings().Append(first.ID, []wire.MeetingSegment{{Seq: 1, Source: "mic", AudioEnd: 1,
		Text: "Ship the scratch build today.", SpeakerSettled: true}}, nowFunc()); err != nil {
		t.Fatal(err)
	}
	issue := &wire.MeetingActionItemIssue{Forge: "github", Repo: "example/meeting", Number: 7, URL: "https://github.com/example/meeting/issues/7"}
	for _, summary := range []string{"Ship the scratch build", "Ship it today"} {
		item := wire.MeetingActionItem{ID: store.NewUUID(), Text: summary, Quote: "ship the scratch build",
			SegmentSeqs: []int64{1}, State: wire.MeetingActionItemStateFiled, Issue: issue}
		kept, err := d.meetings().SetActionItem(first.ID, item, nil, wire.MeetingAuthorAgent, nowFunc())
		if err != nil {
			t.Fatal(err)
		}
		d.sayMeeting(first.ID, nil, []wire.MeetingActionItem{kept})
	}
	got := text("docs/meetings/planning-2.md")
	if !strings.HasPrefix(got, meetingFileMarker(first.ID)) || !strings.Contains(got, "# Planning") ||
		!strings.Contains(got, "- Ship the scratch build.") ||
		strings.Count(got, "[example/meeting#7](https://github.com/example/meeting/issues/7)") != 1 {
		t.Errorf("first file:\n%s", got)
	}

	// New notes keep the issue.
	setNotes(6, first, "- Ship the scratch build on Friday.", 1)
	got = text("docs/meetings/planning-2.md")
	if !strings.Contains(got, "on Friday") || !strings.Contains(got, "example/meeting#7") {
		t.Errorf("first file after new notes:\n%s", got)
	}
	if strings.Contains(text("docs/meetings/planning-3.md"), "example/meeting#7") {
		t.Error("the second meeting's file has the first's issue")
	}

	// A failed write is kept on the meeting, and a write that works clears it.
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "docs"), []byte("a file, not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	third := startIn(7, broken, "Retro")
	setNotes(8, third, "- Notes.", 0)
	if m := read(third); m.NotesFile != nil || deref(m.NotesFileError) != "Could not save the notes in docs/meetings/retro.md: not a directory." {
		t.Fatalf("failed write: file %q, error %q", deref(m.NotesFile), deref(m.NotesFileError))
	}
	if err := os.Remove(filepath.Join(broken, "docs")); err != nil {
		t.Fatal(err)
	}
	setNotes(9, third, "- More notes.", 1)
	if m := read(third); deref(m.NotesFile) != "docs/meetings/retro.md" || m.NotesFileError != nil {
		t.Fatalf("after the fix: file %q, error %q", deref(m.NotesFile), deref(m.NotesFileError))
	}
}
