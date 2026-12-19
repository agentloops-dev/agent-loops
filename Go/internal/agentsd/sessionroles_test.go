package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session's role comes from its persona and lead target, not from a label (#9857).
func TestRolesComeFromPersonaAndLeadTarget(t *testing.T) {
	t.Parallel()
	labelled := wire.Agent{Labels: []wire.SessionLabel{{Value: "lead"}, {Value: "lane", Owner: wire.SessionLabelOwnerAgent}}}
	if isLead(&labelled) || isAutopilotLane(&labelled) {
		t.Fatal("a role label made a role")
	}
	if !isLead(&wire.Agent{Persona: new(leadPersona)}) {
		t.Fatal("the Lead persona is not a lead")
	}
	if !isLead(&wire.Agent{LeadTarget: &wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: "o/r#1"}}) {
		t.Fatal("a lead target holder is not a lead")
	}
	lane := wire.Agent{Persona: new(autopilotLanePersona)}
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
	for _, r := range []wire.StartRequest{{Persona: new(leadPersona), WorksOn: refs}, {Labels: []string{"Lead"}, WorksOn: refs}} {
		if _, ok := leadStartTarget(&r); !ok {
			t.Fatalf("%+v is not a lead start", r)
		}
	}
	if _, ok := leadStartTarget(&wire.StartRequest{Persona: new(autopilotLanePersona), WorksOn: refs}); ok {
		t.Fatal("a lane start is a lead start")
	}
	s := wire.ForgeStart{Prompt: "Lead", Labels: []string{"#7", "lead"}, WorksOn: refs}
	if r := leadRequest(autoRuntimeID, "/x", &s); deref(r.Persona) != leadPersona || len(r.Labels) != 2 {
		t.Fatalf("%+v", r)
	}
}
