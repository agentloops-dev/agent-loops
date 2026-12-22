package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session's role comes from its persona and lead target (#9857); sessions have no labels (#9848).
func TestRolesComeFromPersonaAndLeadTarget(t *testing.T) {
	t.Parallel()
	if !isLead(&wire.Agent{Persona: new(leadPersona)}) {
		t.Fatal("the Lead persona is not a lead")
	}
	if !isLead(&wire.Agent{LeadTarget: &wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: "o/r#1"}}) {
		t.Fatal("a lead target holder is not a lead")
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

	refs := forgeWorkRefs(&wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:github.com/o/r#7"}})
	if len(refs) == 0 {
		t.Skip("no work ref for the node")
	}
	s := wire.ForgeStart{Prompt: "Lead", WorksOn: refs}
	if r := leadRequest(autoRuntimeID, "/x", &s); r.Persona != nil || len(r.WorksOn) != len(refs) {
		t.Fatalf("%+v", r)
	}
}
