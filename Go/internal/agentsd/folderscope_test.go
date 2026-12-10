package agentsd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// errorOf is the failure code of the answer to id, or 0 when it is not a failure.
func errorOf(t *testing.T, c *conn, id int, method string, params any) int {
	t.Helper()
	c.send(requestLine(id, method, params))
	var m message
	mustUnmarshal(t, []byte(c.answer(t, id)), &m)
	if m.Error == nil {
		return 0
	}
	return m.Error.Code
}

// #8957: every method of folderMethods is served here, so none goes unchecked by a typo.
func TestFolderMethodsAreServed(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	for method := range folderMethods {
		if d.handlers[method] == nil {
			t.Errorf("%s is not served, so it is not checked", method)
		}
	}
}

// #8957: a call that names a project reaches only a folder of that project; a folder of another
// project is notInProject, and a call that names none is not checked.
func TestFolderMethodsCheckTheirProject(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	one := inProjectFolder(t, d, c, 1, "p-one", forgeRepo{})
	url := store.FolderURL(one)

	id := 10
	ask := func(method string, params map[string]any) int {
		id++
		return errorOf(t, c, id, method, params)
	}
	for _, tc := range []struct {
		method string
		params map[string]any
	}{
		{"policy/folder", map[string]any{"folder": url}},
		{"personas/list", map[string]any{"folder": url}},
		{"skills/list", map[string]any{"destination": map[string]any{"kind": "folder", "folder": one}}},
		{"options/remembered", map[string]any{"runtimeID": "claude-code", "cwd": url}},
	} {
		with := func(project string) map[string]any {
			p := map[string]any{}
			for k, v := range tc.params {
				p[k] = v
			}
			if project != "" {
				p["project"] = project
			}
			return p
		}
		if code := ask(tc.method, with("p-two")); code != wire.FailureNotInProject {
			t.Errorf("%s in another project: code %d, want notInProject", tc.method, code)
		}
		if code := ask(tc.method, with("p-one")); code == wire.FailureNotInProject {
			t.Errorf("%s in its own project: notInProject", tc.method)
		}
		if code := ask(tc.method, with("")); code == wire.FailureNotInProject {
			t.Errorf("%s with no project (an old client): notInProject", tc.method)
		}
		if code := ask(tc.method, with("not a project")); code != CodeInvalidParams {
			t.Errorf("%s with a bad project id: code %d, want invalid params", tc.method, code)
		}
	}

	// The person's own layer is in no project, so a project does not refuse it.
	if code := ask("skills/list", map[string]any{"destination": map[string]any{"kind": "personal"}, "project": "p-two"}); code == wire.FailureNotInProject {
		t.Error("the person's own skills: notInProject")
	}
	// A folder that is not there is its handler's to say.
	gone := store.FolderURL(filepath.Join(t.TempDir(), "gone"))
	if code := ask("policy/folder", map[string]any{"folder": gone, "project": "p-two"}); code == wire.FailureNotInProject {
		t.Error("a folder that is not there: notInProject")
	}
	// folders/setProject names the project the folder joins, not one it must be in.
	if code := ask("folders/setProject", map[string]any{"folder": url, "project": "p-two"}); code != 0 {
		t.Errorf("folders/setProject to another project: code %d", code)
	}
}

// #8957: a folder in no project (its folder.json cannot be read) is in no project's list; only
// folders/list {unassigned} lists it, and an old client's list still has it.
func TestUnassignedFoldersList(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	one := inProjectFolder(t, d, c, 1, "p-one", forgeRepo{})
	broken := realTempDir(t)
	must(t, os.MkdirAll(filepath.Join(broken, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(broken, ".agents", "folder.json"), []byte("not json"), 0o600))
	c.call(t, 2, "folders/add", map[string]any{"folder": store.FolderURL(broken)})

	list := func(id int, params map[string]any) map[string]bool {
		var got []wire.FolderSummary
		mustUnmarshal(t, c.call(t, id, "folders/list", params), &got)
		out := map[string]bool{}
		for _, s := range got {
			out[store.FolderPath(s.Folder.Folder)] = true
		}
		return out
	}
	if got := list(3, map[string]any{"includeArchived": false, "project": "p-one"}); !got[one] || got[broken] {
		t.Errorf("p-one's folders: %v", got)
	}
	if got := list(4, map[string]any{"includeArchived": false, "unassigned": true}); got[one] || !got[broken] {
		t.Errorf("the folders in no project: %v", got)
	}
	if got := list(5, map[string]any{"includeArchived": false}); !got[one] || !got[broken] {
		t.Errorf("an old client's list: %v", got)
	}
}
