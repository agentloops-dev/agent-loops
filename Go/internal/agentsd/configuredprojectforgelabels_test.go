package agentsd

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgeLabelFixture struct {
	Forge
	node   wire.LineageNode
	writes int
}

func (f *projectForgeLabelFixture) Name() string { return "gitlab" }

func (f *projectForgeLabelFixture) Owns(node wire.LineageNode) (forgeRef, bool) {
	return forgeRef{Node: node}, true
}

func (f *projectForgeLabelFixture) Item(context.Context, forgeRef, string) (wire.ForgeItemDetail, error) {
	return wire.ForgeItemDetail{Item: wire.ForgeItem{Node: f.node}}, nil
}

func (f *projectForgeLabelFixture) Labels(context.Context, forgeRef) ([]wire.ForgeLabel, error) {
	return []wire.ForgeLabel{{Name: "ready"}}, nil
}

func (f *projectForgeLabelFixture) SetLabels(_ context.Context, _ forgeRef, add, remove []string) error {
	if len(add) != 1 || add[0] != "ready" || len(remove) != 0 {
		return errors.New("unexpected label change")
	}
	f.writes++
	return nil
}

func TestProjectForgeLabelsRecheckTheGrantBeforeWriting(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	ctx := t.Context()
	const repository = "group/repo"
	item := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/repo#12"}
	foreign := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/other#12"}
	forge := &projectForgeLabelFixture{node: item}
	allow := func(context.Context) error { return nil }
	call := wire.ForgeProjectExecute{Repository: repository, Operation: wire.CallForgeLabels.Name,
		Request: mustRaw(wire.ForgeNodeRequest{Node: foreign})}
	if _, err := d.configuredProjectForgeLabels(ctx, forge, &call, allow); err == nil {
		t.Fatal("read labels through another repository")
	}
	call.Request = mustRaw(wire.ForgeNodeRequest{Node: item})
	result, err := d.configuredProjectForgeLabels(ctx, forge, &call, allow)
	labels, ok := result.(wire.ForgeLabels)
	if err != nil || !ok || len(labels.Labels) != 1 || labels.Labels[0].Name != "ready" {
		t.Fatalf("read labels: %+v, %v", result, err)
	}
	call.Operation = wire.CallForgeLabel.Name
	call.Request = mustRaw(wire.ForgeLabelRequest{Node: item, Add: []string{" ready "}})
	refusal := errors.New("revoked")
	if _, err := d.configuredProjectForgeLabels(ctx, forge, &call, func(context.Context) error { return refusal }); !errors.Is(err, refusal) || forge.writes != 0 {
		t.Fatalf("label write after revocation: %d writes, %v", forge.writes, err)
	}
	if _, err := d.configuredProjectForgeLabels(ctx, forge, &call, allow); err != nil || forge.writes != 1 {
		t.Fatalf("granted label change: %d writes, %v", forge.writes, err)
	}
}
