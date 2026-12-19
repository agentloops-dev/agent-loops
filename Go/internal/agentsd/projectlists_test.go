package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The project lists (#8955): with project, client/catchUp, agents/list, folders/list and
// the other session lists return only that project's records; with none (an old client),
// every project's, as before.

func TestProjectListsReturnOnlyTheAskedProject(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	one, other := wire.NewProjectID(), wire.NewProjectID()
	dirOne, dirOther := t.TempDir(), t.TempDir()
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(dirOne), "project": one})
	c.call(t, 2, "folders/add", map[string]any{"folder": store.FolderURL(dirOther), "project": other})
	a := seeded(t, d, dirOne, nil)
	b := seeded(t, d, dirOther, nil)

	ids := func(agents []wire.Agent) map[wire.UUID]bool {
		out := map[wire.UUID]bool{}
		for _, a := range agents {
			out[a.ID] = true
		}
		return out
	}

	var agents []wire.Agent
	mustUnmarshal(t, c.call(t, 3, "agents/list", wire.ListRequest{Lean: true, Project: &one}), &agents)
	if got := ids(agents); len(got) != 1 || !got[a.ID] {
		t.Fatalf("agents/list for one project: %v", got)
	}
	mustUnmarshal(t, c.call(t, 4, "agents/list", wire.ListRequest{Lean: true}), &agents)
	if got := ids(agents); len(got) != 2 || !got[a.ID] || !got[b.ID] {
		t.Fatalf("agents/list with no project: %v", got)
	}

	var snap wire.CatchUpSnapshot
	mustUnmarshal(t, c.call(t, 5, "client/catchUp", wire.CatchUpRequest{Project: &other, Parts: []string{"pins"}}), &snap)
	if got := ids(snap.Agents); len(got) != 1 || !got[b.ID] {
		t.Fatalf("catchUp agents for the other project: %v", got)
	}
	if len(snap.Folders) != 1 || store.FolderPath(snap.Folders[0].Folder.Folder) != dirOther {
		t.Fatalf("catchUp folders for the other project: %+v", snap.Folders)
	}
	mustUnmarshal(t, c.call(t, 6, "client/catchUp", wire.CatchUpRequest{}), &snap)
	if len(snap.Agents) != 2 || len(snap.Folders) != 2 {
		t.Fatalf("catchUp with no project: %d agents, %d folders", len(snap.Agents), len(snap.Folders))
	}

	var folders []wire.FolderSummary
	mustUnmarshal(t, c.call(t, 7, "folders/list", wire.FoldersListRequest{Project: &one}), &folders)
	if len(folders) != 1 || store.FolderPath(folders[0].Folder.Folder) != dirOne {
		t.Fatalf("folders/list for one project: %+v", folders)
	}
	mustUnmarshal(t, c.call(t, 8, "folders/list", wire.FoldersListRequest{}), &folders)
	if len(folders) != 2 {
		t.Fatalf("folders/list with no project: %d folders", len(folders))
	}
	nobody := wire.NewProjectID()
	mustUnmarshal(t, c.call(t, 9, "folders/list", wire.FoldersListRequest{Project: &nobody}), &folders)
	if len(folders) != 0 {
		t.Fatalf("folders/list for a project with no folder here: %+v", folders)
	}
}

func TestFolderProjectIndexSeesAChangedFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	first, second := wire.NewProjectID(), wire.NewProjectID()
	must(t, setFolderConfig(dir, "project", first))
	if got := projectOfFolder(dir); got != first {
		t.Fatalf("project %q, want %q", got, first)
	}
	// Written by hand, as git checkout or an editor does: the index reads it again.
	path := folderConfigPath(dir)
	must(t, os.WriteFile(path, []byte(`{"project": "`+second+`", "other": 1}`), 0o600))
	if got := projectOfFolder(dir); got != second {
		t.Fatalf("project %q after the file changed, want %q", got, second)
	}
	must(t, os.Remove(path))
	if got := projectOfFolder(dir); got != "" {
		t.Fatalf("project %q after the file went, want none", got)
	}
}

// The benchmark of #8955: 20 projects of one folder each, 50 sessions in each, and a
// client that asks for one project. "all" is what an old client asks (no project), which
// is what each call answered before #8955 for client/catchUp; agents/list filtered then too,
// but read every folder.json and every record to do it.
//
//	go test -run '^$' -bench 'ProjectLists' -benchmem ./internal/agentsd
const (
	benchProjects        = 20
	benchProjectSessions = 50
)

func projectListsStore(b *testing.B) (*Daemon, string) {
	b.Helper()
	d, err := New(context.Background(), b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(d.Shutdown)
	b.Cleanup(d.stopFolderWatches)
	root := b.TempDir()
	records := make([]wire.Folder, benchProjects)
	var asked string
	for i := range records {
		dir := filepath.Join(root, fmt.Sprintf("project-%02d", i))
		if err := os.Mkdir(dir, 0o750); err != nil {
			b.Fatal(err)
		}
		id := wire.NewProjectID()
		if err := setFolderConfig(dir, "project", id); err != nil {
			b.Fatal(err)
		}
		// As a folder added long ago: a file written now is "racy" to the index for 2 s.
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(folderConfigPath(dir), old, old); err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			asked = id
		}
		records[i] = wire.Folder{Folder: store.FolderURL(dir), AddedAt: now()}
	}
	// Into the store, not by folders/add: the folder watches would start on each.
	if err := d.Store.SaveFolders(records); err != nil {
		b.Fatal(err)
	}
	for i := range benchProjects * benchProjectSessions {
		at := now() - wire.Date(i)
		title := fmt.Sprintf("Session %04d: fix the flaky test in the sidebar", i)
		a := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: records[i%benchProjects].Folder, State: wire.AgentStateFinished,
			Title: &title, EndedReason: reason(wire.EndedReasonEndTurn), AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{},
			StartOptions: wire.StartOptions{Values: map[string]wire.JSONValue{}, ExtraArguments: []string{}}, CreatedAt: at, LastActivityAt: at}
		if err := d.Store.Save(a); err != nil {
			b.Fatal(err)
		}
	}
	return d, asked
}

func BenchmarkProjectLists(b *testing.B) {
	d, asked := projectListsStore(b)
	report := func(b *testing.B, answer func() any) {
		b.ReportAllocs()
		size := 0
		for b.Loop() {
			v, err := json.Marshal(answer())
			if err != nil {
				b.Fatal(err)
			}
			size = len(v)
		}
		b.ReportMetric(float64(size), "answer-bytes")
	}
	for _, scope := range []struct {
		name    string
		project *string
	}{{"all", nil}, {"one", &asked}} {
		b.Run("catchUp/"+scope.name, func(b *testing.B) {
			report(b, func() any { return d.catchUp(wire.CatchUpRequest{Project: scope.project}) })
		})
		b.Run("agentsList/"+scope.name, func(b *testing.B) {
			report(b, func() any {
				out, err := d.agentsList(&wire.ListRequest{Lean: true, Project: scope.project})
				if err != nil {
					b.Fatal(err)
				}
				return out
			})
		})
	}
}
