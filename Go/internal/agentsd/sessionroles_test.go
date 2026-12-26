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
}
