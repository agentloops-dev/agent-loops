package agentsd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports FolderArchiveTests, FolderDeleteTests, HelperLimitTests, DiskSpaceTests,
// FolderDetectionTests and GitRemoteTests for a server.

func TestArchiveUnarchiveAndDeleteAFolder(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	folder := store.FolderURL(dir)
	working := seeded(t, d, dir, func(a *wire.Agent) {
		title := "Busy"
		a.State, a.EndedReason, a.Title = wire.AgentStateRunning, nil, &title
	})
	if e := c.callError(t, 2, "folders/archive", map[string]any{"folder": folder}); e.Code != wire.FailureFolderHasLiveAgents || e.Message != "Stop these first: Busy." {
		t.Fatalf("%+v", e)
	}
	d.change(working.ID, func(a *wire.Agent) {
		a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonCancelled)
	})
	if e := c.callError(t, 3, "folders/delete", map[string]any{"folder": folder}); e.Message != "Only an archived folder can be deleted. Archive it first." {
		t.Fatal(e.Message)
	}
	var s wire.FolderSummary
	mustUnmarshal(t, c.call(t, 4, "folders/archive", map[string]any{"folder": folder}), &s)
	if s.Folder.ArchivedAt == nil {
		t.Fatalf("%+v", s.Folder)
	}
	s = wire.FolderSummary{}
	mustUnmarshal(t, c.call(t, 5, "folders/unarchive", map[string]any{"folder": folder}), &s)
	if s.Folder.ArchivedAt != nil {
		t.Fatal("still archived")
	}
	c.call(t, 6, "folders/archive", map[string]any{"folder": folder})
	c.in <- `{"jsonrpc":"2.0","id":7,"method":"folders/delete","params":{"folder":"` + string(folder) + `"}}`
	c.until(t, "folder/removed", func(method string, _ json.RawMessage) bool { return method == "folder/removed" })
	if d.Store.Agent(working.ID) != nil || len(d.Store.Folders()) != 0 || !isDir(dir) {
		t.Fatal("not deleted, or its folder went too")
	}
}

