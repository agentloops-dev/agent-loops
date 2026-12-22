package agentsd

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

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
