package agentsd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Sessions run only on machines in development or test (#7968, #10659): a move to staging
// stops the turn and refuses a new start, also after a restart with no uplink.
func TestSessionEnvironmentEnforcedAfterOfflineRestart(t *testing.T) {
	fakeRuntimes(t)
	root, folder := t.TempDir(), t.TempDir()
	d, c := start(t, root)
	request := startParams(folder, "claude", nil)
	// An older enrollment has no environment. It can still start a session.
	agent := startAgent(t, c, 1, folder, "wait for me")
	waitFor(t, "running in development", func() bool {
		return d.Store.Agent(agent).State == wire.AgentStateRunning
	})

	update, err := json.Marshal(wire.MachineHelloAnswer{Environment: new(wire.MachineEnvironmentStaging)})
	if err != nil {
		t.Fatal(err)
	}
	d.Told(wire.NotifyMachineEnvironment.Name, update)
	waitFor(t, "stopped in staging", func() bool {
		return !inFlight(d.Store.Agent(agent).State)
	})
	if e := c.callError(t, 2, "agents/start", request); e.Code != wire.FailureNotAllowed || !strings.Contains(e.Message, "staging") {
		t.Fatalf("%+v", e)
	}

	d.Shutdown()
	_, offline := start(t, root)
	if e := offline.callError(t, 1, "agents/start", request); e.Code != wire.FailureNotAllowed {
		t.Fatalf("after a restart: %+v", e)
	}
}
