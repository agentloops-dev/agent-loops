package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// connectorAction is the call after the server resolves its caller, connector
// and destination from current records. It does not come from the tool input.
type connectorAction struct {
	Connector  string
	Connection string
	Revision   int64
	Caller     wire.ConnectorActionCaller
	Operation  wire.ConnectorActionOperation
	Target     wire.ConnectorActionTarget
}

// connectorGrantLevel checks one current owner grant and the enclosing policy.
// A grant without an item covers the container and its items. An item grant
// covers only that item. A grant without a run ID also covers later runs.
func connectorGrantLevel(now time.Time, grant *wire.ConnectorActionGrant, action *connectorAction, cap wire.ConnectorToolLevel) wire.ConnectorToolLevel {
	if !connectorGrantMatches(now, grant, action) || !validConnectorActionLevel(cap) {
		return wire.ConnectorToolLevelOff
	}
	if agentsettings.ConnectorToolLevelOrder(cap) > agentsettings.ConnectorToolLevelOrder(grant.Level) {
		return cap
	}
	return grant.Level
}

func connectorGrantMatches(now time.Time, grant *wire.ConnectorActionGrant, action *connectorAction) bool {
	if grant == nil || grant.ID == "" || action.Connector == "" || action.Connection == "" || action.Revision <= 0 ||
		grant.Connector != action.Connector || grant.Connection != action.Connection || grant.Revision != action.Revision ||
		!validConnectorActionLevel(grant.Level) || grant.Expires != nil && !now.Before(grant.Expires.Time()) {
		return false
	}
	if action.Operation.Name == "" || grant.Operation != action.Operation {
		return false
	}
	return connectorCallerMatches(&grant.Caller, &action.Caller) && connectorTargetMatches(&grant.Target, &action.Target)
}

const projectActionGrantsMost = 32

func (m *Methods) connectorGrantMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	owner := m.callerPerson(from)
	if method == wire.CallProjectsSetActionGrant.Name {
		request, err := require[wire.ConnectorActionGrantSet](params, "ConnectorActionGrantSet")
		if err != nil {
			return nil, err
		}
		return m.s.setProjectActionGrant(ctx, owner, &request)
	}
	project, err := m.s.ownedGrantProject(ctx, params, owner)
	if err != nil {
		return nil, err
	}
	return m.s.projectActionGrantOptions(ctx, project)
}

// ownedGrantProject is the project that params name when owner owns it, for a read of its grants.
func (s *Service) ownedGrantProject(ctx context.Context, params json.RawMessage, owner string) (*records.Project, error) {
	request, err := require[wire.ProjectScope](params, "ProjectScope")
	if err != nil {
		return nil, err
	}
	project, err := s.readEventProject(ctx, deref(request.Project))
	if err != nil {
		return nil, err
	}
	if !s.canEditProjectConnectors(project, owner) {
		return nil, fail(notInProject, "Only the project owner can read its connector grants.")
	}
	return project, nil
}

func projectActionGrants(project *records.Project) wire.ConnectorActionGrants {
	out := wire.ConnectorActionGrants{Grants: []wire.ConnectorActionGrant{}}
	if project.Events != nil {
		out.Revision = project.Events.GrantRevision
		out.Grants = append(out.Grants, project.Events.ActionGrants...)
		out.Scope = &wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}
		out.Person = &project.Owner
	}
	return out
}

func (s *Service) projectActionGrantOptions(ctx context.Context, project *records.Project) (wire.ConnectorActionGrants, error) {
	out := projectActionGrants(project)
	if project.Events == nil {
		return out, nil
	}
	for _, route := range project.Events.Routes {
		if !route.Active || !strings.HasPrefix(route.Connection, "github:") {
			continue
		}
		destination, err := s.gitHubActionGrantOption(ctx, &route)
		if err != nil {
			return out, err
		}
		if destination != nil {
			out.Destinations = append(out.Destinations, *destination)
		}
	}
	for i := range project.Connectors {
		destination, err := s.projectConnectorGrantOption(ctx, project, &project.Connectors[i])
		if err != nil {
			return out, err
		}
		if destination != nil {
			out.Destinations = append(out.Destinations, *destination)
		}
	}
	slices.SortFunc(out.Destinations, func(a, b wire.ConnectorActionDestination) int {
		return strings.Compare(a.Label, b.Label)
	})
	return out, nil
}

