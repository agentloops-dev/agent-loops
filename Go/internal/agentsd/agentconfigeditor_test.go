package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The editor (#2630) lists, saves and deletes Markdown files in a project's skills and
// workflows, and refuses any path out of its section.
func TestTheAgentConfigEditorKeepsToItsSection(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	folder := t.TempDir()
	anAgentIn(t, d, folder)
	url := store.FolderURL(folder)

	save := func(id int, kind, path, content string) {
		c.call(t, id, "agentConfig/editorSave", map[string]any{"folder": url, "kind": kind, "path": path, "content": content})
	}
	list := func(id int, kind string) wire.AgentConfigEditorFiles {
		var files wire.AgentConfigEditorFiles
		if err := json.Unmarshal(c.call(t, id, "agentConfig/editorFiles", map[string]any{"folder": url, "kind": kind}), &files); err != nil {
			t.Fatal(err)
		}
		return files
	}

	save(3, "skills", "lint/SKILL.md", "---\nname: lint\n---\nRun the linter.\n")
	if files := list(5, "skills"); len(files) != 1 || files[0].Path != "lint/SKILL.md" {
		t.Fatalf("skills: %+v", files)
	}

	for i, path := range []string{"../escape.md", "/tmp/abs.md", ".hidden.md", "notes.txt", "a/b.md"} {
		msg := c.callErr(t, 10+i, "agentConfig/editorSave", map[string]any{"folder": url, "kind": "workflows", "path": path, "content": "x"})
		if msg == "" {
			t.Fatalf("%s was accepted", path)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, ".agents", "escape.md")); err == nil {
		t.Fatal("a file was written out of its section")
	}
	if msg := c.callErr(t, 20, "agentConfig/editorFiles", map[string]any{"folder": url, "kind": "plugins"}); !strings.Contains(msg, "skills or workflows") {
		t.Fatalf("other kind: %s", msg)
	}

	path := filepath.Join(folder, ".agents", "personas", "reviewer.md")
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte("Keep these instructions.\n"), 0o600))
	c.callErr(t, 21, "agentConfig/editorSave", map[string]any{"folder": url, "kind": "personas", "path": "reviewer.md", "content": "", "delete": true})
	bytes, err := os.ReadFile(path)
	must(t, err)
	if string(bytes) != "Keep these instructions.\n" {
		t.Fatal("the old editor changed the persona")
	}
}

// A skill whose front matter cannot be read is refused, as a workflow is
// (#2762), and nothing is written; a skill's other files and a body with no front
// matter save as they are.
func TestTheAgentConfigEditorRefusesFrontMatterItCannotRead(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	folder := t.TempDir()
	anAgentIn(t, d, folder)
	url := store.FolderURL(folder)

	for i, f := range []struct{ kind, path, content string }{
		{"skills", "lint/SKILL.md", "---\nname: lint\ndescription: [\n---\nRun it.\n"},
	} {
		msg := c.callErr(t, 1+i, "agentConfig/editorSave", map[string]any{"folder": url, "kind": f.kind, "path": f.path, "content": f.content})
		if !strings.Contains(msg, "front matter could not be read") || !strings.Contains(msg, "Nothing was saved") {
			t.Fatalf("%s: %q", f.path, msg)
		}
		if _, err := os.Stat(filepath.Join(folder, ".agents", f.kind, f.path)); err == nil {
			t.Fatalf("%s was written", f.path)
		}
	}
	c.call(t, 12, "agentConfig/editorSave", map[string]any{"folder": url, "kind": "skills", "path": "lint/notes.md", "content": "---\nnot: [\n"})
}
