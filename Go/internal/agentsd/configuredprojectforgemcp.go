package agentsd

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const configuredProjectForgeMCPPath = "/mcp/project-forge/"

type configuredForgeTools struct {
	daemon     *Daemon
	agent      wire.UUID
	use        projectMCPUse
	definition wire.ProjectConnectorDefinition
}

type projectForgeCommentArgs struct {
	Number      int64  `json:"number,omitempty" jsonschema:"Number of the issue or pull request in the project repository"`
	Key         string `json:"key,omitempty" jsonschema:"Issue key for Linear or Jira"`
	PullRequest bool   `json:"pullRequest,omitempty" jsonschema:"True for a pull request or merge request"`
	Body        string `json:"body" jsonschema:"Comment to post"`
}

type projectForgeLabelArgs struct {
	Number      int64    `json:"number,omitempty" jsonschema:"Number of the issue or pull request"`
	Key         string   `json:"key,omitempty" jsonschema:"Issue key for Linear or Jira"`
	PullRequest bool     `json:"pullRequest,omitempty" jsonschema:"True for a pull request or merge request"`
	Add         []string `json:"add,omitempty" jsonschema:"Labels to add when changing labels"`
	Remove      []string `json:"remove,omitempty" jsonschema:"Labels to remove when changing labels"`
}

type projectForgeStatusArgs struct {
	Number      int64   `json:"number,omitempty" jsonschema:"Number of the issue or pull request"`
	Key         string  `json:"key,omitempty" jsonschema:"Issue key for Linear or Jira"`
	PullRequest bool    `json:"pullRequest,omitempty" jsonschema:"True for a pull request or merge request"`
	Reopen      *bool   `json:"reopen,omitempty" jsonschema:"True to reopen the item"`
	Transition  *string `json:"transition,omitempty" jsonschema:"Status transition ID from the item detail"`
}

func (d *Daemon) configuredProjectForgeMCP(agent *wire.Agent) map[string]http.Handler {
	project, tools, _ := d.folderProject(folderPath(agent))
	handlers := map[string]http.Handler{}
	for i := range tools.Connectors {
		entry := &tools.Connectors[i]
		if !wire.ConfiguredProjectForge(entry.Definition.Kind) || entry.TopicId == nil {
			continue
		}
		use := projectMCPUse{project: project, name: entry.Name, kind: entry.Definition.Kind, revision: entry.Revision,
			digest: projectMCPDigest(project, entry), credential: entry.Definition.UserSecret}
		if d.projectMCPAllowed(&use) {
			tools := &configuredForgeTools{daemon: d, agent: agent.ID, use: use, definition: entry.Definition}
			handlers[entry.Name] = tools.handler()
		}
	}
	return handlers
}

func (f *configuredForgeTools) handler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: f.use.name, Version: "1"}, nil)
	provider := f.definition.Kind
	repository := wire.ConfiguredProjectForgeContainer(provider, f.definition.Endpoint)
	addProjectForgeReads(server, provider, repository, f.call)
	f.addLabelTools(server, provider, repository)
	f.addStatusTool(server, provider, repository)
	f.addReviewTools(server, provider, repository)
	f.addPullReadTools(server, provider, repository)
	f.addPullWriteTools(server, provider, repository)
	if wire.ConfiguredProjectAssignmentForge(provider) {
		f.addAssignmentTool(server, provider, repository)
	}
	if wire.ConfiguredProjectPlanFieldForge(provider) {
		f.addPlanFieldTools(server, provider, repository)
	}
	if wire.ConfiguredProjectReleaseForge(provider) {
		f.addReleaseTools(server, provider, repository)
	}
	const title = "Post a comment"
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(wire.CallForgeComment.Name), Title: title,
		Description: "Post a comment in " + repository + "."},
		func(ctx context.Context, args projectForgeCommentArgs) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, args.Key, args.PullRequest)
			if err != nil {
				return nil, err
			}
			return f.call(ctx, wire.CallForgeComment.Name, title, wire.ForgeCommentRequest{Node: node, Body: args.Body})
		})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (f *configuredForgeTools) addPullWriteTools(server *mcp.Server, provider, repository string) {
	if wire.ConfiguredProjectForgeRunsPullAction(provider, wire.CallForgeMerge.Name) {
		const title = "Merge a pull request"
		operation := wire.CallForgeMerge.Name
		mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(operation), Title: title,
			Description: "Merge the current head of a pull request in " + repository + ", or request auto-merge where available."},
			func(ctx context.Context, args struct {
				Number int64                  `json:"number" jsonschema:"Pull request number"`
				Sha    string                 `json:"sha" jsonschema:"Head commit from the pull request detail"`
				Method *wire.ForgeMergeMethod `json:"method,omitempty" jsonschema:"A merge method the pull request detail offers"`
				Auto   *bool                  `json:"auto,omitempty" jsonschema:"True to request auto-merge after checks pass"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, operation, title, wire.ForgeMergeRequest{Node: node, Sha: args.Sha, Method: args.Method, Auto: args.Auto})
			})
	}
	for _, action := range []struct{ operation, title string }{
		{wire.CallForgeRerun.Name, "Rerun failed checks"},
		{wire.CallForgeReady.Name, "Mark a pull request ready"},
		{wire.CallForgeCancelAutoMerge.Name, "Cancel auto-merge"},
	} {
		if !wire.ConfiguredProjectForgeRunsPullAction(provider, action.operation) {
			continue
		}
		mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(action.operation), Title: action.title,
			Description: action.title + " for a pull request in " + repository + "."},
			func(ctx context.Context, args struct {
				Number int64 `json:"number" jsonschema:"Pull request number"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, action.operation, action.title, wire.ForgeNodeRequest{Node: node})
			})
	}
}

