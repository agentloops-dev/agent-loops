package agentsd

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectGitHubListArgs struct {
	State  *string `json:"state,omitempty" jsonschema:"State to list: open, closed, or all"`
	Label  *string `json:"label,omitempty" jsonschema:"Only items with this label"`
	Limit  *int64  `json:"limit,omitempty" jsonschema:"Maximum number of items"`
	Cursor *string `json:"cursor,omitempty" jsonschema:"Cursor returned with the previous page"`
}

type projectGitHubItemArgs struct {
	Number int64   `json:"number" jsonschema:"Number of the item in this project's GitHub repository"`
	Cursor *string `json:"cursor,omitempty" jsonschema:"Cursor returned with the previous page of comments"`
}

type projectGitHubChecksArgs struct {
	Number int64 `json:"pullRequestNumber" jsonschema:"Number of the project's pull request"`
}

type projectGitHubReader struct {
	d      *Daemon
	id     wire.UUID
	target projectGitHubToolTarget
	use    *projectMCPUse
}

func (d *Daemon) addProjectGitHubReads(server *mcp.Server, id wire.UUID, target projectGitHubToolTarget, use *projectMCPUse) {
	reader := &projectGitHubReader{d: d, id: id, target: target, use: use}
	for _, list := range []struct{ operation, title string }{
		{wire.CallForgeIssues.Name, "List issues"},
		{wire.CallForgePulls.Name, "List pull requests"},
	} {
		mcpevents.AddProviderTool(server, projectGitHubReadTool(list.operation, list.title, target.repo),
			func(ctx context.Context, args projectGitHubListArgs) (*mcp.CallToolResult, error) {
				request := wire.ForgeListRequest{State: args.State, Label: args.Label, Limit: args.Limit, Cursor: args.Cursor}
				return reader.read(ctx, list.operation, list.title, request)
			})
	}
	for _, item := range []struct{ operation, title, kind string }{
		{wire.CallForgeIssue.Name, "Read an issue", "issue"},
		{wire.CallForgePull.Name, "Read a pull request", "pr"},
	} {
		mcpevents.AddProviderTool(server, projectGitHubReadTool(item.operation, item.title, target.repo),
			func(ctx context.Context, args projectGitHubItemArgs) (*mcp.CallToolResult, error) {
				if args.Number <= 0 {
					return nil, errors.New("give a positive GitHub item number")
				}
				ref := fmt.Sprintf("github:%s:%s#%d", item.kind, target.repo, args.Number)
				request := wire.ForgeItemRequest{Node: wire.LineageNode{Kind: item.kind, Ref: ref}, Cursor: args.Cursor}
				return reader.read(ctx, item.operation, item.title, request)
			})
	}
	const checksTitle = "Read pull request checks"
	mcpevents.AddProviderTool(server, projectGitHubReadTool(wire.CallForgeChecks.Name, checksTitle, target.repo),
		func(ctx context.Context, args projectGitHubChecksArgs) (*mcp.CallToolResult, error) {
			if args.Number <= 0 {
				return nil, errors.New("give a positive GitHub pull request number")
			}
			request := wire.ForgeChecksRequest{Source: "github:" + target.repo, Numbers: []int64{args.Number}}
			return reader.read(ctx, wire.CallForgeChecks.Name, checksTitle, request)
		})
}

func projectGitHubReadTool(operation, title, repository string) *mcp.Tool {
	return &mcp.Tool{Name: wire.GitHubActionToolName(operation), Title: title,
		Description: title + " in " + repository + ".", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}
}

func (r *projectGitHubReader) read(ctx context.Context, operation, title string, request any) (*mcp.CallToolResult, error) {
	call := wire.ForgeProjectExecute{Project: r.target.project, Repository: r.target.repo, Operation: operation, Request: mustRaw(request)}
	use, ok := wire.GitHubActionScope(operation, call.Request)
	if !ok || use.Operation.Writes {
		return nil, errors.New("give a supported GitHub read")
	}
	folder, err := r.setCaller(&use)
	if err != nil {
		return nil, err
	}
	level, err := r.d.projectGitHubActionLevel(ctx, folder, r.target, &use)
	if err != nil {
		return nil, err
	}
	if level == wire.ConnectorToolLevelAsk && !r.ask(ctx, title, request) {
		return nil, errors.New("the GitHub read was declined")
	}
	check := func(ctx context.Context) error {
		return r.checkRead(ctx, &use, level)
	}
	work, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := check(work); err != nil {
		return nil, err
	}
	result, err := r.d.runProjectForge(work, folder, r.target, &call, check)
	if err != nil {
		return nil, err
	}
	return mcpevents.StructuredToolResult(map[string]any{"untrusted": true, "source": "github", "data": result}), nil
}

func (r *projectGitHubReader) setCaller(action *wire.ConnectorActionUse) (string, error) {
	if !r.d.projectMCPAllowed(r.use) {
		return "", errors.New("this machine's project GitHub connector approval changed")
	}
	agent := r.d.Store.Agent(r.id)
	if agent == nil || projectOfFolder(folderPath(agent)) != r.target.project {
		return "", errors.New("the session is outside this GitHub project")
	}
	identity, err := projectConnectorActionIdentity(agent, r.target.project)
	if err != nil {
		return "", err
	}
	action.Kind, action.ID, action.Run = identity.Kind, identity.ID, identity.Run
	return folderPath(agent), nil
}

func (r *projectGitHubReader) checkRead(ctx context.Context, approved *wire.ConnectorActionUse, level wire.ConnectorToolLevel) error {
	current := *approved
	folder, err := r.setCaller(&current)
	if err != nil {
		return err
	}
	if current.Kind != approved.Kind || current.ID != approved.ID || deref(current.Run) != deref(approved.Run) {
		return errors.New("the session's GitHub caller identity changed")
	}
	enabled, err := r.d.projectGitHubActionLevel(ctx, folder, r.target, &current)
	if err != nil {
		return err
	}
	if policylayers.ConnectorToolLevelOrder(enabled) > policylayers.ConnectorToolLevelOrder(level) {
		return errors.New("the project GitHub approval changed before the read")
	}
	return nil
}

func (r *projectGitHubReader) ask(ctx context.Context, title string, args any) bool {
	title = fmt.Sprintf("%s in %s with GitHub installation %d", title, r.target.repo, r.target.installation)
	answer := r.d.live(r.id).Permission(ctx, sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{Title: &title, ToolCallId: sdk.ToolCallId(store.NewUUID()), RawInput: args, Kind: new(sdk.ToolKindRead)},
		Options: []sdk.PermissionOption{
			{OptionId: "allow", Name: "Allow once", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "deny", Name: "Decline", Kind: sdk.PermissionOptionKindRejectOnce},
		},
	})
	return answer == "allow"
}
