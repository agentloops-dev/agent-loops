package agentsd

import (
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestSessionEnvironmentEnforcedAfterOfflineRestart(t *testing.T) {
	fakeRuntimes(t)
	root, folder, keys := t.TempDir(), t.TempDir(), newControlKeys(t)
	d, c := joined(t, root, keys)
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
	refused(t, c.callError(t, 2, "agents/start", request), "sessionEnvironment", "sessionEnvironments")

	d.Told(wire.NotifyMachinePolicy.Name, keys.signed(t, 1, map[string]any{
		"sessionEnvironments": []string{"development", "staging"},
	}))
	c.call(t, 3, "agents/start", request)

	// Restart without an uplink. The cached environment and last signed policy both apply.
	d.Told(wire.NotifyMachinePolicy.Name, keys.signed(t, 2, map[string]any{
		"sessionEnvironments": []string{"development"},
	}))
	d.Shutdown()
	_, offline := joined(t, root, keys)
	refused(t, offline.callError(t, 1, "agents/start", request), "policy", "sessionEnvironments")
}
