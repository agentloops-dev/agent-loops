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
	u, err := json.Marshal(wire.MachineUser{User: "b1", Kind: "bot", Name: "b", Labels: []string{"do-1"}, Bots: []string{strings.Repeat("x", hostUserMostBytes)}})
	must(t, err)
	d.toldHostUser(u)
	var kept wire.MachineUser
	b, err := os.ReadFile(d.hostUserPath())
	must(t, err)
	must(t, json.Unmarshal(b, &kept))
	if kept.User != "b1" || kept.Kind != "bot" || len(kept.Labels) != 1 || kept.Bots != nil {
		t.Fatalf("kept %+v", kept)
	}
	d.heardProjects(wire.MachineProjects{Projects: []wire.ProjectTools{{ID: "p", Name: strings.Repeat("x", projectToolsMostBytes)}}})
	if fileExists(d.projectToolsPath()) {
		t.Fatal("project-tools.json is over its largest")
	}
}