func (s *Service) projectConnectorGrantOption(ctx context.Context, project *records.Project, entry *wire.ProjectConnector) (*wire.ConnectorActionDestination, error) {
	switch entry.Definition.Kind {
	case "gitlab", "forgejo", "bitbucket", "azuredevops", "azureboards", "linear", "jira":
		if configured, ok := configuredForgeDestination(project, entry); ok {
			return &wire.ConnectorActionDestination{Label: configured.target.Container, Connector: configured.connector,
				Connection: configured.route.Connection, Revision: configured.revision, Target: configured.target}, nil
		}
	case "whatsapp":
		destination, route := projectWhatsAppDestination(project, entry.Name)
		if destination != nil {
			endpoint, err := s.activeWhatsAppGrantRoute(ctx, destination, &route)
			if endpoint != nil {
				return destination, err
			}
			return nil, err
		}
	case "slack":
		destination, route := projectSlackDestination(project, entry.Name)
		if destination != nil {
			active, err := s.platformEventSourceActive(ctx, route)
			if active {
				return destination, err
			}
			return nil, err
		}
	case "googlechat":
		return projectGoogleChatDestination(project, entry.Name), nil
	case "email":
		if active, route := projectMailConnector(project, entry.Name); active != nil {
			return &wire.ConnectorActionDestination{Label: entry.Name, Connector: entry.Name, Connection: route.Connection, Revision: entry.Revision,
				Target: wire.ConnectorActionTarget{Provider: "email", Account: string(*entry.TopicId)}}, nil
		}
	}
	return nil, nil
}

func (s *Service) gitHubActionGrantOption(ctx context.Context, route *records.ProjectEventRoute) (*wire.ConnectorActionDestination, error) {
	installation, err := s.readGitHubPlatformInstallation(ctx, strings.TrimPrefix(route.Connection, "github:"))
	if err != nil {
		return nil, err
	}
	repository, ok := gitHubGrantNumber(route.Source)
	if !ok || !installation.includes(repository) {
		return nil, nil
	}
	return &wire.ConnectorActionDestination{Label: route.Label, Connector: "github", Connection: route.Connection,
		Revision: max(1, route.Revision), Target: wire.GitHubConnectorTarget(installation.Installation, repository)}, nil
}

func (s *Service) setProjectActionGrant(ctx context.Context, owner string, request *wire.ConnectorActionGrantSet) (wire.ConnectorActionGrants, error) {
	var answer wire.ConnectorActionGrants
	if !wire.ValidProjectID(request.Project) || !records.IsUUID(request.ID) || request.Revision < 0 {
		return answer, fail(invalidParams, "Give the project, grant ID and current grants revision.")
	}
	err := store.RetryConflicts(5, errors.New("project connector grants changed during approval"), func() error {
		project, err := s.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if !s.canEditProjectConnectors(project, owner) || project.Events == nil {
				return nil, fail(notInProject, "Only the project owner can change its connector grants.")
			}
			answer = projectActionGrants(project)
			return s.changeProjectActionGrant(ctx, project, request)
		})
		if err == nil && project != nil {
			answer = projectActionGrants(project)
		}
		return err
	})
	return answer, err
}

