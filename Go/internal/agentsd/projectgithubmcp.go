package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/google/go-github/v92/github"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	projectGitHubMCPPath     = "/mcp/project-github"
	projectGitHubCommentTool = "add_issue_comment"
)

type projectGitHubToolTarget struct {
	project, repo, hook      string
	installation, repository int64
}

type projectGitHubComment struct {
	Number int    `json:"pullRequestNumber" jsonschema:"Number of the pull request in this project's GitHub repository"`
	Body   string `json:"body" jsonschema:"Comment to post on the pull request"`
}

func (d *Daemon) projectGitHubMCP(agent *wire.Agent) http.Handler {
	folder := folderPath(agent)
	level, _ := policylayers.ToolLevel(d.toolLevelLayers(folder), "github", projectGitHubCommentTool, true)
	if level == wire.ConnectorToolLevelOff {
		return nil
	}
	if !d.controlHas(wire.CapConnectorsGithubPlatform1) || projectOfFolder(folder) == "" {
		return nil
	}
	project, tools, _ := d.folderProject(folder)
	repo := d.folderRepo(folder)
	var use *projectMCPUse
	for i := range tools.Connectors {
		entry := &tools.Connectors[i]
		if entry.Name == "github" && entry.Definition.Kind == "github" && entry.Definition.Endpoint == repo.path {
			use = &projectMCPUse{project: project, name: entry.Name, digest: projectMCPDigest(project, entry)}
			break
		}
	}
	if use == nil || !d.projectMCPAllowed(use) {
		return nil
	}
	ctx, cancel := context.WithTimeout(d.ctx, reportPatience)
	defer cancel()
	target, err := d.projectGitHubToolTarget(ctx, folder)
	if err != nil {
		return nil
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "github", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        projectGitHubCommentTool,
		Description: "Post a comment on a pull request in " + target.repo + ".",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args projectGitHubComment) (*mcp.CallToolResult, any, error) {
		if !d.projectMCPAllowed(use) {
			return nil, nil, errors.New("this machine's approval for the project GitHub connector changed")
		}
		if err := d.postProjectGitHubComment(ctx, agent.ID, target, use, args); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Comment posted."}}}, nil, nil
	})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (d *Daemon) serveProjectGitHubMCP(w http.ResponseWriter, r *http.Request) {
	token := bearer(r.Header.Get("Authorization"))
	d.appMu.Lock()
	grant := d.appTokens[token]
	d.appMu.Unlock()
	if grant == nil || grant.projectGitHub == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, appBodyLimit)
	grant.projectGitHub.ServeHTTP(w, r)
}

func (d *Daemon) projectGitHubToolTarget(ctx context.Context, folder string) (projectGitHubToolTarget, error) {
	var target projectGitHubToolTarget
	repo := d.folderRepo(folder)
	project := projectOfFolder(folder)
	if repo.forge != "github" || repo.path == "" || project == "" {
		return target, errors.New("the folder has no GitHub project repository")
	}
	credential, err := d.projectGitHubCredential()
	if err != nil {
		return target, err
	}
	_, installation, _, repository, err := d.botClient().PlatformGitHubRepository(ctx, &credential, repo.path)
	if err != nil {
		return target, err
	}
	target = projectGitHubToolTarget{project: project, repo: repo.path, hook: credential.URL, installation: installation, repository: repository}
	return target, d.checkProjectGitHubToolTarget(ctx, target)
}

func (d *Daemon) projectGitHubCredential() (connections.Connection, error) {
	store, err := d.connectionStore()
	if err != nil {
		return connections.Connection{}, err
	}
	credential, found, err := store.Get(connections.GitHubPlatform)
	if err != nil {
		return credential, err
	}
	if !found {
		return credential, errors.New("this machine has no GitHub App connection")
	}
	return credential, nil
}

func (d *Daemon) checkProjectGitHubToolTarget(ctx context.Context, target projectGitHubToolTarget) error {
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsGithubPlatform1) {
		return errors.New("the project GitHub connection is unavailable")
	}
	raw, err := (*ask)(ctx, wire.CallConnectorsGithubPlatformAccess.Name, wire.GitHubPlatformAccess{
		ProjectId: target.project, Hook: target.hook, Repository: target.repository,
	})
	if err != nil {
		return err
	}
	var answer wire.GitHubPlatformRoute
	if json.Unmarshal(raw, &answer) != nil || answer.TopicId == "" {
		return errors.New("the project GitHub route is unavailable")
	}
	if answer.Target != nil && *answer.Target != wire.GitHubConnectorTarget(target.installation, target.repository) {
		return errors.New("the project GitHub route refers to a different installation or repository")
	}
	return nil
}

func (d *Daemon) postProjectGitHubComment(ctx context.Context, id wire.UUID, target projectGitHubToolTarget, use *projectMCPUse, args projectGitHubComment) error {
	if args.Number <= 0 || strings.TrimSpace(args.Body) == "" || len(args.Body) > 65_536 {
		return errors.New("give a pull request number and a comment of 1 to 65,536 bytes")
	}
	agent := d.Store.Agent(id)
	if agent == nil || projectOfFolder(folderPath(agent)) != target.project {
		return errors.New("the session is outside this GitHub project")
	}
	folder := folderPath(agent)
	level, _ := policylayers.ToolLevel(d.toolLevelLayers(folder), "github", projectGitHubCommentTool, true)
	if level == wire.ConnectorToolLevelOff {
		return errors.New("GitHub comments are off for this project")
	}
	if level == wire.ConnectorToolLevelAsk {
		title := fmt.Sprintf("Post a comment on %s pull request %d", target.repo, args.Number)
		answer := d.live(id).Permission(ctx, sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{Title: &title, ToolCallId: sdk.ToolCallId(store.NewUUID()), RawInput: args, Kind: new(sdk.ToolKindEdit)},
			Options: []sdk.PermissionOption{
				{OptionId: "allow", Name: "Post comment", Kind: sdk.PermissionOptionKindAllowOnce},
				{OptionId: "deny", Name: "Decline", Kind: sdk.PermissionOptionKindRejectOnce},
			},
		})
		if answer != "allow" {
			return errors.New("the GitHub comment was declined")
		}
	}
	if !d.projectMCPAllowed(use) {
		return errors.New("this machine's approval for the project GitHub connector changed")
	}
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := d.checkProjectGitHubToolTarget(work, target); err != nil {
		return err
	}
	credential, err := d.projectGitHubCredential()
	if err != nil || credential.URL != target.hook {
		return errors.New("the GitHub App connection changed")
	}
	client, err := d.botClient().PlatformGitHubClient(work, &credential, target.installation, target.repository, true)
	if err != nil {
		return err
	}
	owner, repo, _ := strings.Cut(target.repo, "/")
	if _, _, err := client.PullRequests.Get(work, owner, repo, args.Number); err != nil {
		return errors.New("GitHub could not read this project's pull request")
	}
	if err := d.checkProjectGitHubToolTarget(work, target); err != nil {
		return err
	}
	current, _ := policylayers.ToolLevel(d.toolLevelLayers(folder), "github", projectGitHubCommentTool, true)
	if !d.projectMCPAllowed(use) || current == wire.ConnectorToolLevelOff ||
		policylayers.ConnectorToolLevelOrder(current) > policylayers.ConnectorToolLevelOrder(level) {
		return errors.New("the project GitHub approval changed before the comment was posted")
	}
	if _, _, err := client.Issues.CreateComment(work, owner, repo, args.Number, github.IssueCommentRequest{Body: args.Body}); err != nil {
		return errors.New("GitHub did not confirm the comment")
	}
	return nil
}
