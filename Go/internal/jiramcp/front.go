package jiramcp

import (
	"context"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The front, as the linear server's (Go/internal/linearmcp/front.go): MCP's stdio transport,
// one JSON-RPC message a line. It answers events/list and events/poll itself, and hands every
// other message (initialize, ping, the empty lists) to a go-sdk server with no tools, and that
// server's messages back as they come. MCP's SDKs have no events (a working-group draft), so
// the front also adds the `events` capability and the events' words to its answer to
// initialize. Its tools and page are AddViews' (views.go); Atlassian's own MCP server changes issues.

// Instructions are the server's words.
const Instructions = "The Jira site's issues, read with the person's Atlassian connection (Connect Jira), or with " +
	"JIRA_URL and an API token (JIRA_EMAIL and JIRA_API_TOKEN on Jira Cloud, a personal access token in JIRA_API_TOKEN " +
	"on Jira Data Center): show_issues lists the open ones, with a " +
	"page that has Start Agent, and the events issue.opened, issue.labelled, issue.commented and issue.assigned. " +
	"Atlassian's own MCP server (mcp.atlassian.com) changes issues."

// NewServer is the server behind the front: it answers initialize and ping. AddViews puts show_issues and its page on it.
func NewServer(version string) *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: "jira-mcp", Title: "Jira events", Version: version}, nil)
}

// NewFront configures the shared stdio front for this provider.
func NewFront(version string, events *Events, upstream *mcp.Server) *mcpevents.Front {
	references := mcpevents.ProjectReferences{Source: events, List: eventsList, Scope: "project", Provider: "jira"}
	if endpoint, ok := events.Jira.(*RealJira); ok && endpoint.Auth != nil {
		references.Target = func(context.Context) (string, error) { return endpoint.Auth().Site, nil }
	}
	front := mcpevents.Front{Events: events, List: eventsList, Upstream: upstream,
		BetaList: references.Describe, BetaPoll: references.Poll,
		Name: "jira-mcp", Title: "Jira", Version: version, Instructions: Instructions}
	return &front
}
