package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var projectForgeMethods = map[string]string{
	"forge/projectAddChild":        "forge/add-child",
	"forge/projectBlockedBy":       "forge/blocked-by",
	"forge/projectApprove":         "forge/approve",
	"forge/projectAssign":          "forge/assign",
	"forge/projectCancelAutoMerge": "forge/cancel-auto-merge",
	"forge/projectChecks":          "forge/checks",
	"forge/projectClose":           "forge/close",
	"forge/projectComment":         "forge/comment",
	"forge/projectDiff":            "forge/diff",
	"forge/projectImage":           "forge/image",
	"forge/projectIssue":           "forge/issue",
	"forge/projectIssues":          "forge/issues",
	"forge/projectLabel":           "forge/label",
	"forge/projectLabels":          "forge/labels",
	"forge/projectLog":             "forge/log",
	"forge/projectHold":            "forge/hold",
	"forge/projectMerge":           "forge/merge",
	"forge/projectPlan":            "forge/plan",
	"forge/projectPriority":        "forge/priority",
	"forge/projectPull":            "forge/pull",
	"forge/projectPulls":           "forge/pulls",
	"forge/projectReady":           "forge/ready",
	"forge/projectRelease":         "forge/release",
	"forge/projectReleases":        "forge/releases",
	"forge/projectRequestChanges":  "forge/request-changes",
	"forge/projectRerun":           "forge/rerun",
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

type projectForgeDestination struct {
	target    wire.ConnectorActionTarget
	host      string
	route     records.ProjectEventRoute
	connector string
	revision  int64
}

func (m *Methods) projectForgeMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	answer, err := m.callProjectForge(ctx, method, params, from)
	if err != nil {
		return nil, err
	}
	if method == "forge/projectIssue" || method == "forge/projectPull" {
		item, err := require[wire.ForgeItemDetail](answer.raw, "ForgeItemDetail")
		if err != nil {
			return nil, fail(storeUnavailable, "The project forge executor did not return the item.")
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
		return result, fail(notPermitted, "The caller cannot use this project's forge connection.")
	}
	destination, repository, err := m.s.routeProjectWork(ctx, project, &scope, operation, method)
	if err != nil {
		return result, err
	}
	host := destination.host
	if err := m.s.checkProjectWorkGrant(project, &destination, operation, params, user); err != nil {
		return result, err
	}
	if err := m.s.checkWorkExecutor(ctx, project, &destination); err != nil {
		return result, err
	}
	if !m.s.router.Reaches(host) {
		return result, fail(storeUnavailable, "There is no connected executor for the project's repository.")
	}
	answer := m.s.askProjectForge(ctx, host, &wire.ForgeProjectExecute{
		Project: scope.Project, Repository: repository, Operation: operation, Person: &user, Target: &destination.target, Request: params,
	})
	if answer == nil {
		return result, projectForgeNoReply(operation)
	}
	if len(answer.Error) != 0 {
		var refusal RPCError
		if json.Unmarshal(answer.Error, &refusal) == nil && refusal.Code != methodNotFound {
			return result, &refusal
		}
		return result, fail(storeUnavailable, "The project forge executor refused the request.")
	}
	if operation == wire.CallForgeIssues.Name || operation == wire.CallForgePulls.Name {
		var list wire.ForgeList
		if json.Unmarshal(answer.Result, &list) != nil || !wire.ProjectForgeListInScope(&list, destination.target.Provider, repository) {
			return result, fail(storeUnavailable, "The forge executor did not return a repository-scoped list.")
		}
	}
	if operation == wire.CallForgePlan.Name {
		var plan wire.ForgePlan
		if json.Unmarshal(answer.Result, &plan) != nil || !projectForgePlanInScope(&plan, destination.target.Provider, repository, scope.Node.Ref) {
			return result, fail(storeUnavailable, "The forge executor did not return a repository-scoped plan.")
		}
	}
	if !projectForgeReleaseResultInScope(operation, answer.Result, destination.target.Provider, repository, scope.Node.Ref) {
		return result, fail(storeUnavailable, "The forge executor did not return a repository-scoped release.")
	}
	return projectForgeResponse{host: host, raw: answer.Result}, nil
}

// projectForgePlanInScope checks that a plan is the asked issue's and holds only this repository's issues.
func projectForgePlanInScope(plan *wire.ForgePlan, provider, repository, ref string) bool {
	if plan.Item.Node.Ref != ref || !wire.ProjectForgeNodeInScope(&plan.Item.Node, provider, repository) {
		return false
	}
	for i := range plan.Children {
		child := &plan.Children[i]
		if !wire.ProjectForgeNodeInScope(&child.Item.Node, provider, repository) {
			return false
		}
		for j := range child.BlockedBy {
			if !wire.ProjectForgeNodeInScope(&child.BlockedBy[j], provider, repository) {
				return false
			}
		}
		for j := range child.BlockedOutside {
			if !wire.ProjectForgeNodeInScope(&child.BlockedOutside[j], provider, repository) {
				return false
			}
		}
	}
	return true
}

func projectForgeNoReply(operation string) error {
	switch operation {
	case wire.CallForgeComment.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it posted the comment.")
	case wire.CallForgeLabel.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it changed the labels.")
	case wire.CallForgeClose.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it changed the status.")
	case wire.CallForgeApprove.Name, wire.CallForgeRequestChanges.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it submitted the review.")
	case wire.CallForgeAssign.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it changed the assignees.")
	case wire.CallForgePriority.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it set the priority.")
	case wire.CallForgeHold.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it changed the hold.")
	case wire.CallForgeAddChild.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it added the child.")
	case wire.CallForgeBlockedBy.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it changed the blockers.")
	case wire.CallForgePlan.Name:
		return fail(storeUnavailable, "The forge executor did not return the plan.")
	case wire.CallForgeMerge.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it requested a merge.")
	case wire.CallForgeRerun.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it reran the checks.")
	case wire.CallForgeCancelAutoMerge.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it cancelled auto-merge.")
	case wire.CallForgeReady.Name:
		return fail(storeUnavailable, "The forge executor did not confirm whether it marked the pull request ready.")
	default:
		return fail(storeUnavailable, "The project forge executor did not answer.")
	}
}

func (s *Service) routeProjectWork(ctx context.Context, project *records.Project, scope *projectForgeScope,
	operation, method string) (projectForgeDestination, string, error) {
	configured, err := findConfiguredWorkDestination(project, scope, operation)
	if err != nil {
		return projectForgeDestination{}, "", err
	}
	if configured.connector != "" {
		configured.host = s.configuredForgeExecutor(ctx, project)
		return configured, configured.target.Container, nil
	}
	ref, _ := wire.ParseRef(scope.Node.Ref)
	if !projectHasGitHubRoute(project) || ref.Provider != "" && ref.Provider != "github" ||
		operation == wire.CallForgeLabel.Name || operation == wire.CallForgeLabels.Name || operation == wire.CallForgeClose.Name ||
		operation == wire.CallForgeRelease.Name || operation == wire.CallForgeReleases.Name || operation == wire.CallForgeImage.Name ||
		operation == wire.CallForgeApprove.Name || operation == wire.CallForgeRequestChanges.Name || operation == wire.CallForgeAssign.Name ||
		operation == wire.CallForgeDiff.Name || operation == wire.CallForgeLog.Name || operation == wire.CallForgeMerge.Name || operation == wire.CallForgeRerun.Name ||
		operation == wire.CallForgeCancelAutoMerge.Name || operation == wire.CallForgeReady.Name ||
		operation == wire.CallForgePriority.Name || operation == wire.CallForgeHold.Name ||
		operation == wire.CallForgeAddChild.Name || operation == wire.CallForgeBlockedBy.Name || operation == wire.CallForgePlan.Name {
		return projectForgeDestination{}, "", notFound(method)
	}
	repository, err := projectForgeRepository(project, scope, operation)
	if err != nil {
		return projectForgeDestination{}, "", err
	}
	destination, err := s.projectForgeDestination(ctx, project, repository)
	return destination, repository, err
}

func (s *Service) checkWorkExecutor(ctx context.Context, project *records.Project, destination *projectForgeDestination) error {
	if destination.connector == "" {
		return s.checkProjectForgeExecutor(ctx, project, destination.host)
	}
	if !s.configuredForgeMachine(ctx, project, destination.host) {
		return fail(storeUnavailable, "The project's forge executor is unavailable.")
	}
	return nil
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

func projectForgeRepository(project *records.Project, scope *projectForgeScope, operation string) (string, error) {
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
	return repo, nil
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

func (s *Service) projectForgeDestination(ctx context.Context, project *records.Project, repo string) (projectForgeDestination, error) {
	var found projectForgeDestination
	for _, route := range project.Events.Routes {
		hook, github := strings.CutPrefix(route.Connection, "github:")
		if !github || !route.Active || route.Label != repo {
			continue
		}
		repositoryID, err := strconv.ParseInt(route.Source, 10, 64)
		if err != nil {
			continue
		}
		installation, err := s.readGitHubPlatformInstallation(ctx, hook)
		if err != nil {
			return projectForgeDestination{}, err
		}
		if !installation.includes(repositoryID) {
			continue
		}
		next := projectForgeDestination{target: wire.GitHubConnectorTarget(installation.Installation, repositoryID), host: installation.Executor, route: route}
		if found.target.Account != "" && found != next {
			return projectForgeDestination{}, fail(notPermitted, "More than one GitHub installation is active for this project repository.")
		}
		found = next
	}
	if found.target.Account == "" {
		return projectForgeDestination{}, fail(notPermitted, "The GitHub repository has no active project route.")
	}
	return found, nil
}

func (s *Service) checkProjectForgeExecutor(ctx context.Context, project *records.Project, host string) error {
	machine := s.records.Host(host)
	if machine == nil || s.ownerOf(host) != project.Owner {
		return fail(storeUnavailable, "The project's GitHub executor is unavailable.")
	}
	// The holder has the machine's current hello. A remote copy rechecks
	// its capability when it receives the execution request.
	if s.router.Holds(host) && !slices.Contains(hostCapabilities(machine), wire.CapConnectorsGithubPlatform1) {
		return fail(storeUnavailable, "The project's GitHub executor is unavailable.")
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return err
	}
	if !folders[project.ID] {
		return fail(storeUnavailable, "The GitHub executor has no registered folder in the project.")
	}
	return nil
}

func (s *Service) askProjectForge(ctx context.Context, host string, call *wire.ForgeProjectExecute) *message {
	if s.router.Holds(host) {
		return s.router.Ask(host, wire.CallForgeExecuteProject.Name, call, fanPatience)
	}
	if s.mesh == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fanPatience)
	defer cancel()
	raw, ok := s.mesh.askHolder(ctx, host, wire.CallForgeExecuteProject.Name, call)
	var answer message
	if !ok || json.Unmarshal(raw, &answer) != nil {
		return nil
	}
	return &answer
}

func projectForgeForPeer(ctx context.Context, s *Service, host string, params json.RawMessage) (any, bool) {
	var call wire.ForgeProjectExecute
	if json.Unmarshal(params, &call) != nil || call.Target == nil {
		return nil, false
	}
	project, err := s.readEventProject(ctx, call.Project)
	if err != nil || project == nil || project.Events == nil || !s.canHearProjectEvents(host, project, project.Events.Organisation) {
		return nil, false
	}
	var scope projectForgeScope
	if json.Unmarshal(call.Request, &scope) != nil {
		return nil, false
	}
	destination, repository, err := s.routeProjectWork(ctx, project, &scope, call.Operation, call.Operation)
	if destination.connector != "" {
		destination.host = host
	}
	if err != nil || repository != call.Repository || destination.host != host || destination.target != *call.Target {
		return nil, false
	}
	if err := s.checkProjectWorkGrant(project, &destination, call.Operation, call.Request, deref(call.Person)); err != nil {
		return nil, false
	}
	if err := s.checkWorkExecutor(ctx, project, &destination); err != nil {
		return nil, false
	}
	answer := s.router.Ask(host, wire.CallForgeExecuteProject.Name, &call, fanPatience)
	return answer, answer != nil
}

func (s *Service) checkProjectWorkGrant(project *records.Project, destination *projectForgeDestination,
	operation string, request json.RawMessage, person string) error {
	use, ok := wire.ProjectForgeActionScope(destination.target.Provider, operation, request)
	if !ok {
		return fail(invalidParams, "Give a supported action on this forge project.")
	}
	use.Kind, use.ID = "person", person
	var level wire.ConnectorToolLevel
	if destination.connector == "" {
		level = s.gitHubProjectActionLevel(project, destination.host, &destination.route, destination.target, &use)
	} else {
		level = s.configuredForgeGrantLevel(project, destination.host, destination, &use)
	}
	if level == wire.ConnectorToolLevelOff {
		return fail(notPermitted, "The project grant does not cover this forge action.")
	}
	// The authenticated Work request is the person's action. For an Ask grant,
	// the operation and exact arguments are the values submitted by that client.
	return nil
}

func (m *Methods) listProjectForgeAll(ctx context.Context, request *wire.ForgeListAllRequest, from Caller) (wire.ForgeListAll, error) {
	var result wire.ForgeListAll
	if deref(request.Project) == "" {
		return result, fail(invalidParams, "Select a project before listing its Work items.")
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
			return result, fail(invalidParams, "Refresh the project Work list before loading more.")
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
		return result, fail(storeUnavailable, "Refresh this list before loading more. The project forge executor changed.")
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
