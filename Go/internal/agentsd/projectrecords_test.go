package agentsd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// inProjectFolder adds a folder of repo in project to d, and gives it the repo.
func inProjectFolder(t *testing.T, d *Daemon, c *conn, id int, project string, repo forgeRepo) string {
	t.Helper()
	folder := realTempDir(t)
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project": "`+project+`"}`+"\n"), 0o600))
	c.call(t, id, "folders/add", map[string]any{"folder": store.FolderURL(folder)})
	return folder
}

// #8959: a call that names a project reaches only that project's forge and lineage records; a
// record of another project is notInProject, and a call that names none is not checked.
func TestRecordMethodsCheckTheirProject(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	ours, theirs := forgeRepo{"github", "alexec/ours"}, forgeRepo{"github", "alexec/theirs"}
	one := inProjectFolder(t, d, c, 1, "p-one", ours)
	two := inProjectFolder(t, d, c, 2, "p-two", theirs)
	setRepos(d, map[string]forgeRepo{one: ours, two: theirs})
	node := ours.issue(7)

	if e := c.callError(t, 3, "lineage/walk", map[string]any{"node": node, "project": "p-two"}); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("another project's node: %+v, want notInProject", e)
	}
	c.call(t, 4, "lineage/walk", map[string]any{"node": node, "project": "p-one"})
	c.call(t, 5, "lineage/walk", map[string]any{"node": node})
	if e := c.callError(t, 6, "lineage/walk", map[string]any{"node": node, "project": "not a project"}); e == nil || e.Code != CodeInvalidParams {
		t.Fatalf("a bad project id: %+v, want invalid params", e)
	}

	// Each node a call names is checked: a blocker in another project is refused before the forge is asked.
	blocked := map[string]any{"node": node, "add": []wire.LineageNode{theirs.issue(9)}, "project": "p-one"}
	if e := c.callError(t, 7, "forge/blocked-by", blocked); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("a blocker in another project: %+v, want notInProject", e)
	}
	link := map[string]any{"from": node, "to": theirs.issue(9), "rel": "fixes", "source": "manual", "project": "p-one"}
	if e := c.callError(t, 8, "lineage/link", link); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("a link to another project: %+v, want notInProject", e)
	}

	// lineage/sessions names an issue by its number: a project narrows it to its own repositories.
	mine, other := sessionNode("00000000-0000-0000-0000-000000000001"), sessionNode("00000000-0000-0000-0000-000000000002")
	d.lineageDo(func() {
		d.link(mine, node, lineage.RelWorksOn, lineage.SourceStart)
		d.link(other, theirs.issue(7), lineage.RelWorksOn, lineage.SourceStart)
	})
	d.lineageSettle(2 * time.Second)
	var got wire.LineageSessions
	mustUnmarshal(t, c.call(t, 9, "lineage/sessions", map[string]any{"number": 7, "project": "p-one"}), &got)
	if len(got.Matches) != 1 || got.Matches[0].On != node {
		t.Fatalf("p-one's #7: %+v", got.Matches)
	}
	mustUnmarshal(t, c.call(t, 10, "lineage/sessions", map[string]any{"number": 7}), &got)
	if len(got.Matches) != 2 {
		t.Fatalf("every #7 with no project: %+v", got.Matches)
	}
}

// #8959: a request and a doc are in their folder's project.
func TestFolderRecordsCheckTheirProject(t *testing.T) {
	t.Parallel()

	if err := folderInProject(new("p-one"), "", "That request"); err == nil {
		t.Fatal("a record in no folder is in no project")
	}
	folder := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project": "p-one"}`), 0o600))
	if err := folderInProject(new("p-one"), folder, "That request"); err != nil {
		t.Fatal(err)
	}
	if err := folderInProject(new("p-two"), folder, "That request"); err == nil || err.(*Error).Code != wire.FailureNotInProject { //nolint:errorlint // folderInProject's own *Error
		t.Fatalf("%v, want notInProject", err)
	}
	if err := folderInProject(nil, folder, "That request"); err != nil {
		t.Fatalf("no project is not checked: %v", err)
	}
}
