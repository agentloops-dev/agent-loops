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

func TestLegacyMutedSessionSendsNewNotices(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	old, _ := start(t, root)
	a := seeded(t, old, t.TempDir(), nil)
	old.recordEntry(a.ID, store.NewUUID(), &wire.TranscriptEntryKind{
		Notified: &wire.TranscriptEntryKindNotified{Value: wire.SentNotice{
			Title: "Old notice", Outcome: wire.NoticeOutcomeMuted,
		}},
	}, nil)
	path := old.Store.Loc.Record(string(a.ID))
	old.Shutdown()

	b, err := os.ReadFile(path)
	must(t, err)
	var record map[string]json.RawMessage
	must(t, json.Unmarshal(b, &record))
	record["isMuted"] = json.RawMessage("true")
	must(t, os.WriteFile(path, mustJSON(record), 0o600))

	d, _ := start(t, root)
	defer d.Shutdown()
	entries, _, _ := d.Store.Transcript(a.ID, 0)
	if len(entries) != 1 || entries[0].Kind.Notified == nil || entries[0].Kind.Notified.Value.Outcome != wire.NoticeOutcomeMuted {
		t.Fatalf("old notice history: %+v", entries)
	}
	for _, n := range d.attentionPending().Needs {
		if n.Kind == wire.NeedKindNotice {
			t.Fatalf("an old notice was posted: %+v", n)
		}
	}
	assertNewNoticeOffered(t, d, a.ID, "New session notice")
}

func TestLegacyMutedWorkflowRunSendsNewNotices(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	must(t, os.MkdirAll(workflowsFolder(dir), 0o750))
	path := filepath.Join(workflowsFolder(dir), "nightly.md")
	must(t, os.WriteFile(path, []byte("---\nname: Nightly\nmuted: true\n---\nGo.\n"), 0o600))
	approveAll(t, c, url)

	var summary wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 2, "workflows/run", map[string]any{"folder": url, "workflowID": "nightly"}), &summary)
	if summary.LastOutcome == nil || summary.LastOutcome.Ran == nil {
		t.Fatalf("workflow did not run: %+v", summary)
	}
	assertNewNoticeOffered(t, d, summary.LastOutcome.Ran.AgentID, "New workflow notice")
}

func assertNewNoticeOffered(t *testing.T, d *Daemon, id wire.UUID, title string) {
	t.Helper()
	control := &toldControl{}
	d.SetControl(control.tell)
	reply, err := d.notify(id, map[string]json.RawMessage{"title": mustJSON(title)})
	must(t, err)
	if !strings.HasPrefix(reply, "Sent.") {
		t.Fatal(reply)
	}
	waitFor(t, "new notice offered to the control plane", func() bool {
		return control.find(func(m wire.AttentionNeed) bool {
			return m.Need != nil && m.Need.Kind == wire.NeedKindNotice && m.Need.AgentID != nil &&
				*m.Need.AgentID == id && m.Need.Headline.H3 == title && m.Buzz != nil && *m.Buzz
		}) != nil
	})
}
