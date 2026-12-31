package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/google/go-github/v92/github"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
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
	if !d.controlHas(wire.CapConnectorsGithubPlatform1) || projectOfFolder(folder) == "" {
		return nil
	}
	project, tools, _ := d.folderProject(folder)
	repo := d.folderRepo(folder)
	var use *projectMCPUse
	for i := range tools.Connectors {
		entry := &tools.Connectors[i]
		if entry.Name == "github" && entry.Definition.Kind == "github" && entry.Definition.Endpoint == repo.path {
			use = &projectMCPUse{project: project, name: entry.Name, kind: entry.Definition.Kind, digest: projectMCPDigest(project, entry), revision: entry.Revision}
			if entry.TopicId != nil {
				use.topic = *entry.TopicId
			}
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
		// No App connection here, or none that reaches the repository: reads still go to the
		// project leader (#10632). Writes keep needing this machine's own connection.
		target = projectGitHubToolTarget{project: project, repo: repo.path}
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "github", Version: "1"}, nil)
	d.addProjectGitHubReads(server, agent.ID, target, use)
	if target.installation == 0 {
		return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
			&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	}
	level, _ := agentsettings.ToolLevel(d.settingsPair(folder), "github", projectGitHubCommentTool, true)
	if level != wire.ConnectorToolLevelOff {
		d.addProjectGitHubComment(server, agent.ID, target, use)
	}
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (d *Daemon) addProjectGitHubComment(server *mcp.Server, id wire.UUID, target projectGitHubToolTarget, use *projectMCPUse) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        projectGitHubCommentTool,
		Description: "Post a comment on a pull request in " + target.repo + ".",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args projectGitHubComment) (*mcp.CallToolResult, any, error) {
		if !d.projectMCPAllowed(use) {
			return nil, nil, errors.New("this machine's approval for the project GitHub connector changed")
		}
		if err := d.postProjectGitHubComment(ctx, id, target, use, args); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Comment posted."}}}, nil, nil
	})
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
	_, installation, _, repository, err := d.appClient().PlatformGitHubRepository(ctx, &credential, repo.path)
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
	_, err := d.projectGitHubAccess(ctx, target, nil)
	return err
}

func (d *Daemon) projectGitHubAccess(ctx context.Context, target projectGitHubToolTarget, action *wire.ConnectorActionUse) (wire.ConnectorToolLevel, error) {
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsGithubPlatform1) {
		return wire.ConnectorToolLevelOff, errors.New("the project GitHub connection is unavailable")
	}
	raw, err := (*ask)(ctx, wire.CallConnectorsGithubPlatformAccess.Name, wire.GitHubPlatformAccess{
		ProjectId: target.project, Hook: target.hook, Repository: target.repository, Action: action,
	})
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	var answer wire.GitHubPlatformRoute
	if json.Unmarshal(raw, &answer) != nil || answer.TopicId == "" {
		return wire.ConnectorToolLevelOff, errors.New("the project GitHub route is unavailable")
	}
	if answer.Target != nil && *answer.Target != wire.GitHubConnectorTarget(target.installation, target.repository) {
		return wire.ConnectorToolLevelOff, errors.New("the project GitHub route refers to a different installation or repository")
	}
	if action == nil {
		return wire.ConnectorToolLevelAllow, nil
	}
	if answer.Target == nil || answer.Level == nil ||
		*answer.Level != wire.ConnectorToolLevelAllow && *answer.Level != wire.ConnectorToolLevelAsk {
		return wire.ConnectorToolLevelOff, errors.New("the project grant does not cover this GitHub action")
	}
	return *answer.Level, nil
}

