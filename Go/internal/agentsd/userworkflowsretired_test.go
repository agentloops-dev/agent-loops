package agentsd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A user workflow is retired (#10236): it is listed as inactive, never runs, is not shown in a
// project's folder, refuses every change, and its file stays as it was.
func TestAUserWorkflowIsInactiveAndItsFileStays(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	home := t.TempDir()
	d.PersonalHome = home
	dir := folder(t, c, 1)
	must(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))                                                                             //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:o/n.git\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	url := store.FolderURL(dir)
	id := "mine"
	text := "---\nname: Mine\non:\n  - schedule: hourly\nagent: new\n---\n\nDo it.\n"
	must(t, os.MkdirAll(workflowsFolder(home), 0o755)) //nolint:gosec // G301: a test folder
	file := filepath.Join(workflowsFolder(home), id+".md")
	must(t, os.WriteFile(file, []byte(text), 0o644)) //nolint:gosec // G306: a test file

	// It is reported as inactive, with the reason, and is waiting for nothing.
	d.workflowMu.Lock()
	d.scanLocked()
	d.workflowMu.Unlock()
	s, err := d.oneWorkflow(home, id)
	if err != nil {
		t.Fatal(err)
	}
	if s.IsEnabled || s.AwaitingApproval != nil || s.OffReason == nil || *s.OffReason != wire.WorkflowOffReasonRetired {
		t.Fatalf("not reported as retired: %+v", s)
	}
	for _, next := range s.NextFireAtByTrigger {
		if next != nil {
			t.Fatalf("a retired workflow has a next fire: %v", next)
		}
	}

	// A project's folder does not show it.
	d.workflowMu.Lock()
	d.scanLocked()
	shared := d.fileLocked(dir, id)
	d.workflowMu.Unlock()
	if shared != nil {
		t.Fatalf("shown in a folder: %+v", shared)
	}

	// Not even Run now starts it.
	d.workflowMu.Lock()
	o := d.refusalLocked(fireRequest{folder: home, id: id, byHand: true, trigger: byHandTrigger()}, d.fileLocked(home, id))
	d.workflowMu.Unlock()
	if o == nil || o.Disabled == nil {
		t.Fatalf("it would run: %+v", o)
	}
	d.fire(&fireRequest{folder: home, id: id, byHand: true, trigger: byHandTrigger()})
	if got := d.Store.Agents(); len(got) != 0 {
		t.Fatalf("it started %d agents", len(got))
	}

	// Every change is refused.
	refused := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s was allowed", what)
		}
	}
	_, err = d.enableWorkflow(wire.WorkflowEnableRequest{Folder: store.FolderURL(home), WorkflowID: id, Enabled: true}, "person")
	refused("enable", err)
	_, err = d.archiveWorkflow(wire.WorkflowArchiveRequest{Folder: store.FolderURL(home), WorkflowID: id, Archived: true}, true)
	refused("archive", err)
	refused("delete", d.deleteWorkflow(wire.WorkflowRequest{Folder: store.FolderURL(home), WorkflowID: id}))
	refused("editor save", d.saveAgentConfigEditorWorkflow(wire.AgentConfigEditorSaveRequest{Path: id + ".md", Content: "x"}, home, false))
	refused("editor delete", d.saveAgentConfigEditorWorkflow(wire.AgentConfigEditorSaveRequest{Path: id + ".md"}, home, true))
	_, err = d.workflowToolWrite(home, id, "x")
	refused("agent write", err)
	_, err = d.workflowToolRemove(home, id)
	refused("agent remove", err)
	_ = url

	// Its file is as it was.
	if got, err := os.ReadFile(file); err != nil || string(got) != text {
		t.Fatalf("the file changed: %q, %v", got, err)
	}
}
