package agentsd

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgePlanReadFixture struct {
	Forge
	answer forgePlanAnswer
}

func (f *projectForgePlanReadFixture) Name() string { return "gitlab" }

func (f *projectForgePlanReadFixture) Owns(node wire.LineageNode) (forgeRef, bool) {
	return forgeRef{Node: node}, true
}

func (f *projectForgePlanReadFixture) Plan(context.Context, forgeRef) (forgePlanAnswer, error) {
	return f.answer, nil
}

func TestProjectForgePlanLeavesOutWhatIsOutsideTheRepository(t *testing.T) {
	t.Parallel()
	node := func(ref string) wire.LineageNode { return wire.LineageNode{Kind: "issue", Ref: ref} }
	epic, a, b, other := node("gitlab:issue:group/repo#1"), node("gitlab:issue:group/repo#2"), node("gitlab:issue:group/repo#3"), node("gitlab:issue:group/other#9")
	child := func(n wire.LineageNode, blockers ...wire.LineageNode) planChild {
		c := planChild{item: wire.ForgeItem{Node: n}}
		for _, blocker := range blockers {
			c.blockedBy = append(c.blockedBy, planRef{node: blocker, open: true})
		}
		return c
	}
	forge := &projectForgePlanReadFixture{answer: forgePlanAnswer{epic: wire.ForgeItem{Node: epic},
		children: []planChild{child(a), child(b, a, other), child(other)}}}
	call := func(n wire.LineageNode) *wire.ForgeProjectExecute {
		return &wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgePlan.Name,
			Request: mustRaw(wire.ForgePlanRequest{Node: n})}
	}
	plan, err := configuredProjectForgePlan(t.Context(), forge, call(epic))
	if err != nil || len(plan.Children) != 2 {
		t.Fatalf("plan children: %+v, %v", plan.Children, err)
	}
	for _, c := range plan.Children {
		for _, blocker := range append(c.BlockedBy, c.BlockedOutside...) {
			if blocker == other {
				t.Fatalf("the plan names an issue of another repository: %+v", c)
			}
		}
	}
	if plan.Children[1].Step != 2 {
		t.Fatalf("step of the blocked child: %d", plan.Children[1].Step)
	}
	if _, err := configuredProjectForgePlan(t.Context(), forge, call(other)); err == nil {
		t.Fatal("read the plan of an issue of another repository")
	}
	standing := true
	forge.answer.epic.Standing = &standing
	if _, err := configuredProjectForgePlan(t.Context(), forge, call(epic)); err == nil {
		t.Fatal("read a standing epic's plan through the project")
	}
}