func (d *Daemon) postProjectGitHubComment(ctx context.Context, id wire.UUID, target projectGitHubToolTarget, use *projectMCPUse, args projectGitHubComment) error {
	if args.Number <= 0 || strings.TrimSpace(args.Body) == "" || len(args.Body) > 65_536 {
		return errors.New("give a pull request number and a comment of 1 to 65,536 bytes")
	}
	agent := d.Store.Agent(id)
	if agent == nil || projectOfFolder(folderPath(agent)) != target.project {
		return errors.New("the session is outside this GitHub project")
	}
	action, err := projectGitHubCommentAction(agent, target.project, args.Number)
	if err != nil {
		return err
	}
	folder := folderPath(agent)
	level, err := d.projectGitHubActionLevel(ctx, folder, target, &action)
	if err != nil {
		return err
	}
	if level == wire.ConnectorToolLevelAsk {
		title := fmt.Sprintf("Post a comment on %s pull request %d with GitHub installation %d", target.repo, args.Number, target.installation)
		if !d.live(id).askConnectorCall(ctx, title, sdk.ToolKindEdit, args) {
			return errors.New("the GitHub comment was declined")
		}
	}
	if !d.projectMCPAllowed(use) {
		return errors.New("this machine's approval for the project GitHub connector changed")
	}
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := d.checkProjectGitHubCommentIdentity(id, target.project, args.Number, &action); err != nil {
		return err
	}
	credential, err := d.projectGitHubCredential()
	if err != nil || credential.URL != target.hook {
		return errors.New("the GitHub App connection changed")
	}
	client, err := d.appClient().PlatformGitHubClient(work, &credential, target.installation, target.repository, true)
	if err != nil {
		return err
	}
	owner, repo, _ := strings.Cut(target.repo, "/")
	if _, _, err := client.PullRequests.Get(work, owner, repo, args.Number); err != nil {
		return errors.New("GitHub could not read this project's pull request")
	}
	if err := d.checkProjectGitHubCommentIdentity(id, target.project, args.Number, &action); err != nil {
		return err
	}
	current, err := d.projectGitHubActionLevel(work, folder, target, &action)
	if err != nil {
		return err
	}
	if !d.projectMCPAllowed(use) || agentsettings.ConnectorToolLevelOrder(current) > agentsettings.ConnectorToolLevelOrder(level) {
		return errors.New("the project GitHub approval changed before the comment was posted")
	}
	if _, _, err := client.Issues.CreateComment(work, owner, repo, args.Number, github.IssueCommentRequest{Body: args.Body}); err != nil {
		return errors.New("GitHub did not confirm the comment")
	}
	return nil
}

func (d *Daemon) checkProjectGitHubCommentIdentity(id wire.UUID, project string, number int, approved *wire.ConnectorActionUse) error {
	agent := d.Store.Agent(id)
	if agent == nil || projectOfFolder(folderPath(agent)) != project {
		return errors.New("the session is outside this GitHub project")
	}
	current, err := projectGitHubCommentAction(agent, project, number)
	if err != nil {
		return err
	}
	if current.Kind != approved.Kind || deref(current.Run) != deref(approved.Run) {
		return errors.New("the session's GitHub caller identity changed")
	}
	return nil
}

func projectGitHubCommentAction(agent *wire.Agent, project string, number int) (wire.ConnectorActionUse, error) {
	action, err := projectConnectorActionIdentity(agent, project)
	action.Item = new("pr:" + strconv.Itoa(number))
	action.Operation = wire.ConnectorActionOperation{Name: wire.CallForgeComment.Name, Writes: true}
	return action, err
}

func (d *Daemon) projectGitHubActionLevel(ctx context.Context, folder string, target projectGitHubToolTarget, action *wire.ConnectorActionUse) (wire.ConnectorToolLevel, error) {
	rule := wire.GitHubActionToolName(action.Operation.Name)
	local, _ := agentsettings.ToolLevel(d.settingsPair(folder), "github", rule, action.Operation.Writes)
	if local == wire.ConnectorToolLevelOff {
		return local, errors.New("the local connector policy refuses this GitHub action")
	}
	level, err := d.projectGitHubAccess(ctx, target, action)
	if err == nil && agentsettings.ConnectorToolLevelOrder(local) > agentsettings.ConnectorToolLevelOrder(level) {
		return local, nil
	}
	return level, err
}