func (s *Service) changeProjectActionGrant(ctx context.Context, project *records.Project, request *wire.ConnectorActionGrantSet) (*records.Project, error) {
	state := *project.Events
	if state.GrantRevision != request.Revision {
		return nil, fail(invalidParams, "Refresh the connector grants before making this change.")
	}
	index := -1
	for i := range state.ActionGrants {
		if state.ActionGrants[i].ID == request.ID {
			index = i
			break
		}
	}
	if request.Grant == nil {
		if index < 0 {
			return nil, nil
		}
		state.ActionGrants = slices.Delete(slices.Clone(state.ActionGrants), index, index+1)
	} else {
		if index >= 0 && reflect.DeepEqual(&state.ActionGrants[index], request.Grant) {
			return nil, nil
		}
		if index >= 0 || len(state.ActionGrants) >= projectActionGrantsMost {
			return nil, fail(invalidParams, "Use a new grant ID and keep at most %d grants in the project.", projectActionGrantsMost)
		}
		if err := s.validateProjectActionGrant(ctx, project, request); err != nil {
			return nil, err
		}
		state.ActionGrants = append(slices.Clone(state.ActionGrants), *request.Grant)
	}
	state.GrantRevision++
	next := *project
	next.Events = &state
	return &next, nil
}

func (s *Service) validateProjectActionGrant(ctx context.Context, project *records.Project, request *wire.ConnectorActionGrantSet) error {
	grant := request.Grant
	caller := &grant.Caller
	if grant.ID != request.ID || caller.Scope.ProjectId != project.ID || caller.Scope.OrganisationId != project.Events.Organisation ||
		caller.Person != project.Owner || !validConnectorActionLevel(grant.Level) ||
		grant.Expires != nil && !s.now().Before(grant.Expires.Time()) || !projectGrantCallerValid(project.Events, caller) {
		return fail(invalidParams, "Give an active project caller, operation, destination and grant level.")
	}
	if ok, err := s.projectGrantTargetActive(ctx, project, grant); !ok || err != nil {
		if err != nil {
			return err
		}
		return fail(invalidParams, "Give a supported operation on an active project connector destination.")
	}
	return nil
}

func (s *Service) projectGrantTargetActive(ctx context.Context, project *records.Project, grant *wire.ConnectorActionGrant) (bool, error) {
	switch grant.Target.Provider {
	case "github":
		return s.gitHubGrantTargetActive(ctx, project, grant)
	case "email":
		entry, route := projectMailConnector(project, grant.Connector)
		folder, valid := emailmcp.ProjectFolder(grant.Target.Container)
		return entry != nil && entry.Revision == grant.Revision && route.Connection == grant.Connection &&
			string(*entry.TopicId) == grant.Target.Account && grant.Target.Item == nil && valid &&
			folder == grant.Target.Container && grant.Caller.Kind != "person" && projectMailOperationValid(&grant.Operation), nil
	case "googlechat":
		return validMessagingGrant(projectGoogleChatDestination(project, grant.Connector), grant), nil
	case "slack":
		destination, route := projectSlackDestination(project, grant.Connector)
		if !validMessagingGrant(destination, grant) {
			return false, nil
		}
		return s.platformEventSourceActive(ctx, route)
	case "whatsapp":
		destination, route := projectWhatsAppDestination(project, grant.Connector)
		if destination == nil {
			return false, nil
		}
		destination.Target.Container = grant.Target.Container
		if !validMessagingGrant(destination, grant) {
			return false, nil
		}
		endpoint, err := s.activeWhatsAppGrantRoute(ctx, destination, &route)
		return endpoint != nil, err
	default:
		destination, ok := configuredForgeNamed(project, grant.Connector)
		return ok && validConfiguredForgeGrant(&destination, grant), nil
	}
}

func projectMailConnector(project *records.Project, name string) (*wire.ProjectConnector, records.ProjectEventRoute) {
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.Name != name || entry.Definition.Kind != "email" || entry.TopicId == nil {
			continue
		}
		route := project.Events.Routes[string(*entry.TopicId)]
		if route.Active && route.Source == name &&
			(route.Connection == "project-email:"+project.ID || route.Connection == fmt.Sprintf("project-email:%s:%d", project.ID, entry.Revision)) {
			return entry, route
		}
	}
	return nil, records.ProjectEventRoute{}
}

