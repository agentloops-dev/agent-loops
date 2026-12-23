package agentsd

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectForgeReviewBindsTheHeadAndRechecksTheGrant(t *testing.T) {
	t.Parallel()
	d := &Daemon{}
	client := &fakeForgeForgejo{}
	forge := forgejoForge{d: d, scoped: client, repository: "group/repo", folder: t.TempDir()}
	node := wire.LineageNode{Kind: "pr", Ref: "forgejo:pr:group/repo#12"}
	request := wire.ForgeApproveRequest{Node: node, Sha: "old"}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeApprove.Name, Request: mustRaw(request)}
	allow := func(context.Context) error { return nil }
	if _, err := d.configuredProjectForgeReview(t.Context(), forge, &call, allow); err == nil {
		t.Fatal("approved a head that the pull request no longer has")
	}
	request.Sha = "abc123"
	call.Request = mustRaw(request)
	refused := errors.New("grant was revoked")
	if _, err := d.configuredProjectForgeReview(t.Context(), forge, &call, func(context.Context) error { return refused }); !errors.Is(err, refused) ||
		len(client.wrote) != 0 {
		t.Fatalf("review after revocation: %v, %v", client.wrote, err)
	}
	if _, err := d.configuredProjectForgeReview(t.Context(), forge, &call, allow); err != nil {
		t.Fatalf("approve the current head: %v", err)
	}
	call.Operation = wire.CallForgeRequestChanges.Name
	call.Request = mustRaw(wire.ForgeRequestChangesRequest{Node: node, Sha: request.Sha, Body: "Describe the test."})
	if _, err := d.configuredProjectForgeReview(t.Context(), forge, &call, allow); err != nil ||
		!slices.Equal(client.wrote, []string{"approve group/repo#12 abc123", "request-changes group/repo#12 abc123 Describe the test."}) {
		t.Fatalf("submit reviews at the current head: %v, %v", client.wrote, err)
	}
}
