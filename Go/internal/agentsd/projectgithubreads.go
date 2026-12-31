package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgeListArgs struct {
	State  *string `json:"state,omitempty" jsonschema:"State to list: open, closed, or all"`
	Label  *string `json:"label,omitempty" jsonschema:"Only items with this label"`
	Limit  *int64  `json:"limit,omitempty" jsonschema:"Maximum number of items"`
	Cursor *string `json:"cursor,omitempty" jsonschema:"Cursor returned with the previous page"`
}

type projectForgeItemArgs struct {
	Number int64   `json:"number" jsonschema:"Number of the item in this project's repository"`
	Cursor *string `json:"cursor,omitempty" jsonschema:"Cursor returned with the previous page of comments"`
}

type projectForgeKeyArgs struct {
	Key    string  `json:"key" jsonschema:"Issue key from the project's issue tracker"`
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
	addProjectForgeReads(server, "github", target.repo, reader.read)
	const checksTitle = "Read pull request checks"
	mcpevents.AddProviderTool(server, projectForgeReadTool(wire.CallForgeChecks.Name, checksTitle, target.repo),
		func(ctx context.Context, args projectGitHubChecksArgs) (*mcp.CallToolResult, error) {
			if args.Number <= 0 {
				return nil, errors.New("give a positive GitHub pull request number")
			}
			request := wire.ForgeChecksRequest{Source: "github:" + target.repo, Numbers: []int64{args.Number}}
			return reader.read(ctx, wire.CallForgeChecks.Name, checksTitle, request)
		})
}

func addProjectForgeReads(server *mcp.Server, provider, repository string,
	read func(context.Context, string, string, any) (*mcp.CallToolResult, error)) {
	for _, list := range []struct{ operation, title string }{
		{wire.CallForgeIssues.Name, "List issues"},
		{wire.CallForgePulls.Name, "List pull requests"},
	} {
		if !offersProjectForgeKind(provider, list.operation == wire.CallForgePulls.Name) {
			continue
		}
		mcpevents.AddProviderTool(server, projectForgeReadTool(list.operation, list.title, repository),
			func(ctx context.Context, args projectForgeListArgs) (*mcp.CallToolResult, error) {
				request := wire.ForgeListRequest{State: args.State, Label: args.Label, Limit: args.Limit, Cursor: args.Cursor}
				return read(ctx, list.operation, list.title, request)
			})
	}
	for _, item := range []struct{ operation, title, kind string }{
		{wire.CallForgeIssue.Name, "Read an issue", "issue"},
		{wire.CallForgePull.Name, "Read a pull request", "pr"},
	} {
		if !offersProjectForgeKind(provider, item.kind == "pr") {
			continue
		}
		if provider == "linear" || provider == "jira" {
			mcpevents.AddProviderTool(server, projectForgeReadTool(item.operation, item.title, repository),
				func(ctx context.Context, args projectForgeKeyArgs) (*mcp.CallToolResult, error) {
					node := projectForgeToolNode(provider, repository, item.kind, args.Key)
					return read(ctx, item.operation, item.title, wire.ForgeItemRequest{Node: node, Cursor: args.Cursor})
				})
			continue
		}
		mcpevents.AddProviderTool(server, projectForgeReadTool(item.operation, item.title, repository),
			func(ctx context.Context, args projectForgeItemArgs) (*mcp.CallToolResult, error) {
				if args.Number <= 0 {
					return nil, errors.New("give a positive item number")
				}
				node := projectForgeToolNode(provider, repository, item.kind, strconv.FormatInt(args.Number, 10))
				request := wire.ForgeItemRequest{Node: node, Cursor: args.Cursor}
				return read(ctx, item.operation, item.title, request)
			})
	}
}

func offersProjectForgeKind(provider string, pull bool) bool {
	if pull {
		return !wire.ProjectIssueTracker(provider)
	}
	return provider != "azuredevops"
}

func projectForgeToolNode(provider, repository, kind, id string) wire.LineageNode {
	resource := kind
	if provider == "gitlab" && kind == "pr" {
		resource = "mr"
	}
	return wire.LineageNode{Kind: kind, Ref: wire.Ref{Provider: provider, Topic: repository, Type: resource, ID: id}.String()}
}

func projectForgeReadTool(operation, title, repository string) *mcp.Tool {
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
	if result, done, err := r.readOnLeader(ctx, operation, folder, &use, request); done {
		return result, err
	}
	if r.target.installation == 0 {
		return nil, errors.New("this machine has no GitHub App connection for this repository, so only the project leader can read it")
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
	if agentsettings.ConnectorToolLevelOrder(enabled) > agentsettings.ConnectorToolLevelOrder(level) {
		return errors.New("the project GitHub approval changed before the read")
	}
	return nil
}

func (r *projectGitHubReader) ask(ctx context.Context, title string, args any) bool {
	title = fmt.Sprintf("%s in %s with GitHub installation %d", title, r.target.repo, r.target.installation)
	return r.d.live(r.id).askConnectorCall(ctx, title, sdk.ToolKindRead, args)
}

// readOnLeader answers a read at the Allow level through the project's leader (#10632): on the
// leader it reads with its own GitHub App connection, from any other machine it goes through
// projects/leaderRead, and a leader without the connection says so. done is false for a read
// that is not at the Allow level, which keeps its local path (an Ask waits for this machine's
// person). No machine reads with another's credential.
func (r *projectGitHubReader) readOnLeader(ctx context.Context, operation, folder string, use *wire.ConnectorActionUse, request any) (*mcp.CallToolResult, bool, error) {
	local, _ := agentsettings.ToolLevel(r.d.settingsPair(folder), "github", wire.GitHubActionToolName(operation), false)
	if local == wire.ConnectorToolLevelOff {
		return nil, true, errors.New("the local connector policy refuses this GitHub action")
	}
	check := wire.ConnectorActionCheck{Project: r.target.project, Connector: r.use.name, Revision: r.use.revision,
		Action: *use, Containers: []string{r.target.repo}}
	level, err := r.d.projectActionLevel(ctx, &check)
	if err != nil {
		return nil, true, err
	}
	if level != wire.ConnectorToolLevelAllow || local != wire.ConnectorToolLevelAllow {
		return nil, false, nil
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: r.use.topic.Organisation(), ProjectId: r.target.project}
	out, err := r.d.PlatformRead(ctx, scope, &check, mustRaw(request))
	if err != nil {
		return nil, true, fmt.Errorf("the project's GitHub could not be read: %w", err)
	}
	if out.Status != wire.UserConnectorStatusOk {
		return nil, true, errors.New("the project's GitHub is unavailable on its leader: " + out.Message)
	}
	var data any
	if err := json.Unmarshal(out.Result, &data); err != nil {
		return nil, true, errors.New("the project leader's GitHub answer did not read")
	}
	return mcpevents.StructuredToolResult(map[string]any{"untrusted": true, "source": "github", "data": data}), true, nil
}
