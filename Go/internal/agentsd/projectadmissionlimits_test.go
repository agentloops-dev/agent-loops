package agentsd

import (
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Once a project's admission is on, a limit raised in Settings is the project's limit, and
// the folder's summary says the limits that apply (#8321).
func TestAHelperLimitSetInSettingsChangesTheProjectsLimits(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	if s, _ := d.folderSummary(dir); s.ProjectLimits != nil {
		t.Fatalf("no project limits before admission is on: %+v", s.ProjectLimits)
	}
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	snapshot := func() sessionadmission.Limits {
		t.Helper()
		a, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
		must(t, err)
		if !a.Active {
			t.Fatal("project admission is not active")
		}
		return a.Limits
	}
	before := snapshot()

	// Folder Settings ▸ Policy: only the queue is raised; the others keep the project's.
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostQueued": 12},
	}})
	if got := snapshot(); got != (sessionadmission.Limits{Working: before.Working, Total: before.Total, Pending: 12}) {
		t.Fatalf("the project's limits = %+v, want the pending raised to 12 from %+v", got, before)
	}
	s, _ := d.folderSummary(dir)
	if s.ProjectLimits == nil || *s.ProjectLimits != (wire.ProjectAdmissionLimits{Working: int64(before.Working), Total: int64(before.Total), Pending: 12}) {
		t.Fatalf("the summary's project limits = %+v", s.ProjectLimits)
	}

	// Project Settings ▸ Work at Once's old helper limits go the same way.
	c.call(t, 3, "folders/setHelperLimits", map[string]any{"folder": "file://" + dir + "/", "limits": map[string]any{
		"running": 4, "notArchived": 9, "queued": 12,
	}})
	if got := snapshot(); got != (sessionadmission.Limits{Working: 4, Total: 9, Pending: 12}) {
		t.Fatalf("the project's limits = %+v, want 4, 9 and 12", got)
	}

	// A change made on another machine (Session capacity) shows in the summary too.
	_, err = d.configureAdmission(dir, sessionadmission.Limits{Working: 2, Total: 6, Pending: 3})
	must(t, err)
	if s, _ := d.folderSummary(dir); s.ProjectLimits == nil || s.ProjectLimits.Total != 6 {
		t.Fatalf("the summary's project limits = %+v, want a total of 6", s.ProjectLimits)
	}
}

// Saves at once (a stepper pressed fast) leave the folder's file and the project's limits the
// same: each save changes the project and writes the file before the next one starts (#8321).
func TestHelperLimitSavesAtOnceLeaveTheFileAndTheProjectTheSame(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	c.drain() // the saves tell the client; nothing here reads it
	var wg sync.WaitGroup
	for n := int64(2); n <= 20; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			queued := n
			_, _ = d.setFolderPolicy(wire.SetFolderPolicyRequest{Folder: store.FolderURL(dir),
				Rules: wire.PolicyRules{Helpers: &wire.PolicyHelpers{MostQueued: &queued}}})
		}()
	}
	wg.Wait()
	a, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	must(t, err)
	file := d.folderApprovedRules(dir).Helpers
	if file == nil || file.MostQueued == nil || int(*file.MostQueued) != a.Limits.Pending {
		t.Fatalf("the file says %+v, the project %d pending", file, a.Limits.Pending)
	}
}
