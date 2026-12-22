package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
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

func (m *Methods) projectForgeMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	operation := projectForgeMethods[method]
	if operation == "" {
		return nil, notFound(method)
	}
	scope, err := require[projectForgeScope](params, "ProjectForgeScope")
	if err != nil {
		return nil, err
	}
	project, err := m.s.readEventProject(ctx, scope.Project)
	if err != nil {
		return nil, err
	}
	user := m.callerPerson(from)
	if project == nil || project.Owner != user || m.s.suspended(user) || project.Events == nil {
		return nil, fail(notPermitted, "The caller cannot use this project's GitHub connection.")
	}
	repository, err := m.s.projectForgeRepository(ctx, project, scope, operation)
	if err != nil {
		return nil, err
	}
	host, folder, err := m.projectForgeExecutor(ctx, project, repository)
	if err != nil {
		return nil, err
	}

	var request any = params
	isList := operation == wire.CallForgeIssues.Name || operation == wire.CallForgePulls.Name
	if isList {
		ask, err := require[wire.ForgeListRequest](params, "ForgeListRequest")
		if err != nil {
			return nil, err
		}
		ask.Folder = &folder
		request = ask
	}
	answer := m.router.DeliverKept(operation, request, from.Client, from.Kind, host, fanPatience)
	if answer == nil {
		if operation == wire.CallForgeComment.Name {
			return nil, fail(storeUnavailable, "The GitHub executor did not confirm whether it posted the comment.")
		}
		return nil, fail(storeUnavailable, "The project's GitHub executor did not answer.")
	}
	if len(answer.Error) != 0 {
		var refusal RPCError
		if json.Unmarshal(answer.Error, &refusal) == nil {
			return nil, &refusal
		}
		return nil, fail(storeUnavailable, "The project's GitHub executor refused the request.")
	}
	if isList {
		var list wire.ForgeList
		if json.Unmarshal(answer.Result, &list) != nil || !singleGitHubForgeList(list, repository) {
			return nil, fail(storeUnavailable, "The GitHub executor did not return a repository-scoped list.")
		}
	}
	return answer.Result, nil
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

func (m *Methods) projectForgeExecutor(ctx context.Context, project *records.Project, repo string) (string, string, error) {
	projectID := project.ID
	hosts, _, err := m.fanHostsIn(project.Owner, wire.CapForge1, &projectID)
	if err != nil {
		return "", "", err
	}
	slices.Sort(hosts)
	for _, host := range hosts {
		state, online := m.router.State(host)
		if !online || !state.online() {
			continue
		}
		folders, err := m.s.joinedEventFolders(ctx, host)
		if err != nil {
			return "", "", err
		}
		for _, folder := range folders {
			if folder.Project != projectID || folder.Origin == nil {
				continue
			}
			remote, ok := gitremote.ParseAddress(*folder.Origin)
			if ok && remote.Host == "github.com" && remote.Path == repo {
				return host, store.FolderPath(folder.Folder), nil
			}
		}
	}
	return "", "", fail(storeUnavailable, "There is no connected executor for the project's GitHub repository.")
}

func singleGitHubForgeList(list wire.ForgeList, repo string) bool {
	if !slices.Equal(list.Scopes, []string{"github:" + repo}) {
		return false
	}
	for _, item := range list.Items {
		ref, err := wire.ParseRef(item.Node.Ref)
		if err != nil || ref.Provider != "github" || !strings.EqualFold(ref.Topic, repo) {
			return false
		}
	}
	return true
}
