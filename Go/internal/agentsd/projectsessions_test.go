package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8958: a call that names a session and a project reaches only that project's sessions; a
// session of another project is notInProject, and a call that names no project (an old
// client) is not checked.
func TestSessionMethodsCheckTheirProject(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	one, other := wire.NewProjectID(), wire.NewProjectID()
	dirOne, dirOther := t.TempDir(), t.TempDir()
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(dirOne), "project": one})
	c.call(t, 2, "folders/add", map[string]any{"folder": store.FolderURL(dirOther), "project": other})
	a := seeded(t, d, dirOne, nil)

	rename := func(project *string) map[string]any {
		m := map[string]any{"agentID": a.ID, "title": "Renamed"}
		if project != nil {
			m["project"] = *project
		}
		return m
	}
	if e := c.callError(t, 3, "agents/rename", rename(&other)); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("another project's session: %+v, want notInProject", e)
	}
	if got := d.Store.Agent(a.ID); got.Title != nil && *got.Title == "Renamed" {
		t.Fatal("a refused call renamed the session")
	}
	c.call(t, 4, "agents/rename", rename(&one))
	c.call(t, 5, "agents/rename", rename(nil))
	bad := "not a project"
	if e := c.callError(t, 6, "agents/rename", rename(&bad)); e == nil || e.Code != CodeInvalidParams {
		t.Fatalf("a bad project id: %+v, want invalid params", e)
	}

	// A session that is not here is the handler's to say, not notInProject.
	gone := map[string]any{"agentID": wire.UUID("00000000-0000-0000-0000-000000000000"), "title": "x", "project": one}
	if e := c.callError(t, 7, "agents/rename", gone); e == nil || e.Code == wire.FailureNotInProject {
		t.Fatalf("a session that is not here: %+v", e)
	}

	// git/trailers names its session as session.
	if e := c.callError(t, 8, "git/trailers", map[string]any{"session": a.ID, "project": other}); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("git/trailers for another project's session: %+v, want notInProject", e)
	}

	// agents/start is checked by the folder it starts in.
	startAsk := map[string]any{"runtimeID": "none", "cwd": store.FolderURL(dirOne), "prompt": []any{}, "attachments": []any{},
		"startOptions": map[string]any{}, "additionalDirectories": []any{}, "mcpServers": []any{}, "labels": []any{}, "project": other}
	if e := c.callError(t, 9, "agents/start", startAsk); e == nil || e.Code != wire.FailureNotInProject {
		t.Fatalf("a start in another project's folder: %+v, want notInProject", e)
	}
}

// #8958: each method of sessionMethods is served here, so the check wraps a real handler.
func TestSessionMethodsAreServed(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	for method := range sessionMethods {
		if d.handlers[method] == nil {
			t.Errorf("%s has no handler, so it is not checked", method)
		}
	}
}
