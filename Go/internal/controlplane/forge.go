package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var projectForgeMethods = map[string]string{
	"forge/projectChecks":  "forge/checks",
	"forge/projectComment": "forge/comment",
	"forge/projectIssue":   "forge/issue",
	"forge/projectIssues":  "forge/issues",
	"forge/projectPull":    "forge/pull",
	"forge/projectPulls":   "forge/pulls",
}

type projectForgeScope struct {
	Project string           `json:"project"`
	Node    wire.LineageNode `json:"node"`
	Source  string           `json:"source"`
}

type projectForgeResponse struct {
	host string
	raw  json.RawMessage
}

func (m *Methods) projectForgeMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	answer, err := m.callProjectForge(ctx, method, params, from)
	if err != nil {
		return nil, err
	}
	if method == "forge/projectIssue" || method == "forge/projectPull" {
		item, err := require[wire.ForgeItemDetail](answer.raw, "ForgeItemDetail")
		if err != nil {
			return nil, fail(storeUnavailable, "The project GitHub executor did not return the item.")
		}
		item.Executor = new(wire.MachineRef(answer.host))
		return item, nil
	}
	return answer.raw, nil
}

func (m *Methods) callProjectForge(ctx context.Context, method string, params json.RawMessage, from Caller) (projectForgeResponse, error) {
	var result projectForgeResponse
	operation := projectForgeMethods[method]
	if operation == "" {
		return result, notFound(method)
	}
	scope, err := require[projectForgeScope](params, "ProjectForgeScope")
	if err != nil {
		return result, err
	}
	project, err := m.s.readEventProject(ctx, scope.Project)
	if err != nil {
		return result, err
	}
	user := m.callerPerson(from)
	if project == nil || project.Owner != user || m.s.suspended(user) {
		return result, fail(notPermitted, "The caller cannot use this project's GitHub connection.")
	}
	if !projectHasGitHubRoute(project) {
		return result, notFound(method)
	}
	repository, err := m.s.projectForgeRepository(ctx, project, scope, operation)
	if err != nil {
		return result, err
	}
	host, err := m.projectForgeExecutor(ctx, project, repository)
	if err != nil {
		return result, err
	}

	answer := m.router.Ask(host, wire.CallForgeExecuteProject.Name, wire.ForgeProjectExecute{
		Project: scope.Project, Repository: repository, Operation: operation, Request: params,
	}, fanPatience)
	if answer == nil {
		if operation == wire.CallForgeComment.Name {
			return result, fail(storeUnavailable, "The GitHub executor did not confirm whether it posted the comment.")
		}
		return result, fail(storeUnavailable, "The project's GitHub executor did not answer.")
	}
	if len(answer.Error) != 0 {
		var refusal RPCError
		if json.Unmarshal(answer.Error, &refusal) == nil && refusal.Code != methodNotFound {
			return result, &refusal
		}
		return result, fail(storeUnavailable, "The project's GitHub executor refused the request.")
	}
	if operation == wire.CallForgeIssues.Name || operation == wire.CallForgePulls.Name {
		var list wire.ForgeList
		if json.Unmarshal(answer.Result, &list) != nil || !singleGitHubForgeList(&list, repository) {
			return result, fail(storeUnavailable, "The GitHub executor did not return a repository-scoped list.")
		}
	}
	return projectForgeResponse{host: host, raw: answer.Result}, nil
}

func projectHasGitHubRoute(project *records.Project) bool {
	if project.Events == nil {
		return false
	}
	for _, route := range project.Events.Routes {
		if strings.HasPrefix(route.Connection, "github:") {
			return true
		}
	}
	return false
}

func (s *Service) projectForgeRepository(ctx context.Context, project *records.Project, scope projectForgeScope, operation string) (string, error) {
	var repo string
	switch operation {
	case wire.CallForgeChecks.Name:
		repo, _ = strings.CutPrefix(scope.Source, "github:")
	case wire.CallForgeIssue.Name, wire.CallForgePull.Name, wire.CallForgeComment.Name:
		ref, err := wire.ParseRef(scope.Node.Ref)
		if err == nil && ref.Provider == "github" {
			repo = strings.ToLower(ref.Topic)
		}
	default:
		var err error
		repo, err = defaultProjectForgeRepository(project)
		if err != nil {
			return "", err
		}
	}
	if repo == "" {
		return "", fail(invalidParams, "Give a GitHub repository registered to the project.")
	}
	for _, route := range project.Events.Routes {
		if route.Label != repo || !strings.HasPrefix(route.Connection, "github:") {
			continue
		}
		active, err := s.platformEventSourceActive(ctx, route)
		if err != nil {
			return "", err
		}
		if active {
			return repo, nil
		}
	}
	return "", fail(notPermitted, "The GitHub repository has no active project route.")
}

