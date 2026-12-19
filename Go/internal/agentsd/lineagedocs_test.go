package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func writeDoc(t *testing.T, root, rel string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# A doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// #3308: a read of a doc under specs/ or docs/, in the folder or the session's worktree, and a
// docs page fetched, are reads; a doc's path or a docs page's address said is links-to. A path
// that is not there, a file outside specs/ and docs/, and an address that is not a docs page
// link nothing.
func TestDocsASessionReadsOrLinksTo(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder, worktree := t.TempDir(), t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	writeDoc(t, folder, "docs/how-to/use-jira.md")
	spec := writeDoc(t, worktree, "specs/2348-lineage/spec.md")
	readme := writeDoc(t, folder, "README.md")
	a := seeded(t, d, worktree, func(a *wire.Agent) {
		a.Worktree = &wire.AgentWorktree{Name: "w", Folder: store.FolderURL(folder)}
	})
	read := "read"
	d.noteDocRead(a.ID, &wire.ToolCall{Title: "Read", Kind: &read, Locations: []wire.ToolCallLocation{{Path: spec}, {Path: readme}}})
	d.noteDocRead(a.ID, &wire.ToolCall{Title: "notion fetch", RawInput: json.RawMessage(`{"url":"https://www.notion.so/acme/Design-abc123?pvs=4"}`)})
	d.noteDocRead(a.ID, &wire.ToolCall{Title: "fetch", RawInput: json.RawMessage(`{"url":"https://example.com/docs/x"}`)})
	d.noteDocLinks(a.ID, "I read docs/how-to/use-jira.md and `specs/missing/spec.md`, and the design at "+
		"https://acme.atlassian.net/wiki/spaces/ENG/pages/12/Design. See https://acme.atlassian.net/browse/ENG-1 too.")

	s := sessionNode(a.ID)
	wantLinks(t, active(d, s),
		s.Ref+" reads github:doc:alexec/agents#specs/2348-lineage/spec.md (agent)",
		s.Ref+" reads web:doc:www.notion.so#/acme/Design-abc123 (agent)",
		s.Ref+" links-to github:doc:alexec/agents#docs/how-to/use-jira.md (agent)",
		s.Ref+" links-to web:doc:acme.atlassian.net#/wiki/spaces/ENG/pages/12/Design (agent)")

	// Archived, its doc links end with the rest.
	if err := d.archive(a.ID); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, active(d, s))
}

// #3308: a folder with no forge names its docs by their path.
func TestADocInAFolderWithNoForge(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {}})
	writeDoc(t, folder, "specs/1-x/spec.md")
	a := seeded(t, d, folder, nil)
	d.noteDocLinks(a.ID, "Per specs/1-x/spec.md.")
	s := sessionNode(a.ID)
	wantLinks(t, active(d, s), s.Ref+" links-to file:doc:#"+filepath.ToSlash(folder)+"/specs/1-x/spec.md (agent)")
}

func TestDocsPage(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{
		"https://docs.google.com/document/d/abc/edit":         true,
		"https://drive.google.com/file/d/abc":                 true,
		"https://acme.notion.site/Page-1":                     true,
		"https://confluence.example.com/display/ENG/Design":   true,
		"https://acme.atlassian.net/wiki/spaces/ENG/pages/1/": true,
		"https://acme.atlassian.net/browse/ENG-1":             false,
		"https://github.com/alexec/Agents/issues/7":           false,
		"ftp://notion.so/x":                                   false,
	} {
		if _, ok := docsPage(raw); ok != want {
			t.Errorf("%s: %v, want %v", raw, ok, want)
		}
	}
}