func projectMailOperationValid(operation *wire.ConnectorActionOperation) bool {
	switch operation.Name {
	case emailmcp.ProjectReadMail:
		return !operation.Writes
	case emailmcp.ProjectMarkMail, emailmcp.ProjectMoveMail:
		return operation.Writes
	default:
		return false
	}
}

func (s *Service) checkProjectConnectorAction(ctx context.Context, host string, request *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	project, err := s.readEventProject(ctx, request.Project)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	if project == nil || project.Events == nil || !s.canHearProjectEvents(host, project, project.Events.Organisation) {
		return wire.ConnectorToolLevelOff, fail(notPermitted, "This machine cannot use this project's connector grants.")
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	if !folders[project.ID] {
		return wire.ConnectorToolLevelOff, fail(notPermitted, "This machine has no registered folder in the project.")
	}
	if configured, ok := configuredForgeNamed(project, request.Connector); ok {
		if request.Revision != configured.revision || s.ownerOf(host) != project.Owner ||
			len(request.Containers) != 1 || request.Containers[0] != configured.target.Container {
			return wire.ConnectorToolLevelOff, nil
		}
		return s.configuredForgeGrantLevel(project, host, &configured, &request.Action), nil
	}
	if request.Connector == "github" {
		return s.projectGitHubReadLevel(ctx, project, host, request)
	}
	if destination := projectGoogleChatDestination(project, request.Connector); destination != nil {
		return s.projectMessagingGrantLevel(project, host, request, destination), nil
	}
	if destination, route := projectSlackDestination(project, request.Connector); destination != nil {
		if active, err := s.platformEventSourceActive(ctx, route); err != nil || !active {
			return wire.ConnectorToolLevelOff, err
		}
		return s.projectMessagingGrantLevel(project, host, request, destination), nil
	}
	if destination, route := projectWhatsAppDestination(project, request.Connector); destination != nil {
		return s.projectWhatsAppGrantLevel(ctx, project, host, request, destination, &route)
	}
	return s.projectMailGrantLevel(project, host, request), nil
}

func (s *Service) projectMailGrantLevel(project *records.Project, host string, request *wire.ConnectorActionCheck) wire.ConnectorToolLevel {
	entry, route := projectMailConnector(project, request.Connector)
	if entry == nil || entry.Revision != request.Revision || request.Action.Item != nil || request.Action.Kind == "person" ||
		!projectMailOperationValid(&request.Action.Operation) {
		return wire.ConnectorToolLevelOff
	}
	most := 1
	if request.Action.Operation.Name == emailmcp.ProjectMoveMail {
		most = 2
	}
	caller, ok := projectConnectorCaller(project, host, &request.Action)
	if !ok || len(request.Containers) != most {
		return wire.ConnectorToolLevelOff
	}
	action := connectorAction{Connector: entry.Name, Connection: route.Connection, Revision: entry.Revision,
		Caller: caller, Operation: request.Action.Operation,
		Target: wire.ConnectorActionTarget{Provider: "email", Account: string(*entry.TopicId)}}
	level := wire.ConnectorToolLevelAllow
	for _, folder := range request.Containers {
		canonical, valid := emailmcp.ProjectFolder(folder)
		if !valid || canonical != folder {
			return wire.ConnectorToolLevelOff
		}
		action.Target.Container = folder
		next := s.projectActionGrantLevel(project.Events, &action, wire.ConnectorToolLevelAllow)
		if agentsettings.ConnectorToolLevelOrder(next) > agentsettings.ConnectorToolLevelOrder(level) {
			level = next
		}
	}
	return level
}

func projectGrantCallerValid(state *records.ProjectEventState, caller *wire.ConnectorActionCaller) bool {
	switch caller.Kind {
	case "person", "session":
		return caller.Run == nil && (caller.Kind == "person" && caller.ID == caller.Person ||
			caller.Kind == "session" && records.IsUUID(caller.ID))
	case "workflow":
		if state.Workflows[caller.ID].Version == "" {
			return false
		}
		return caller.Run == nil || state.Runs[*caller.Run].Start.WorkflowId == caller.ID
	default:
		return false
	}
}

func (s *Service) gitHubGrantTargetActive(ctx context.Context, project *records.Project, grant *wire.ConnectorActionGrant) (bool, error) {
	hook, isGitHub := strings.CutPrefix(grant.Connection, "github:")
	if grant.Connector != "github" || !isGitHub || !gitHubGrantOperationValid(&grant.Operation) {
		return false, nil
	}
	repository, ok := gitHubGrantNumber(grant.Target.Container)
	if !ok {
		return false, nil
	}
	installation, err := s.readGitHubPlatformInstallation(ctx, hook)
	if err != nil || !installation.includes(repository) {
		return false, err
	}
	target := wire.GitHubConnectorTarget(installation.Installation, repository)
	if !connectorTargetMatches(&target, &grant.Target) || !gitHubGrantItemValid(&grant.Target, &grant.Operation) {
		return false, nil
	}
	for _, route := range project.Events.Routes {
		if route.Active && route.Connection == grant.Connection && route.Source == target.Container &&
			max(1, route.Revision) == grant.Revision {
			return true, nil
		}
	}
	return false, nil
}

func gitHubGrantOperationValid(operation *wire.ConnectorActionOperation) bool {
	for _, name := range projectForgeMethods {
		if operation.Name == name {
			return operation.Writes == (name == wire.CallForgeComment.Name)
		}
	}
	return false
}

func gitHubGrantItemValid(target *wire.ConnectorActionTarget, operation *wire.ConnectorActionOperation) bool {
	if target.Item == nil {
		return true
	}
	kind, number, ok := strings.Cut(*target.Item, ":")
	_, valid := gitHubGrantNumber(number)
	if !ok || !valid {
		return false
	}
	switch operation.Name {
	case wire.CallForgePull.Name, wire.CallForgeComment.Name:
		return kind == "pr"
	case wire.CallForgeIssue.Name:
		return kind == "issue"
	default:
		return false
	}
}

func gitHubGrantNumber(number string) (int64, bool) {
	id, err := strconv.ParseInt(number, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == number
}

// projectGitHubReadLevel is the level of a GitHub action on the project's repository for a caller
// on any machine of the project (#10632): the project's own active GitHub route and the project's
// grants decide, not the credential of the machine that asks. The check names the repository
// (the one container) and the route's revision.
func (s *Service) projectGitHubReadLevel(ctx context.Context, project *records.Project, host string, request *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	if len(request.Containers) != 1 {
		return wire.ConnectorToolLevelOff, nil
	}
	for _, route := range project.Events.Routes {
		if !route.Active || !strings.HasPrefix(route.Connection, "github:") || !strings.EqualFold(route.Label, request.Containers[0]) {
			continue
		}
		if request.Revision != max(1, route.Revision) {
			return wire.ConnectorToolLevelOff, nil
		}
		installation, err := s.readGitHubPlatformInstallation(ctx, strings.TrimPrefix(route.Connection, "github:"))
		if err != nil {
			return wire.ConnectorToolLevelOff, err
		}
		repository, ok := gitHubGrantNumber(route.Source)
		if !ok || !installation.includes(repository) {
			return wire.ConnectorToolLevelOff, nil
		}
		return s.gitHubProjectActionLevel(project, host, &route, wire.GitHubConnectorTarget(installation.Installation, repository), &request.Action), nil
	}
	return wire.ConnectorToolLevelOff, nil
}

func (s *Service) gitHubProjectActionLevel(project *records.Project, host string, route *records.ProjectEventRoute,
	target wire.ConnectorActionTarget, use *wire.ConnectorActionUse) wire.ConnectorToolLevel {
	target.Item = use.Item
	if !gitHubGrantOperationValid(&use.Operation) || !gitHubGrantItemValid(&target, &use.Operation) {
		return wire.ConnectorToolLevelOff
	}
	caller, ok := projectConnectorCaller(project, host, use)
	if !ok {
		return wire.ConnectorToolLevelOff
	}
	action := connectorAction{Connector: "github", Connection: route.Connection, Revision: max(1, route.Revision),
		Caller: caller, Operation: use.Operation, Target: target}
	return s.projectActionGrantLevel(project.Events, &action, wire.ConnectorToolLevelAllow)
}

func projectConnectorCaller(project *records.Project, host string, use *wire.ConnectorActionUse) (wire.ConnectorActionCaller, bool) {
	caller := wire.ConnectorActionCaller{Kind: use.Kind, ID: use.ID, Person: project.Owner, Run: use.Run,
		Scope: wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}}
	switch caller.Kind {
	case "person":
		return caller, caller.ID == caller.Person && caller.Run == nil
	case "session":
		return caller, records.IsUUID(caller.ID) && caller.Run == nil
	case "workflow":
		run, ok := project.Events.Runs[deref(use.Run)]
		if !ok || run.Machine != host || run.Receipt == nil || run.Receipt.Status != wire.ProjectWorkflowRunStatusStarted ||
			deref(run.Receipt.SessionId) != use.ID {
			return caller, false
		}
		caller.ID = run.Start.WorkflowId
		return caller, project.Events.Workflows[caller.ID].Version == run.Start.WorkflowVersion
	default:
		return caller, false
	}
}

func (s *Service) projectActionGrantLevel(state *records.ProjectEventState, action *connectorAction, cap wire.ConnectorToolLevel) wire.ConnectorToolLevel {
	now := s.now()
	level, matched := wire.ConnectorToolLevelOff, false
	for i := range state.ActionGrants {
		grant := &state.ActionGrants[i]
		if !connectorGrantMatches(now, grant, action) {
			continue
		}
		next := connectorGrantLevel(now, grant, action, cap)
		if !matched || agentsettings.ConnectorToolLevelOrder(next) > agentsettings.ConnectorToolLevelOrder(level) {
			level, matched = next, true
		}
	}
	return level
}

func connectorCallerMatches(grant, caller *wire.ConnectorActionCaller) bool {
	if !wire.ValidProjectID(caller.Scope.ProjectId) || caller.Scope.OrganisationId == "" ||
		caller.ID == "" || caller.Person == "" || grant.Scope != caller.Scope ||
		grant.ID != caller.ID || grant.Person != caller.Person || grant.Kind != caller.Kind {
		return false
	}
	switch caller.Kind {
	case "person":
		return caller.ID == caller.Person && caller.Run == nil && grant.Run == nil
	case "session":
		return caller.Run == nil && grant.Run == nil
	case "workflow":
		return deref(caller.Run) != "" && (grant.Run == nil || *grant.Run == *caller.Run)
	default:
		return false
	}
}

func connectorTargetMatches(grant, target *wire.ConnectorActionTarget) bool {
	if target.Provider == "" || target.Account == "" || target.Container == "" ||
		grant.Provider != target.Provider || grant.Account != target.Account || grant.Container != target.Container {
		return false
	}
	return (target.Item == nil || *target.Item != "") && (grant.Item == nil || *grant.Item != "" && *grant.Item == deref(target.Item))
}

func validConnectorActionLevel(level wire.ConnectorToolLevel) bool {
	switch level {
	case wire.ConnectorToolLevelAllow, wire.ConnectorToolLevelAsk, wire.ConnectorToolLevelOff:
		return true
	default:
		return false
	}
}
