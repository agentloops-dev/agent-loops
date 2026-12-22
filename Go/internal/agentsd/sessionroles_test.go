package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session's role comes from its persona (#9857); sessions have no labels (#9848).
func TestRolesComeFromPersona(t *testing.T) {
	t.Parallel()
	if !isLead(&wire.Agent{Persona: new(leadPersona)}) {
		t.Fatal("the Lead persona is not a lead")
	}
	lane := wire.Agent{AutopilotLane: new(true)}
	if !isAutopilotLane(&lane) {
		t.Fatal("Autopilot's lane is not a lane")
	}
	starter := wire.UUID("11111111-2222-3333-4444-555555555555")
	lane.StartedByAgent = &starter
	if isAutopilotLane(&lane) {
		t.Fatal("an agent's helper is an Autopilot lane")
	}
}
