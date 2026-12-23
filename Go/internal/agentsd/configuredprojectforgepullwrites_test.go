package agentsd

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectPullWriteFixture struct {
	projectForgeStatusFixture
	failedCheck bool
	draft       bool
	autoMerge   bool
}

func (f *projectPullWriteFixture) ItemPage(ctx context.Context, project string, number int, mr bool, before string) (gitlabmcp.ItemDetail, error) {
	item, err := f.projectForgeStatusFixture.ItemPage(ctx, project, number, mr, before)
	if f.failedCheck && len(item.CheckRuns) != 0 {
		item.CheckRuns[0].State = "failing"
	}
	item.Draft, item.AutoMerge = f.draft, f.autoMerge
	return item, err
}

func TestProjectForgeChangesPullRequestReadinessWithItsOwnGrant(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	client := &projectPullWriteFixture{}
	forge := gitlabForge{d: d, scoped: client, repository: "group/repo", folder: t.TempDir()}
	node := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/repo#12"}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeReady.Name,
		Request: mustRaw(wire.ForgeNodeRequest{Node: node})}
	allow := func(context.Context) error { return nil }
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err == nil || len(client.wrote) != 0 {
		t.Fatalf("marked a non-draft ready: %v, %v", client.wrote, err)
	}
	client.draft = true
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err != nil {
		t.Fatalf("mark the project draft ready: %v", err)
	}
	client.draft, client.autoMerge = false, true
	call.Operation = wire.CallForgeCancelAutoMerge.Name
	refused := errors.New("grant was revoked")
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, func(context.Context) error { return refused }); !errors.Is(err, refused) ||
		len(client.wrote) != 1 {
		t.Fatalf("cancelled auto-merge after grant revocation: %v, %v", client.wrote, err)
	}
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(client.wrote, []string{"ready group/repo 12", "auto-merge off group/repo 12"}) {
		t.Fatalf("updates on the project connection: %v, %v", client.wrote, err)
	}
}

func TestProjectForgeMergeAndRerunRecheckTheirGrant(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	client := &projectPullWriteFixture{}
	forge := gitlabForge{d: d, scoped: client, repository: "group/repo", folder: t.TempDir()}
	node := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/repo#12"}
	merge := wire.ForgeMergeRequest{Node: node, Sha: "old", Auto: new(true)}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeMerge.Name, Request: mustRaw(merge)}
	allow := func(context.Context) error { return nil }
	refused := errors.New("grant was revoked")
	revoke := func(context.Context) error { return refused }
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err == nil {
		t.Fatal("merged a stale pull request head")
	}
	merge.Sha = "head4"
	call.Request = mustRaw(merge)
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, revoke); !errors.Is(err, refused) || len(client.wrote) != 0 {
		t.Fatalf("merge after grant revocation: %v, %v", client.wrote, err)
	}
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err != nil {
		t.Fatalf("grant covers the current head: %v", err)
	}
	call.Operation = wire.CallForgeRerun.Name
	call.Request = mustRaw(wire.ForgeNodeRequest{Node: node})
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err == nil || len(client.wrote) != 1 {
		t.Fatalf("reran a passing check: %v, %v", client.wrote, err)
	}
	client.failedCheck = true
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, revoke); !errors.Is(err, refused) || len(client.wrote) != 1 {
		t.Fatalf("rerun after grant revocation: %v, %v", client.wrote, err)
	}
	if _, err := d.configuredProjectForgeRunPullAction(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(client.wrote, []string{"merge group/repo 12 head4 squash=false auto=true", "retry group/repo 99"}) {
		t.Fatalf("writes on the project connection: %v, %v", client.wrote, err)
	}
}
