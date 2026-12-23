package mcpevents

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// StructuredToolResult supplies the tool data and the same JSON for a client
// that reads only text.
func StructuredToolResult(data map[string]any) *mcp.CallToolResult {
	text, _ := json.Marshal(data)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}, StructuredContent: data}
}

// AddProviderTool reports a provider refusal as the tool's error result.
func AddProviderTool[In any](server *mcp.Server, tool *mcp.Tool, call func(context.Context, In) (*mcp.CallToolResult, error)) {
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		result, err := call(ctx, in)
		if err != nil {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}, IsError: true}, nil, nil //nolint:nilerr // the MCP tool result carries the provider error
		}
		return result, nil, nil
	})
}