func (f *configuredForgeTools) addPullReadTools(server *mcp.Server, provider, repository string) {
	if wire.ConfiguredProjectForgeReadsPullDetails(provider, wire.CallForgeDiff.Name) {
		const title = "Read a pull request diff"
		operation := wire.CallForgeDiff.Name
		mcpevents.AddProviderTool(server, projectForgeReadTool(operation, title, repository),
			func(ctx context.Context, args struct {
				Number int64 `json:"number" jsonschema:"Pull request number"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, operation, title, wire.ForgeNodeRequest{Node: node})
			})
	}
	if wire.ConfiguredProjectForgeReadsPullDetails(provider, wire.CallForgeLog.Name) {
		const title = "Read failed check logs"
		operation := wire.CallForgeLog.Name
		mcpevents.AddProviderTool(server, projectForgeReadTool(operation, title, repository),
			func(ctx context.Context, args struct {
				Number int64   `json:"number" jsonschema:"Pull request number"`
				Check  *string `json:"check,omitempty" jsonschema:"Name of a failed check on this pull request"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, operation, title, wire.ForgeLogRequest{Node: node, Check: args.Check})
			})
	}
}

func (f *configuredForgeTools) addAssignmentTool(server *mcp.Server, provider, repository string) {
	const title = "Change assignees"
	operation := wire.CallForgeAssign.Name
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(operation), Title: title,
		Description: "Add or remove assignees on an issue or pull request in " + repository + "."},
		func(ctx context.Context, args struct {
			Number      int64    `json:"number" jsonschema:"Number of the issue or pull request"`
			PullRequest bool     `json:"pullRequest,omitempty" jsonschema:"True for a pull request or merge request"`
			Add         []string `json:"add,omitempty" jsonschema:"Logins to assign to the item"`
			Remove      []string `json:"remove,omitempty" jsonschema:"Logins to take off the item"`
		}) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, "", args.PullRequest)
			if err != nil {
				return nil, err
			}
			return f.call(ctx, operation, title, wire.ForgeAssignRequest{Node: node, Add: args.Add, Remove: args.Remove})
		})
}

// addPlanFieldTools offers set_priority and set_hold, the same grants Work uses, on forges that keep them as labels.
func (f *configuredForgeTools) addPlanFieldTools(server *mcp.Server, provider, repository string) {
	const priorityTitle = "Set an issue's priority"
	priority := wire.CallForgePriority.Name
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(priority), Title: priorityTitle,
		Description: "Set or clear the priority of an issue in " + repository + ". Levels: " + strings.Join(planPriorities, ", ") + "."},
		func(ctx context.Context, args struct {
			Number   int64   `json:"number" jsonschema:"Issue number"`
			Priority *string `json:"priority,omitempty" jsonschema:"Priority level; leave out to clear it"`
		}) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, "", false)
			if err != nil {
				return nil, err
			}
			if level := deref(args.Priority); level != "" && !slices.Contains(planPriorities, level) {
				return nil, errors.New("give one of the priority levels: " + strings.Join(planPriorities, ", "))
			}
			return f.call(ctx, priority, priorityTitle, wire.ForgePriorityRequest{Node: node, Priority: args.Priority})
		})
	const holdTitle = "Put an issue on hold"
	hold := wire.CallForgeHold.Name
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(hold), Title: holdTitle,
		Description: "Put an issue in " + repository + " on hold, or take it off hold."},
		func(ctx context.Context, args struct {
			Number int64 `json:"number" jsonschema:"Issue number"`
			On     bool  `json:"on" jsonschema:"True to put the issue on hold, false to take it off"`
		}) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, "", false)
			if err != nil {
				return nil, err
			}
			return f.call(ctx, hold, holdTitle, wire.ForgeHoldRequest{Node: node, On: args.On})
		})
}

