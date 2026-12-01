package agentsd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The host's schedule and a page's one-workflow status read no workflow file and visit no
// session (#7888): the review's folder of 20 rows read 45 files for each of them. The
// schedule is still the one the summaries give.
//
// Not parallel: workflowFileReads counts every daemon's reads in the package, and the
// parallel tests wait until this one ends. The clock's own scan, every 15 seconds, can
// still add to a count, so one try of the five at zero is the proof.
func TestWorkflowStatusAndScheduleReadsDoNotScanTheFiles(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	must(t, os.MkdirAll(workflowsFolder(dir), 0o755)) //nolint:gosec // G301: the mode the workflows folder has
	write := func(id, text string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(workflowsFolder(dir), id+".md"), []byte(text), 0o644)) //nolint:gosec // G306: the mode a workflow file has
	}
	write("nightly", "---\nname: Nightly\non:\n  - schedule:\n      at: \":00\"\n---\nTidy up.\n")
	write("halfhour", "---\nname: Half hour\non:\n  - schedule:\n      at: \":30\"\n---\nLook around.\n")
	write("off", "---\nname: Aardvark off\nenabled: false\non:\n  - schedule:\n      at: \":00\"\n---\nNever.\n")
	for i := range 10 {
		write("plain"+string(rune('a'+i)), "---\nname: Plain\non:\n  - event: agent.ended\n---\nSay so.\n")
	}
	approveAll(t, c, url)
	// Changed since: it waits for approval, so it never fires, though it sorts first.
	write("waits", "---\nname: Aaa waits\non:\n  - schedule:\n      at: \":00\"\n---\nNot yet.\n")
	var all []wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 200, "workflows/list", map[string]any{"folder": url}), &all)
	if len(all) != 14 {
		t.Fatalf("listed %d", len(all))
	}

	// The schedule the summaries give, as nextScheduled worked it out before.
	var want *wire.WorkflowSummary
	for _, s := range d.workflowSummaries("") {
		if s.NextFireAt == nil || s.IsArchived || !s.IsEnabled || s.AwaitingApproval != nil || s.DeniedHere != nil || s.OverLimit != nil {
			continue
		}
		if want == nil || *s.NextFireAt < *want.NextFireAt || *s.NextFireAt == *want.NextFireAt && s.Workflow.Name < want.Workflow.Name {
			want = &s
		}
	}
	got := d.nextScheduled()
	if want == nil || got.At == nil || got.Workflow == nil || *got.At != *want.NextFireAt || *got.Workflow != want.Workflow.Name {
		t.Fatalf("next %+v, want %+v", got, want)
	}

	reads := func(what string, run func()) {
		t.Helper()
		var files, sessions int64
		for range 5 {
			beforeFiles, beforeSessions := workflowFileReads.Load(), d.Store.Visited()
			run()
			files, sessions = workflowFileReads.Load()-beforeFiles, d.Store.Visited()-beforeSessions
			if files == 0 && sessions == 0 {
				return
			}
		}
		t.Fatalf("%s read %d workflow files and visited %d sessions", what, files, sessions)
	}
	reads("the host's schedule", func() { d.nextScheduled() })
	reads("one workflow's status", func() {
		var one []wire.WorkflowSummary
		mustUnmarshal(t, c.call(t, 201, "workflows/list", map[string]any{"folder": url, "workflowID": "nightly"}), &one)
		if len(one) != 1 || one[0].Workflow.WorkflowID != "nightly" || one[0].NextFireAt == nil {
			t.Fatalf("one %+v", one)
		}
	})
	// The whole list still reads every file afresh.
	before := workflowFileReads.Load()
	mustUnmarshal(t, c.call(t, 202, "workflows/list", map[string]any{"folder": url}), &all)
	if n := workflowFileReads.Load() - before; n < 14 {
		t.Fatalf("the list read %d files", n)
	}
	// A workflow the folder does not have is no row.
	var none []wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 203, "workflows/list", map[string]any{"folder": url, "workflowID": "gone"}), &none)
	if len(none) != 0 {
		t.Fatalf("gone %+v", none)
	}
}
