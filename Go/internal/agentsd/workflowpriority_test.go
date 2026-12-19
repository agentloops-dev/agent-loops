package agentsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A workflow's priority: (#8047) is read from its front matter: urgent, high, medium, low or lowest, none for
// no priority, and any other word makes the file unreadable.
func TestAWorkflowReadsItsPriority(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]*wire.SessionPriority{
		"---\npriority: urgent\n---\nGo": new(wire.SessionPriorityUrgent),
		"---\npriority: high\n---\nGo":   new(wire.SessionPriorityHigh),
		"---\npriority: Medium\n---\nGo": new(wire.SessionPriorityMedium),
		"---\npriority: low\n---\nGo":    new(wire.SessionPriorityLow),
		"---\npriority: lowest\n---\nGo": new(wire.SessionPriorityLowest),
		"---\npriority: none\n---\nGo":   nil,
		"---\nname: x\n---\nGo":          nil,
	} {
		w := parseWorkflow(text, "x", "/p")
		if w.Problem != nil || !samePriority(w.Priority, want) || len(w.UnknownFields) != 0 {
			t.Errorf("%q: %+v", text, w)
		}
	}
	w := parseWorkflow("---\npriority: unknown\n---\nGo", "x", "/p")
	if w.Problem == nil || w.Problem.Unreadable == nil || w.Problem.Unreadable.Value != "`priority:` must be urgent, high, medium, low or lowest" {
		t.Fatalf("%+v", w.Problem)
	}
	// A broken file keeps the priority it can still read.
	if w := parseWorkflow("---\npriority: high\nenabled: maybe\n---\nGo", "x", "/p"); w.Problem == nil || !samePriority(w.Priority, new(wire.SessionPriorityHigh)) {
		t.Fatalf("%+v", w)
	}
}

// The settings sheet writes priority:, and none or empty takes it out.
func TestWorkflowSettingsWriteThePriority(t *testing.T) {
	t.Parallel()

	src := "---\nname: x\n---\nGo\n"
	r := wire.WorkflowSettingsRequest{Priority: new("high")}
	got, err := workflowSettingsText(&r, &wire.Workflow{}, src)
	if err != nil || !strings.Contains(got, "priority: high\n---") {
		t.Fatalf("%q %v", got, err)
	}
	for _, clear := range []string{"none", ""} {
		r.Priority = new(clear)
		if back, err := workflowSettingsText(&r, &wire.Workflow{}, got); err != nil || strings.Contains(back, "priority") {
			t.Fatalf("%q: %q %v", clear, back, err)
		}
	}
	r.Priority = new("urgent")
	if urgent, err := workflowSettingsText(&r, &wire.Workflow{}, src); err != nil || !strings.Contains(urgent, "priority: urgent\n---") {
		t.Fatalf("urgent: %q %v", urgent, err)
	}
	r.Priority = new("lowest")
	if lowest, err := workflowSettingsText(&r, &wire.Workflow{}, src); err != nil || !strings.Contains(lowest, "priority: lowest\n---") {
		t.Fatalf("lowest: %q %v", lowest, err)
	}
	// Left out, it is left alone.
	if same, err := workflowSettingsText(&wire.WorkflowSettingsRequest{}, &wire.Workflow{}, got); err != nil || same != got {
		t.Fatalf("%q %v", same, err)
	}
}

// The session a run starts gets the workflow's priority, as start_session sets one: set on
// the session, so it wins over its issue's (#8047).
func TestARunStartsItsSessionAtTheWorkflowsPriority(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	folder := store.FolderURL(dir)
	must(t, os.MkdirAll(workflowsFolder(dir), 0o755))                      //nolint:gosec // G301: the mode workflow folders have
	must(t, os.WriteFile(filepath.Join(workflowsFolder(dir), "urgent.md"), //nolint:gosec // G306: the mode workflow files have
		[]byte("---\nname: Urgent\npriority: high\n---\nFix it.\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(workflowsFolder(dir), "plain.md"), //nolint:gosec // G306: the mode workflow files have
		[]byte("---\nname: Plain\n---\nLook.\n"), 0o644))
	approveAll(t, c, folder)
	for id, want := range map[string]*wire.SessionPriority{"urgent": new(wire.SessionPriorityHigh), "plain": nil} {
		var s wire.WorkflowSummary
		mustUnmarshal(t, c.call(t, 2, "workflows/run", map[string]any{"folder": folder, "workflowID": id}), &s)
		if s.LastOutcome == nil || s.LastOutcome.Ran == nil {
			t.Fatalf("%s: %+v", id, s)
		}
		a := d.Store.Agent(s.LastOutcome.Ran.AgentID)
		if a == nil || !samePriority(a.PrioritySet, want) {
			t.Fatalf("%s: %+v", id, a)
		}
		if want != nil && priorityRank(a) != 0 {
			t.Fatalf("%s: rank %d", id, priorityRank(a))
		}
	}
}
