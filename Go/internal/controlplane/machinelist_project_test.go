package controlplane

import (
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A project's window lists only its own machines (#9461): two projects, each with a folder on
// one of two machines; machines/list with a project gives each window its machine alone.
func TestMachineListKeepsTheProjectsMachines(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	shopBox, docsBox := p.host("SHOP-BOX"), p.host("DOCS-BOX")
	_, window := p.client("Window")
	var shop, docs wire.Project
	must(t, json.Unmarshal(call(t, window, "", "projects/set", wire.ProjectSet{Name: "Shop"}), &shop))
	must(t, json.Unmarshal(call(t, window, "", "projects/set", wire.ProjectSet{Name: "Docs"}), &docs))
	for _, joined := range []struct {
		host    *fakeHost
		project string
	}{{shopBox, shop.ID}, {docsBox, docs.ID}} {
		params, _ := json.Marshal(wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Folder: "file:///work", Name: "work", Project: joined.project}}})
		if _, err := p.s.methods.HostSaid(joined.host.member.Host, "projects/joined", params); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(project string) []string {
		t.Helper()
		var page wire.MachineList
		must(t, json.Unmarshal(call(t, window, "", "machines/list", wire.MachineListQuery{Project: &project, Limit: new(int64(50))}), &page))
		ids := make([]string, 0, len(page.Machines))
		for _, m := range page.Machines {
			ids = append(ids, string(m.ID))
		}
		if page.Total != int64(len(ids)) {
			t.Fatalf("%s: total %d for %v", project, page.Total, ids)
		}
		return ids
	}
	if ids := listed(shop.ID); len(ids) != 1 || ids[0] != shopBox.member.Host {
		t.Fatalf("Shop's window lists %v", ids)
	}
	if ids := listed(docs.ID); len(ids) != 1 || ids[0] != docsBox.member.Host {
		t.Fatalf("Docs' window lists %v", ids)
	}
	if ids := listed("no-such-project"); len(ids) != 0 {
		t.Fatalf("a project with no folders lists %v", ids)
	}
	// With no project, both (and the plane's own machines).
	var all []wire.ControlMachine
	must(t, json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &all))
	seen := map[string]bool{}
	for _, m := range all {
		seen[string(m.ID)] = true
	}
	if !seen[shopBox.member.Host] || !seen[docsBox.member.Host] {
		t.Fatalf("with no project: %v", seen)
	}
}
