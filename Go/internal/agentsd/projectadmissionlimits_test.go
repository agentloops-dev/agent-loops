package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
)

// The old session total, helpers.mostNotArchived, is read and ignored (#10769): a folder's
// settings that still send it change neither the project's limits nor the folder's file.
func TestTheOldSessionTotalChangesNothing(t *testing.T) {
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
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

	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 12},
	}})
	c.call(t, 3, "folders/setHelperLimits", map[string]any{"folder": "file://" + dir + "/", "limits": map[string]any{
		"running": 4, "notArchived": 9, "queued": 12,
	}})
	if got := snapshot(); got != before {
		t.Fatalf("the project's limits = %+v, want them unchanged from %+v", got, before)
	}
	if h := d.folderSettings(dir).Helpers; h != nil {
		t.Fatalf("the folder's file kept the old total: %+v", h)
	}
}
