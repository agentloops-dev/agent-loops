package agentsd

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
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

type projectForgeStatusFixture struct{ fakeForgeGitLab }

func (f *projectForgeStatusFixture) ItemPage(ctx context.Context, project string, number int, mr bool, before string) (gitlabmcp.ItemDetail, error) {
	item, err := f.fakeForgeGitLab.ItemPage(ctx, project, number, mr, before)
	item.State = "open"
	return item, err
}

func TestProjectForgeStatusRechecksTheGrantForTheVerifiedItem(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	client := &projectForgeStatusFixture{}
	forge := gitlabForge{d: d, scoped: client, folder: t.TempDir(), repository: "group/repo"}
	item := wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:group/repo#12"}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeClose.Name,
		Request: mustRaw(wire.ForgeCloseRequest{Node: item})}
	refusal := errors.New("revoked")
	allow := func(context.Context) error { return nil }
	if _, err := d.configuredProjectForgeClose(t.Context(), forge, &call, func(context.Context) error { return refusal }); !errors.Is(err, refusal) || len(client.wrote) != 0 {
		t.Fatalf("status change did not stop at the grant check: %v", err)
	}
	call.Repository = "group/other"
	if _, err := d.configuredProjectForgeClose(t.Context(), forge, &call, allow); err == nil || len(client.wrote) != 0 {
		t.Fatal("changed the status of an item from another repository")
	}
	call.Repository = "group/repo"
	if _, err := d.configuredProjectForgeClose(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(client.wrote, []string{"state group/repo 12 mr=false closed=true"}) {
		t.Fatalf("granted status change: %v, %v", client.wrote, err)
	}
}

func TestProjectForgeUsesRegisteredJiraForLabelsAndStatus(t *testing.T) {
	t.Parallel()
	d, _, defaultClient, folder := jiraDaemon(t)
	projectClient := &fakeForgeJira{}
	forge := jiraForge{d: d, folder: folder, scoped: projectClient}
	item := wire.LineageNode{Kind: "issue", Ref: "jira:issue:proj#PROJ-12"}
	allow := func(context.Context) error { return nil }
	call := wire.ForgeProjectExecute{Repository: "proj", Operation: wire.CallForgeLabels.Name,
		Request: mustRaw(wire.ForgeNodeRequest{Node: item})}
	if _, err := d.configuredProjectForgeLabels(t.Context(), forge, &call, allow); err != nil {
		t.Fatalf("read labels with the project credential: %v", err)
	}
	call.Operation = wire.CallForgeLabel.Name
	call.Request = mustRaw(wire.ForgeLabelRequest{Node: item, Add: []string{"billing"}})
	if _, err := d.configuredProjectForgeLabels(t.Context(), forge, &call, allow); err != nil {
		t.Fatalf("change labels with the project credential: %v", err)
	}
	call.Operation = wire.CallForgeClose.Name
	call.Request = mustRaw(wire.ForgeCloseRequest{Node: item, Transition: new("99")})
	if _, err := d.configuredProjectForgeClose(t.Context(), forge, &call, allow); err == nil {
		t.Fatal("accepted a transition that the item did not offer")
	}
	call.Request = mustRaw(wire.ForgeCloseRequest{Node: item, Transition: new("21")})
	if _, err := d.configuredProjectForgeClose(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(projectClient.wrote, []string{"labels PROJ-12 +billing -", "transition PROJ-12 21"}) {
		t.Fatalf("writes with the project credential: %v, %v", projectClient.wrote, err)
	}
	if _, writes := defaultClient.asked(); len(writes) != 0 {
		t.Fatalf("the machine's default Jira connection received writes: %v", writes)
	}
}

func TestProjectForgeAssignmentRechecksTheGrantBeforeWriting(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	client := &fakeForgeGitLab{}
	forge := gitlabForge{d: d, scoped: client, repository: "group/repo", folder: t.TempDir()}
	node := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/repo#12"}
	request := wire.ForgeAssignRequest{Node: node, Add: []string{" @kim ", "Kim"}, Remove: []string{"jules"}}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeAssign.Name, Request: mustRaw(request)}
	allow := func(context.Context) error { return nil }
	refused := errors.New("grant was revoked")
	if _, err := d.configuredProjectForgeAssign(t.Context(), forge, &call, func(context.Context) error { return refused }); !errors.Is(err, refused) ||
		len(client.wrote) != 0 {
		t.Fatalf("changed assignees after grant revocation: %v, %v", client.wrote, err)
	}
	call.Repository = "group/other"
	if _, err := d.configuredProjectForgeAssign(t.Context(), forge, &call, allow); err == nil || len(client.wrote) != 0 {
		t.Fatalf("changed assignees in a foreign repository: %v, %v", client.wrote, err)
	}
	call.Repository = "group/repo"
	if _, err := d.configuredProjectForgeAssign(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(client.wrote, []string{"assignees group/repo 12 mr=true +kim -jules"}) {
		t.Fatalf("assignment on the project connection: %v, %v", client.wrote, err)
	}
}
