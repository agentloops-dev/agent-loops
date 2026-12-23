package agentsd

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgePlanFixture struct {
	Forge
	node     wire.LineageNode
	priority []string
	holds    []bool
}

func (f *projectForgePlanFixture) Name() string { return "forgejo" }

func (f *projectForgePlanFixture) Owns(node wire.LineageNode) (forgeRef, bool) {
	return forgeRef{Node: node}, true
}

func (f *projectForgePlanFixture) Item(context.Context, forgeRef, string) (wire.ForgeItemDetail, error) {
	return wire.ForgeItemDetail{Item: wire.ForgeItem{Node: f.node}}, nil
}

func (f *projectForgePlanFixture) SetPriority(_ context.Context, _ forgeRef, priority string) error {
	f.priority = append(f.priority, priority)
	return nil
}

func (f *projectForgePlanFixture) SetHold(_ context.Context, _ forgeRef, on bool) error {
	f.holds = append(f.holds, on)
	return nil
}

func TestProjectForgePriorityAndHoldRecheckTheGrantBeforeWriting(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	issue := wire.LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/repo#4"}
	foreign := wire.LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/other#4"}
	pull := wire.LineageNode{Kind: "pr", Ref: "forgejo:pr:owner/repo#5"}
	forge := &projectForgePlanFixture{node: issue}
	allow := func(context.Context) error { return nil }
	refused := errors.New("grant was revoked")
	priority := func(node wire.LineageNode, level string) *wire.ForgeProjectExecute {
		return &wire.ForgeProjectExecute{Repository: "owner/repo", Operation: wire.CallForgePriority.Name,
			Request: mustRaw(wire.ForgePriorityRequest{Node: node, Priority: &level})}
	}
	hold := &wire.ForgeProjectExecute{Repository: "owner/repo", Operation: wire.CallForgeHold.Name,
		Request: mustRaw(wire.ForgeHoldRequest{Node: issue, On: true})}

	if _, err := d.configuredProjectForgePlanField(t.Context(), forge, priority(issue, "high"), func(context.Context) error { return refused }); !errors.Is(err, refused) ||
		len(forge.priority) != 0 {
		t.Fatalf("set the priority after the grant was revoked: %v, %v", forge.priority, err)
	}
	if _, err := d.configuredProjectForgePlanField(t.Context(), forge, hold, func(context.Context) error { return refused }); !errors.Is(err, refused) ||
		len(forge.holds) != 0 {
		t.Fatalf("held an issue after the grant was revoked: %v, %v", forge.holds, err)
	}
	for name, call := range map[string]*wire.ForgeProjectExecute{
		"another repository": priority(foreign, "high"),
		"a pull request":     priority(pull, "high"),
		"an unknown level":   priority(issue, "urgent-now"),
	} {
		if _, err := d.configuredProjectForgePlanField(t.Context(), forge, call, allow); err == nil || len(forge.priority) != 0 {
			t.Fatalf("set the priority on %s: %v, %v", name, forge.priority, err)
		}
	}
	if _, err := d.configuredProjectForgePlanField(t.Context(), forge, priority(issue, "high"), allow); err != nil ||
		len(forge.priority) != 1 || forge.priority[0] != "high" {
		t.Fatalf("granted priority: %v, %v", forge.priority, err)
	}
	if _, err := d.configuredProjectForgePlanField(t.Context(), forge, hold, allow); err != nil || len(forge.holds) != 1 || !forge.holds[0] {
		t.Fatalf("granted hold: %v, %v", forge.holds, err)
	}
}
