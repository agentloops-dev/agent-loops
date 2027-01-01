package agentsd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session with machine or os is never refused for how many sessions there are (#10769).

// machineStarts answers machines/startSession, and sessions() for machines/projectSessions.
func machineStarts(d *Daemon, sessions func() []wire.ProjectSession) {
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		switch call.Method {
		case sessionOnMachine:
			return json.RawMessage(`"99999999-2222-3333-4444-555555555555"`), nil
		case projectSessionsMethod:
			if sessions != nil {
				return json.Marshal(wire.ProjectSessions{Sessions: sessions()})
			}
		}
		return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
	})
}

// Nothing limits how many sessions are not archived (#10769): with project admission on and
// an old total of 2, a start on another machine past it goes.
func TestAMachineStartIsNotRefusedForTheTotal(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 2},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	me := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(me)
		return a != nil && a.State == wire.AgentStateRunning
	})
	person := startAgent(t, c, 4, dir, "wait for me")
	waitFor(t, "the person's session running", func() bool {
		a := d.Store.Agent(person)
		return a != nil && a.State == wire.AgentStateRunning
	})
	machineStarts(d, nil)
	m := appClient(t, d, me)
	m.post("initialize", map[string]any{}, 1)
	on := map[string]any{"prompt": "Check the bug", "machine": "pc", "folder": "/home/me/app"}
	for i := range 2 {
		if text, isErr := m.tool(2+i, "start_session", on); isErr || !strings.HasPrefix(text, "Started “Check the bug” on pc") {
			t.Fatalf("start %d past the old total must go: %s", i+1, text)
		}
	}
}
