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
	if s, _ := d.folderSummary(dir); s.ProjectLimits != nil || s.EffectiveHelperTotal == nil ||
		*s.EffectiveHelperTotal != defaultHelpersNotArchived || s.HelperTotalFrom == nil || *s.HelperTotalFrom != "default" {
		t.Fatalf("the default applies before admission is on: project=%+v, total=%v, source=%+v",
			s.ProjectLimits, s.EffectiveHelperTotal, s.HelperTotalFrom)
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

	// The folder's agent settings set the project total.
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 12},
	}})
	if got := snapshot(); got != (sessionadmission.Limits{Working: before.Working, Total: 12, Pending: before.Pending}) {
		t.Fatalf("the project's limits = %+v, want the total raised to 12 from %+v", got, before)
	}
	s, _ := d.folderSummary(dir)
	if s.ProjectLimits == nil || *s.ProjectLimits != (wire.ProjectAdmissionLimits{Working: int64(before.Working), Total: 12, Pending: int64(before.Pending)}) {
		t.Fatalf("the summary's project limits = %+v", s.ProjectLimits)
	}

	// Project Settings ▸ Work at Once's old helper limits go the same way.
	c.call(t, 3, "folders/setHelperLimits", map[string]any{"folder": "file://" + dir + "/", "limits": map[string]any{
		"running": 4, "notArchived": 9, "queued": 12,
	}})
	if got := snapshot(); got != (sessionadmission.Limits{Working: before.Working, Total: 9, Pending: before.Pending}) {
		t.Fatalf("the project's limits = %+v, want a total of 9 with the other values from %+v", got, before)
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
			total := n
			_ = d.setFolderSettings(&wire.SetFolderAgentSettingsRequest{Folder: store.FolderURL(dir),
				Settings: wire.AgentSettings{Helpers: &wire.HelperSettings{MostNotArchived: &total}}})
		}()
	}
	wg.Wait()
	a, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	must(t, err)
	file := d.folderSettings(dir).Helpers
	if file == nil || file.MostNotArchived == nil || int(*file.MostNotArchived) != a.Limits.Total {
		t.Fatalf("the file says %+v, the project a total of %d", file, a.Limits.Total)
	}
}