func TestAFoldersSettingsAreItsFile(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	folder := store.FolderURL(dir)
	// An older client can still save the total with the retired limits in its request.
	var s wire.FolderSummary
	mustUnmarshal(t, c.call(t, 3, "folders/setHelperLimits", map[string]any{"folder": folder, "limits": map[string]any{"running": 4, "notArchived": 6, "queued": 2, "agentsMayArchive": true}}), &s)
	if l := s.Folder.HelperLimits; l == nil || l.Running != nil || l.NotArchived == nil || *l.NotArchived != 6 ||
		l.Queued != nil || l.AgentsMayArchive != nil {
		t.Fatalf("%+v", s.Folder.HelperLimits)
	}
	// The total is the folder's helpers.mostNotArchived in folder.json (#10659), not the old
	// helperLimits.
	b, _ := os.ReadFile(filepath.Join(dir, ".agents", "folder.json"))
	var kept struct {
		Helpers      *wire.HelperSettings `json:"helpers"`
		HelperLimits json.RawMessage      `json:"helperLimits"`
	}
	mustUnmarshal(t, b, &kept)
	if kept.Helpers == nil || kept.Helpers.MostNotArchived == nil || *kept.Helpers.MostNotArchived != 6 || kept.HelperLimits != nil {
		t.Fatalf("%s", b)
	}
	if notArchived := d.helperTotalIn(dir); notArchived != 6 {
		t.Fatal(notArchived)
	}
	if e := c.callError(t, 30, "folders/setHelperLimits", map[string]any{"folder": folder, "limits": map[string]any{"notArchived": 1001}}); e.Message != "Helpers not yet archived must be between 1 and 1000." {
		t.Fatal(e.Message)
	}
	// An empty request clears the folder total.
	s = wire.FolderSummary{}
	mustUnmarshal(t, c.call(t, 31, "folders/setHelperLimits", map[string]any{"folder": folder, "limits": map[string]any{}}), &s)
	if l := s.Folder.HelperLimits; l != nil {
		t.Fatalf("%+v", s.Folder.HelperLimits)
	}
	if total := d.helperTotalIn(dir); total != defaultHelpersNotArchived {
		t.Fatal(total)
	}
	if e := c.callError(t, 4, "folders/setDiskSpace", map[string]any{"folder": folder, "diskSpace": map[string]any{"lowPercent": 1, "criticalPercent": 5}}); e.Message != "Critical disk space can't be more than low disk space." {
		t.Fatal(e.Message)
	}
	c.call(t, 5, "folders/setDiskSpace", map[string]any{"folder": folder, "diskSpace": map[string]any{"lowPercent": 30, "criticalPercent": 1}})
	b, _ = os.ReadFile(filepath.Join(dir, ".agents", "folder.json"))
	// The project id that adding the folder wrote (#2317) stays beside them.
	if s.Project == nil || string(b) != "{\n  \"diskSpace\" : {\n    \"lowPercent\" : 30\n  },\n  \"project\" : \""+*s.Project+"\"\n}\n" {
		t.Fatalf("%s", b)
	}
	must(t, os.WriteFile(filepath.Join(dir, ".agents", "folder.json"), []byte("[1]"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	if e := c.callError(t, 6, "folders/setDiskSpace", map[string]any{"folder": folder, "diskSpace": map[string]any{}}); !strings.HasPrefix(e.Message, ".agents/folder.json is not a JSON object") {
		t.Fatal(e.Message)
	}
	mustUnmarshal(t, c.call(t, 7, "folders/setPinned", map[string]any{"folder": folder, "pinned": true}), &s)
	if s.Folder.Pinned == nil || !*s.Folder.Pinned {
		t.Fatal("not pinned")
	}
}

func TestFindingFolders(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	parent := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(parent, "plain"), 0o755))        //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.MkdirAll(filepath.Join(parent, "repo", ".git"), 0o755)) //nolint:gosec // G301: the mode this folder always had; only its error is new
	var found []wire.FoundFolder
	mustUnmarshal(t, c.call(t, 1, "folders/find", map[string]any{"folders": []string{filepath.Join(parent, "plain"), " ", filepath.Join(parent, "repo")}}), &found)
	if len(found) != 2 || found[0].Typed == nil || found[0].IsRepository || !found[0].Exists || !found[1].IsRepository {
		t.Fatalf("%+v", found)
	}
}

// #2134: no chat folder. A host with a personal home lists only the folders added.
func TestNoChatFolder(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.PersonalHome = t.TempDir()
	var ps []wire.FolderSummary
	mustUnmarshal(t, c.call(t, 1, "folders/list", map[string]any{}), &ps)
	if len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
	if _, err := os.Stat(filepath.Join(d.PersonalHome, ".agents", "chat")); !os.IsNotExist(err) {
		t.Fatalf("~/.agents/chat made: %v", err)
	}
}

// #4506: folderChanged says one folder's summary, the same row folders(true) would make
// for it, not a summary of every folder.
func TestFolderChangedSummaryMatchesFolders(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	root := t.TempDir()
	const n = 4
	records := make([]wire.Folder, n)
	for i := range records {
		dir := filepath.Join(root, fmt.Sprintf("folder-%d", i))
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		records[i] = wire.Folder{Folder: store.FolderURL(dir), AddedAt: now()}
	}
	if err := d.Store.SaveFolders(records); err != nil {
		t.Fatal(err)
	}
	target := store.FolderPath(records[2].Folder)
	var liveID wire.UUID
	for i := range n * 3 {
		dir := store.FolderPath(records[i%n].Folder)
		a := seeded(t, d, dir, nil)
		if dir == target {
			liveID = a.ID
		}
	}
	d.change(liveID, func(a *wire.Agent) { a.Title = nil })
	var got wire.FolderSummary
	c.until(t, "folder/changed", func(method string, params json.RawMessage) bool {
		if method != wire.NotifyFolderChanged.Name {
			return false
		}
		var s wire.FolderSummary
		if json.Unmarshal(params, &s) != nil {
			return false // another notification, or not this one yet
		}
		if store.FolderPath(s.Folder.Folder) != target {
			return false
		}
		got = s
		return true
	})
	var want wire.FolderSummary
	found := false
	for _, s := range d.folders(true) {
		if store.FolderPath(s.Folder.Folder) == target {
			want, found = s, true
			break
		}
	}
	if !found {
		t.Fatal("folders(true) has no row for the target folder")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folder/changed:\n%+v\nfolders(true):\n%+v", got, want)
	}
}

func TestGitAddresses(t *testing.T) {
	t.Parallel()

	for url, want := range map[string]string{
		"https://github.com/alexec/Agents.git": "github.com/alexec/agents",
		"git@github.com:alexec/Agents.git":     "github.com/alexec/agents",
		"ssh://git@example.com:22/x/y":         "example.com:22/x/y",
	} {
		r, ok := parseRemote(url)
		if !ok || r.identity() != want {
			t.Errorf("%s: %v %q", url, ok, r.identity())
		}
	}
	for _, bad := range []string{"-x", "/local/path", "https://machine/", "a b"} {
		if _, ok := parseRemote(bad); ok {
			t.Errorf("%q read as an address", bad)
		}
	}
	r, _ := parseRemote("https://github.com/alexec/x")
	if cloneFailure(r, "fatal: repository 'x' not found\n") != "Could not clone github.com/alexec/x: repository 'x' not found" ||
		!strings.HasPrefix(cloneFailure(r, "Could not resolve host: github.com"), "Could not reach github.com.") {
		t.Fatal(cloneFailure(r, "fatal: repository 'x' not found\n"))
	}
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	if e := c.callError(t, 1, "folders/clone", map[string]any{"url": "nope"}); e.Code != wire.FailureNotACloneURL {
		t.Fatalf("%+v", e)
	}
}
