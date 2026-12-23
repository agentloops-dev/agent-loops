package agentsd

import (
	"context"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgePullFixture struct{ fakeForgeGitLab }

func (f *projectForgePullFixture) MRDiff(ctx context.Context, project string, number int) (map[string]any, error) {
	f.note("diff %s %d", project, number)
	return f.fakeForgeGitLab.MRDiff(ctx, project, number)
}

func TestProjectForgeMCPBindsTheGitLabRepositoryAndResource(t *testing.T) {
	t.Parallel()
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addProjectForgeReads(server, "gitlab", "group/repo", func(_ context.Context, operation, _ string, args any) (*mcp.CallToolResult, error) {
		req, ok := args.(wire.ForgeItemRequest)
		if !ok || operation != wire.CallForgePull.Name || req.Node.Ref != "gitlab:mr:group/repo#12" || req.Node.Kind != "pr" {
			t.Errorf("wrong GitLab item: %s, %+v", operation, args)
		}
		return mcpevents.StructuredToolResult(map[string]any{"node": req.Node}), nil
	})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	_, err := server.Connect(t.Context(), serverTransport, nil)
	must(t, err)
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientTransport, nil)
	must(t, err)
	defer client.Close()
	params := &mcp.CallToolParams{Name: "pull_request_read", Arguments: map[string]any{"number": 12}}
	result, err := client.CallTool(t.Context(), params)
	if err != nil || result.IsError {
		t.Fatalf("read the registered GitLab merge request: %+v, %v", result, err)
	}
}

func TestProjectForgePullReadsUseTheRegisteredRepository(t *testing.T) {
	t.Parallel()
	client := &projectForgePullFixture{}
	forge := gitlabForge{d: &Daemon{}, scoped: client, repository: "group/repo", folder: t.TempDir()}
	node := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/other#12"}
	call := wire.ForgeProjectExecute{Repository: "group/repo", Operation: wire.CallForgeDiff.Name, Request: mustRaw(wire.ForgeNodeRequest{Node: node})}
	if _, err := configuredProjectForgeReadPull(t.Context(), forge, &call); err == nil || len(client.wrote) != 0 {
		t.Fatalf("read the diff of a foreign repository: %v, %v", client.wrote, err)
	}
	node.Ref = "gitlab:mr:group/repo#12"
	call.Request = mustRaw(wire.ForgeNodeRequest{Node: node})
	result, err := configuredProjectForgeReadPull(t.Context(), forge, &call)
	diff, ok := result.(wire.ForgeDiff)
	if err != nil || !ok || diff.Files == nil || !slices.Equal(client.wrote, []string{"diff group/repo 12"}) {
		t.Fatalf("project diff: %+v, %v, %v", result, client.wrote, err)
	}
	call.Operation = wire.CallForgeLog.Name
	call.Request = mustRaw(wire.ForgeLogRequest{Node: node, Check: new("check: test")})
	result, err = configuredProjectForgeReadPull(t.Context(), forge, &call)
	log, ok := result.(wire.ForgeLog)
	if err != nil || !ok || log.Text != "boom" ||
		!slices.Equal(client.wrote, []string{"diff group/repo 12", "log group/repo 99 test"}) {
		t.Fatalf("project log: %+v, %v, %v", result, client.wrote, err)
	}
}

func TestProjectForgeMCPOffersPriorityAndHoldOnlyWhereWorkWritesThem(t *testing.T) {
	t.Parallel()
	for provider, want := range map[string]bool{"gitlab": true, "forgejo": true, "bitbucket": true, "github": false, "azuredevops": false, "jira": false} {
		server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
		if wire.ConfiguredProjectPlanFieldForge(provider) {
			(&configuredForgeTools{daemon: &Daemon{}}).addPlanFieldTools(server, provider, "owner/repo")
		}
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		_, err := server.Connect(t.Context(), serverTransport, nil)
		must(t, err)
		client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientTransport, nil)
		must(t, err)
		var names []string
		for tool, err := range client.Tools(t.Context(), nil) {
			must(t, err)
			names = append(names, tool.Name)
		}
		if got := slices.Contains(names, "set_priority") && slices.Contains(names, "set_hold"); got != want {
			t.Errorf("%s offers priority and hold = %v, want %v (%v)", provider, got, want, names)
		}
		if want {
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "set_priority",
				Arguments: map[string]any{"number": 4, "priority": "urgent-now"}})
			if err == nil && !result.IsError {
				t.Errorf("%s accepted an unknown priority level", provider)
			}
		}
		must(t, client.Close())
	}
}
