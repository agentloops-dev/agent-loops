package agentsd

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgePlanWriteFixture struct {
	Forge
	node     wire.LineageNode
	plan     bool
	children []forgeChild
	links    []string
}

func (f *projectForgePlanWriteFixture) Name() string { return "forgejo" }

func (f *projectForgePlanWriteFixture) Caps() forgeCaps {
	return forgeCaps{Plan: f.plan, AddChild: f.plan, BlockedBy: f.plan}
}

func (f *projectForgePlanWriteFixture) Owns(node wire.LineageNode) (forgeRef, bool) {
	return forgeRef{Node: node}, true
}

func (f *projectForgePlanWriteFixture) Item(context.Context, forgeRef, string) (wire.ForgeItemDetail, error) {
	return wire.ForgeItemDetail{Item: wire.ForgeItem{Node: f.node, Labels: []wire.ForgeLabel{{Name: "feature:events"}}}}, nil
}

func (f *projectForgePlanWriteFixture) AddChild(_ context.Context, _ forgeRef, c forgeChild) (wire.ForgeDone, error) {
	f.children = append(f.children, c)
	return wire.ForgeDone{}, nil
}

func (f *projectForgePlanWriteFixture) SetBlockedBy(_ context.Context, _, b forgeRef, blocked bool) error {
	f.links = append(f.links, b.Node.Ref)
	if !blocked {
		f.links[len(f.links)-1] = "-" + b.Node.Ref
	}
	return nil
}

func TestProjectForgeAddChildAndBlockedByRecheckTheGrantBeforeWriting(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	issue := wire.LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/repo#4"}
	other := wire.LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/repo#5"}
	foreign := wire.LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/other#5"}
	forge := &projectForgePlanWriteFixture{node: issue, plan: true}
	allow := func(context.Context) error { return nil }
	refused := errors.New("grant was revoked")
	title := "New child"
	level := "task"
	addChild := func(r wire.ForgeAddChildRequest) *wire.ForgeProjectExecute {
		r.Node = issue
		return &wire.ForgeProjectExecute{Repository: "owner/repo", Operation: wire.CallForgeAddChild.Name, Request: mustRaw(r)}
	}
	blockedBy := func(r wire.ForgeBlockedByRequest) *wire.ForgeProjectExecute {
		r.Node = issue
		return &wire.ForgeProjectExecute{Repository: "owner/repo", Operation: wire.CallForgeBlockedBy.Name, Request: mustRaw(r)}
	}
	grant := addChild(wire.ForgeAddChildRequest{Title: &title, Level: &level})
	if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge, grant, func(context.Context) error { return refused }); !errors.Is(err, refused) || len(forge.children) != 0 {
		t.Fatalf("added a child after the grant was revoked: %v, %v", forge.children, err)
	}
	if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge, blockedBy(wire.ForgeBlockedByRequest{Add: []wire.LineageNode{other}}),
		func(context.Context) error { return refused }); !errors.Is(err, refused) || len(forge.links) != 0 {
		t.Fatalf("linked a blocker after the grant was revoked: %v, %v", forge.links, err)
	}
	foreignIssue, url, none := "owner/other#9", "https://example.com/owner/repo/issues/9", ""
	for name, call := range map[string]*wire.ForgeProjectExecute{
		"another repository's child": addChild(wire.ForgeAddChildRequest{Issue: &foreignIssue}),
		"a child by URL":             addChild(wire.ForgeAddChildRequest{Issue: &url}),
		"no title and no issue":      addChild(wire.ForgeAddChildRequest{Title: &none}),
		"another repository's block": blockedBy(wire.ForgeBlockedByRequest{Add: []wire.LineageNode{foreign}}),
		"itself as a blocker":        blockedBy(wire.ForgeBlockedByRequest{Add: []wire.LineageNode{issue}}),
		"no blockers":                blockedBy(wire.ForgeBlockedByRequest{}),
	} {
		if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge, call, allow); err == nil || len(forge.children) != 0 || len(forge.links) != 0 {
			t.Fatalf("wrote %s: %v, %v, %v", name, forge.children, forge.links, err)
		}
	}
	if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge, grant, allow); err != nil || len(forge.children) != 1 ||
		len(forge.children[0].Labels) != 2 || forge.children[0].Labels[1] != "feature:events" {
		t.Fatalf("granted child: %+v, %v", forge.children, err)
	}
	if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge,
		blockedBy(wire.ForgeBlockedByRequest{Add: []wire.LineageNode{other}, Remove: []wire.LineageNode{other}}), allow); err != nil ||
		len(forge.links) != 2 || forge.links[0] != other.Ref || forge.links[1] != "-"+other.Ref {
		t.Fatalf("granted blockers: %v, %v", forge.links, err)
	}
	forge.plan = false
	forge.children, forge.links = nil, nil
	if _, err := d.configuredProjectForgePlanWrite(t.Context(), forge, grant, allow); err == nil || len(forge.children) != 0 {
		t.Fatalf("a forge with no plan writes added a child: %v, %v", forge.children, err)
	}
}
