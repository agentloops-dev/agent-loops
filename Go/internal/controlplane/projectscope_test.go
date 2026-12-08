package controlplane

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8959: a fan-out that names a project asks only the caller's machines with a folder in it, as
// the machines joined them, and passes the project on; one that names none asks every machine,
// as before.
func TestFanOutsAskOnlyTheProjectsMachines(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	var mu sync.Mutex
	asked := map[string][]json.RawMessage{}
	answer := func(name string, out any) func(json.RawMessage) any {
		return func(params json.RawMessage) any {
			mu.Lock()
			asked[name] = append(asked[name], params)
			mu.Unlock()
			return out
		}
	}
	answers := func(name string) map[string]func(json.RawMessage) any {
		return map[string]func(json.RawMessage) any{
			"forge/issues": answer(name, map[string]any{"items": []any{}}),
			"forge/boards": answer(name, map[string]any{"boards": []any{}}),
			"events/list":  answer(name, map[string]any{"events": []any{}}),
		}
	}
	mac := p.allHost("MAC", true, answers("mac"))
	box := p.allHost("BOX", true, answers("box"))
	joinFolders(t, p, mac.member.Host, wire.JoinedFolder{Folder: "file:///Users/a/one/", Name: "one", Project: "p-one"})
	joinFolders(t, p, box.member.Host, wire.JoinedFolder{Folder: "file:///home/a/two/", Name: "two", Project: "p-two"})
	_, window := p.client("Window")

	calls := []struct {
		method string
		params map[string]any
	}{
		{"forge/listAll", map[string]any{"kind": "issues"}},
		{"forge/boardsAll", map[string]any{}},
		{"events/listAll", map[string]any{}},
	}
	for _, c := range calls {
		mu.Lock()
		clear(asked)
		mu.Unlock()
		c.params["project"] = "p-one"
		call(t, window, "", c.method, c.params)
		mu.Lock()
		if len(asked["mac"]) != 1 || len(asked["box"]) != 0 || !strings.Contains(string(asked["mac"][0]), `"project":"p-one"`) {
			t.Fatalf("%s for p-one asked %s", c.method, asked)
		}
		clear(asked)
		mu.Unlock()

		delete(c.params, "project")
		call(t, window, "", c.method, c.params)
		mu.Lock()
		if len(asked["mac"]) != 1 || len(asked["box"]) != 1 || strings.Contains(string(asked["mac"][0]), "project") {
			t.Fatalf("%s for no project asked %s", c.method, asked)
		}
		mu.Unlock()

		c.params["project"] = "not an id"
		if e := callError(t, window, "", c.method, c.params); !strings.Contains(e, "not a project id") {
			t.Fatalf("%s: %s", c.method, e)
		}
	}

	// A project no machine has a folder of asks nobody.
	mu.Lock()
	clear(asked)
	mu.Unlock()
	var got wire.ForgeBoardsAll
	decodeInto(t, call(t, window, "", "forge/boardsAll", map[string]any{"project": "p-none"}), &got)
	if len(got.Boards) != 0 || len(asked) != 0 {
		t.Fatalf("%+v %s", got, asked)
	}
}

// #8959: an artifact's topic is its project: a call that names another project is refused
// notInProject; its own project, a topic that is no project, or no project is not.
func TestArtifactReadsCheckTheirProject(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, window := p.client("Window")
	var made wire.Project
	must(t, json.Unmarshal(call(t, window, "", "projects/set", wire.ProjectSet{Name: "Ours"}), &made))
	ref := "agents:artifact:" + made.ID + "#plan"
	m := p.s.methods

	for _, method := range []string{"artifacts/get", "artifacts/restore", "artifacts/versions", "artifacts/verify"} {
		ask, _ := json.Marshal(map[string]any{"ref": ref, "project": "p-other"})
		err := m.artifactInProject(method, ask)
		var rpc *RPCError
		if e, ok := err.(*RPCError); ok { //nolint:errorlint // artifactInProject's own *RPCError
			rpc = e
		}
		if rpc == nil || rpc.Code != notInProject {
			t.Fatalf("%s in another project: %v, want notInProject", method, err)
		}
		for _, fine := range []map[string]any{
			{"ref": ref, "project": made.ID},
			{"ref": ref},
			{"ref": "agents:artifact:agent-loops#plan", "project": "p-other"},
		} {
			ask, _ := json.Marshal(fine)
			if err := m.artifactInProject(method, ask); err != nil {
				t.Fatalf("%s %v: %v", method, fine, err)
			}
		}
	}
	// A write is not a record read: artifacts/put is not checked here.
	ask, _ := json.Marshal(map[string]any{"ref": ref, "project": "p-other"})
	if err := m.artifactInProject("artifacts/put", ask); err != nil {
		t.Fatal(err)
	}
}
