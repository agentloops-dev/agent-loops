package agentsd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestTheControlPlanesCopiesAreBounded(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	u, err := json.Marshal(wire.MachineUser{User: "b1", Kind: "person", Name: "b", Labels: []string{strings.Repeat("x", hostUserMostBytes)}})
	must(t, err)
	d.toldHostUser(u)
	var kept wire.MachineUser
	b, err := os.ReadFile(d.hostUserPath())
	must(t, err)
	must(t, json.Unmarshal(b, &kept))
	if kept.User != "b1" || kept.Kind != "person" || len(kept.Labels) != 0 {
		t.Fatalf("kept %+v", kept)
	}
	d.heardProjects(wire.MachineProjects{Projects: []wire.ProjectTools{{ID: "p", Name: strings.Repeat("x", projectToolsMostBytes)}}})
	if fileExists(d.projectToolsPath()) {
		t.Fatal("project-tools.json is over its largest")
	}
}