func (f *configuredForgeTools) addReviewTools(server *mcp.Server, provider, repository string) {
	const approve = "Approve a pull request"
	if wire.ConfiguredProjectReviewForge(provider, wire.CallForgeApprove.Name) {
		mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(wire.CallForgeApprove.Name), Title: approve,
			Description: "Approve the current head of a pull request in " + repository + "."},
			func(ctx context.Context, args struct {
				Number int64  `json:"number" jsonschema:"Pull request number"`
				Sha    string `json:"sha" jsonschema:"Head commit from the pull request detail"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, wire.CallForgeApprove.Name, approve, wire.ForgeApproveRequest{Node: node, Sha: args.Sha})
			})
	}
	const changes = "Request changes on a pull request"
	if wire.ConfiguredProjectReviewForge(provider, wire.CallForgeRequestChanges.Name) {
		mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(wire.CallForgeRequestChanges.Name), Title: changes,
			Description: "Request changes on the current head of a pull request in " + repository + "."},
			func(ctx context.Context, args struct {
				Number int64  `json:"number" jsonschema:"Pull request number"`
				Sha    string `json:"sha" jsonschema:"Head commit from the pull request detail"`
				Body   string `json:"body" jsonschema:"Review text"`
			}) (*mcp.CallToolResult, error) {
				node, err := configuredForgeToolTarget(provider, repository, args.Number, "", true)
				if err != nil {
					return nil, err
				}
				return f.call(ctx, wire.CallForgeRequestChanges.Name, changes, wire.ForgeRequestChangesRequest{Node: node, Sha: args.Sha, Body: args.Body})
			})
	}
}

func (f *configuredForgeTools) addStatusTool(server *mcp.Server, provider, repository string) {
	const title = "Change an item's status"
	operation := wire.CallForgeClose.Name
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: wire.GitHubActionToolName(operation), Title: title,
		Description: "Close or reopen an item in " + repository + ", or use a status transition from the item detail."},
		func(ctx context.Context, args projectForgeStatusArgs) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, args.Key, args.PullRequest)
			if err != nil {
				return nil, err
			}
			return f.call(ctx, operation, title, wire.ForgeCloseRequest{Node: node, Reopen: args.Reopen, Transition: args.Transition})
		})
}

func (f *configuredForgeTools) addReleaseTools(server *mcp.Server, provider, repository string) {
	const listTitle = "List releases"
	mcpevents.AddProviderTool(server, projectForgeReadTool(wire.CallForgeReleases.Name, listTitle, repository),
		func(ctx context.Context, args struct {
			Limit *int64 `json:"limit,omitempty" jsonschema:"Maximum releases to return, from 1 to 100"`
		}) (*mcp.CallToolResult, error) {
			return f.call(ctx, wire.CallForgeReleases.Name, listTitle, wire.ForgeReleasesRequest{Limit: args.Limit})
		})
	const detailTitle = "Read a release"
	mcpevents.AddProviderTool(server, projectForgeReadTool(wire.CallForgeRelease.Name, detailTitle, repository),
		func(ctx context.Context, args struct {
			Tag string `json:"tag" jsonschema:"Tag of the release in this repository"`
		}) (*mcp.CallToolResult, error) {
			if args.Tag == "" {
				return nil, errors.New("give a release tag from the project repository")
			}
			node := projectForgeToolNode(provider, repository, "release", args.Tag)
			return f.call(ctx, wire.CallForgeRelease.Name, detailTitle, wire.ForgeReleaseRequest{Node: node})
		})
}

func (f *configuredForgeTools) addLabelTools(server *mcp.Server, provider, repository string) {
	for _, action := range []struct{ operation, title string }{
		{wire.CallForgeLabels.Name, "List available labels"},
		{wire.CallForgeLabel.Name, "Change labels"},
	} {
		tool := &mcp.Tool{Name: wire.GitHubActionToolName(action.operation), Title: action.title, Description: action.title + " on an item in " + repository + "."}
		if action.operation == wire.CallForgeLabels.Name {
			tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
		}
		mcpevents.AddProviderTool(server, tool, func(ctx context.Context, args projectForgeLabelArgs) (*mcp.CallToolResult, error) {
			node, err := configuredForgeToolTarget(provider, repository, args.Number, args.Key, args.PullRequest)
			if err != nil {
				return nil, err
			}
			if action.operation == wire.CallForgeLabels.Name && len(args.Add)+len(args.Remove) != 0 {
				return nil, errors.New("use the label change tool to add or remove labels")
			}
			return f.call(ctx, action.operation, action.title, wire.ForgeLabelRequest{Node: node, Add: args.Add, Remove: args.Remove})
		})
	}
}

func configuredForgeToolTarget(provider, repository string, number int64, key string, pull bool) (wire.LineageNode, error) {
	kind, id := "issue", strings.TrimSpace(key)
	if provider != "linear" && provider != "jira" {
		if number <= 0 {
			return wire.LineageNode{}, errors.New("give a positive item number")
		}
		id = strconv.FormatInt(number, 10)
	}
	if pull || provider == "azuredevops" {
		kind = "pr"
	}
	return projectForgeToolNode(provider, repository, kind, id), nil
}

func (f *configuredForgeTools) call(ctx context.Context, operation, title string, args any) (*mcp.CallToolResult, error) {
	const denied = "the project grant does not cover this forge action"
	call := wire.ForgeProjectExecute{Project: f.use.project, Repository: wire.ConfiguredProjectForgeContainer(f.definition.Kind, f.definition.Endpoint),
		Operation: operation, Request: mustRaw(args)}
	action, ok := wire.ProjectForgeActionScope(f.definition.Kind, operation, call.Request)
	if !ok {
		return nil, errors.New(denied)
	}
	folder, caller, err := f.caller()
	if err != nil {
		return nil, err
	}
	action.Kind, action.ID, action.Run = caller.Kind, caller.ID, caller.Run
	request := wire.ConnectorActionCheck{Project: f.use.project, Connector: f.use.name, Revision: f.use.revision,
		Action: action, Containers: []string{call.Repository}}
	toolName := wire.GitHubActionToolName(operation)
	level, err := f.daemon.projectToolLevel(ctx, folder, toolName, &request)
	if err != nil {
		return nil, err
	}
	account := f.definition.Kind
	if site := deref(f.definition.Server); site != "" {
		account = site
	}
	tool := projectToolCall{Name: title + " on " + account, Arguments: call.Request}
	if level == wire.ConnectorToolLevelAsk && !f.daemon.askProjectTool(ctx, f.agent, &f.use, &tool, &request) {
		return nil, errors.New("the project forge action was declined")
	}
	check := func(ctx context.Context) error { return f.recheck(ctx, toolName, &request, level) }
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := check(ctx); err != nil {
		return nil, err
	}
	result, err := f.daemon.runConfiguredProjectForge(ctx, folder, &f.definition, &call, check)
	if err != nil {
		return nil, err
	}
	return mcpevents.StructuredToolResult(map[string]any{"source": f.definition.Kind, "untrusted": true, "data": result}), nil
}

func (f *configuredForgeTools) caller() (string, wire.ConnectorActionUse, error) {
	agent := f.daemon.Store.Agent(f.agent)
	if agent == nil || projectOfFolder(folderPath(agent)) != f.use.project || !f.daemon.projectMCPAllowed(&f.use) {
		return "", wire.ConnectorActionUse{}, errors.New("the session or local project forge approval changed")
	}
	caller, err := projectConnectorActionIdentity(agent, f.use.project)
	return folderPath(agent), caller, err
}

func (f *configuredForgeTools) recheck(ctx context.Context, tool string, request *wire.ConnectorActionCheck, previous wire.ConnectorToolLevel) error {
	folder, caller, err := f.caller()
	if err != nil || caller.ID != request.Action.ID || caller.Kind != request.Action.Kind || deref(caller.Run) != deref(request.Action.Run) {
		return errors.New("the project forge caller changed")
	}
	level, err := f.daemon.projectToolLevel(ctx, folder, tool, request)
	if err != nil || agentsettings.ConnectorToolLevelOrder(level) > agentsettings.ConnectorToolLevelOrder(previous) {
		return errors.New("the project forge grant changed before execution")
	}
	return nil
}

func (d *Daemon) serveConfiguredProjectForgeMCP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, configuredProjectForgeMCPPath)
	d.appMu.Lock()
	grant := d.appTokens[bearer(r.Header.Get("Authorization"))]
	d.appMu.Unlock()
	if grant == nil || grant.configuredForges[name] == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, appBodyLimit)
	grant.configuredForges[name].ServeHTTP(w, r)
}