func defaultProjectForgeRepository(project *records.Project) (string, error) {
	var repo string
	if project.Repository != nil {
		remote, ok := gitremote.ParseAddress(project.Repository.URL)
		if ok && remote.Host == "github.com" {
			repo = remote.Path
		}
	}
	// A project with one approved GitHub repository may have no primary clone URL.
	if repo == "" {
		for _, route := range project.Events.Routes {
			if !route.Active || route.Label == "" || !strings.HasPrefix(route.Connection, "github:") {
				continue
			}
			if repo != "" && repo != route.Label {
				return "", fail(invalidParams, "Set the project's GitHub repository before listing its Work items.")
			}
			repo = route.Label
		}
	}
	return repo, nil
}

func (m *Methods) projectForgeExecutor(ctx context.Context, project *records.Project, repo string) (string, error) {
	projectID := project.ID
	hosts, _, err := m.fanHostsIn(project.Owner, wire.CapConnectorsGithubPlatform1, &projectID)
	if err != nil {
		return "", err
	}
	slices.Sort(hosts)
	var executors []string
	for _, route := range project.Events.Routes {
		if !route.Active || route.Label != repo || !strings.HasPrefix(route.Connection, "github:") {
			continue
		}
		installation, err := m.s.readGitHubPlatformInstallation(ctx, strings.TrimPrefix(route.Connection, "github:"))
		if err != nil {
			return "", err
		}
		if installation != nil && installation.Active && installation.Executor != "" {
			executors = append(executors, installation.Executor)
		}
	}
	for _, host := range hosts {
		state, online := m.router.State(host)
		if !online || !state.online() || !m.router.Holds(host) || !slices.Contains(executors, host) {
			continue
		}
		return host, nil
	}
	return "", fail(storeUnavailable, "There is no connected executor for the project's GitHub repository.")
}

func singleGitHubForgeList(list *wire.ForgeList, repo string) bool {
	if !slices.Equal(list.Scopes, []string{"github:" + repo}) {
		return false
	}
	for i := range list.Items {
		ref, err := wire.ParseRef(list.Items[i].Node.Ref)
		if err != nil || ref.Provider != "github" || !strings.EqualFold(ref.Topic, repo) {
			return false
		}
	}
	return true
}

func (m *Methods) listProjectForgeAll(ctx context.Context, request *wire.ForgeListAllRequest, from Caller) (wire.ForgeListAll, error) {
	var result wire.ForgeListAll
	if deref(request.Project) == "" {
		return result, fail(invalidParams, "Select a GitHub project before listing its Work items.")
	}
	var method string
	switch request.Kind {
	case forgeKindIssues:
		method = "forge/projectIssues"
	case forgeKindPulls:
		method = "forge/projectPulls"
	default:
		return result, fail(invalidParams, "Select issues or pull requests.")
	}
	ask := wire.ForgeListRequest{
		Project: request.Project, State: request.State, Board: request.Board, Label: request.Label, Assignee: request.Assignee,
		Sort: request.Sort, Limit: request.Limit, Fresh: request.Fresh,
	}
	var cursorHost string
	for _, page := range request.Pages {
		if page.Cursor == "" {
			continue
		}
		if ask.Cursor != nil && (*ask.Cursor != page.Cursor || cursorHost != string(page.Machine)) {
			return result, fail(invalidParams, "Refresh the project GitHub list before loading more.")
		}
		ask.Cursor = new(page.Cursor)
		cursorHost = string(page.Machine)
	}
	raw, err := json.Marshal(ask)
	if err != nil {
		return result, err
	}
	response, err := m.callProjectForge(ctx, method, raw, from)
	if err != nil {
		return result, err
	}
	if cursorHost != "" && response.host != cursorHost {
		return result, fail(storeUnavailable, "Refresh this list before loading more. The project GitHub executor changed.")
	}
	var list wire.ForgeList
	if err := json.Unmarshal(response.raw, &list); err != nil {
		return result, err
	}
	return wire.ForgeListAll{
		Lists:     []wire.MachineForgeList{{Machine: wire.MachineRef(response.host), MachineName: m.hostName(response.host), List: list}},
		Unreached: []wire.ProjectMachine{},
	}, nil
}
