package controlplane

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func configuredForgeDestination(project *records.Project, entry *wire.ProjectConnector) (projectForgeDestination, bool) {
	if project.Events == nil || entry.TopicId == nil || !wire.ConfiguredProjectForge(entry.Definition.Kind) {
		return projectForgeDestination{}, false
	}
	route := project.Events.Routes[string(*entry.TopicId)]
	if !route.Active || route.Source != entry.Name || !strings.HasPrefix(route.Connection, "project-"+entry.Definition.Kind+":") {
		return projectForgeDestination{}, false
	}
	container := wire.ConfiguredProjectForgeContainer(entry.Definition.Kind, entry.Definition.Endpoint)
	return projectForgeDestination{connector: entry.Name, revision: entry.Revision, route: route,
		target: wire.ConnectorActionTarget{Provider: entry.Definition.Kind, Account: string(*entry.TopicId), Container: container}}, true
}

func configuredForgeNamed(project *records.Project, name string) (projectForgeDestination, bool) {
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.Name == name {
			return configuredForgeDestination(project, entry)
		}
	}
	return projectForgeDestination{}, false
}

func validConfiguredForgeGrant(destination *projectForgeDestination, grant *wire.ConnectorActionGrant) bool {
	target := grant.Target
	target.Item = nil
	if destination.target != target || destination.route.Connection != grant.Connection || destination.revision != grant.Revision ||
		!validConfiguredForgeOperation(target.Provider, &grant.Operation) {
		return false
	}
	item := deref(grant.Target.Item)
	if item == "" {
		return grant.Target.Item == nil
	}
	if grant.Operation.Name == wire.CallForgeRelease.Name {
		tag, ok := strings.CutPrefix(item, "release:")
		return ok && tag != ""
	}
	if grant.Operation.Name == wire.CallForgeReleases.Name || grant.Operation.Name == wire.CallForgeImage.Name {
		return false
	}
	if grant.Operation.Name == wire.CallForgeIssues.Name || grant.Operation.Name == wire.CallForgePulls.Name {
		return false
	}
	kind, id, ok := strings.Cut(item, ":")
	return ok && id != "" && (kind == "issue" || kind == "pr" || target.Provider == "gitlab" && kind == "mr")
}

func projectForgeReleaseResultInScope(operation string, raw json.RawMessage, provider, repo, ref string) bool {
	switch operation {
	case wire.CallForgeReleases.Name:
		var list wire.ForgeReleases
		if json.Unmarshal(raw, &list) != nil || list.Releases == nil {
			return false
		}
		for i := range list.Releases {
			if !wire.ProjectForgeReleaseInScope(&list.Releases[i], provider, repo) {
				return false
			}
		}
	case wire.CallForgeRelease.Name:
		var detail wire.ForgeReleaseDetail
		if json.Unmarshal(raw, &detail) != nil || detail.Release.Node.Ref != ref ||
			!wire.ProjectForgeReleaseInScope(&detail.Release, provider, repo) {
			return false
		}
		for i := range detail.Pulls {
			if !wire.ProjectForgeNodeInScope(&detail.Pulls[i].Node, provider, repo) {
				return false
			}
		}
	}
	return true
}

func findConfiguredWorkDestination(project *records.Project, scope *projectForgeScope, operation string) (projectForgeDestination, error) {
	var provider, repository string
	switch operation {
	case wire.CallForgeIssue.Name, wire.CallForgePull.Name, wire.CallForgeComment.Name, wire.CallForgeLabels.Name, wire.CallForgeLabel.Name,
		wire.CallForgeRelease.Name, wire.CallForgeClose.Name, wire.CallForgeApprove.Name, wire.CallForgeRequestChanges.Name, wire.CallForgeAssign.Name,
		wire.CallForgeDiff.Name, wire.CallForgeLog.Name, wire.CallForgeMerge.Name, wire.CallForgeRerun.Name, wire.CallForgeCancelAutoMerge.Name, wire.CallForgeReady.Name,
		wire.CallForgePriority.Name, wire.CallForgeHold.Name, wire.CallForgeAddChild.Name, wire.CallForgeBlockedBy.Name, wire.CallForgePlan.Name:
		ref, err := wire.ParseRef(scope.Node.Ref)
		if err != nil {
			return projectForgeDestination{}, fail(invalidParams, "Give a valid forge item reference.")
		}
		if !wire.ConfiguredProjectForge(ref.Provider) {
			return projectForgeDestination{}, nil
		}
		provider, repository = ref.Provider, ref.Topic
	case wire.CallForgeIssues.Name, wire.CallForgePulls.Name, wire.CallForgeReleases.Name, wire.CallForgeImage.Name:
	default:
		return projectForgeDestination{}, nil
	}
	var found projectForgeDestination
	configured := false
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		kind := entry.Definition.Kind
		if !supportsConfiguredWorkSource(kind, operation) ||
			provider != "" && (kind != provider || wire.ConfiguredProjectForgeContainer(kind, entry.Definition.Endpoint) != repository) ||
			provider == "" && !configuredForgeIsPrimary(project, entry) {
			continue
		}
		configured = true
		candidate, ok := configuredForgeDestination(project, entry)
		if !ok {
			continue
		}
		if found.connector != "" {
			return projectForgeDestination{}, fail(notPermitted, "Select one verified connection for this project's Work repository.")
		}
		found = candidate
	}
	if configured && found.connector == "" {
		return projectForgeDestination{}, fail(storeUnavailable, "The project's registered forge connection is unavailable.")
	}
	return found, nil
}

func supportsConfiguredWorkSource(provider, operation string) bool {
	if !wire.ConfiguredProjectForge(provider) {
		return false
	}
	switch operation {
	case wire.CallForgeReleases.Name, wire.CallForgeRelease.Name:
		return wire.ConfiguredProjectReleaseForge(provider)
	case wire.CallForgeImage.Name:
		return wire.ConfiguredProjectImageForge(provider)
	case wire.CallForgeIssues.Name:
		return provider != "azuredevops"
	case wire.CallForgePulls.Name:
		return !wire.ProjectIssueTracker(provider)
	default:
		return true
	}
}

func configuredForgeIsPrimary(project *records.Project, entry *wire.ProjectConnector) bool {
	if wire.ProjectIssueTracker(entry.Definition.Kind) {
		return true
	}
	if project.Repository == nil {
		return true
	}
	remote, ok := gitremote.ParseAddress(project.Repository.URL)
	if !ok || !configuredRepositoryMatches(entry.Definition.Kind, remote.Path, entry.Definition.Endpoint) {
		return false
	}
	if site, err := url.Parse(deref(entry.Definition.Server)); err == nil && site.Host != "" {
		return strings.EqualFold(site.Host, remote.Host)
	}
	switch entry.Definition.Kind {
	case "gitlab":
		return remote.Host == "gitlab.com"
	case "forgejo":
		return remote.Host == "codeberg.org"
	case "bitbucket":
		return remote.Host == "bitbucket.org"
	case "azuredevops":
		return remote.Host == "dev.azure.com" || strings.HasSuffix(remote.Host, ".visualstudio.com")
	default:
		return false
	}
}

func configuredRepositoryMatches(provider, remote, repository string) bool {
	if provider == "azuredevops" {
		remote = strings.Replace(remote, "/_git/", "/", 1)
	}
	return strings.EqualFold(remote, repository)
}

func (s *Service) configuredForgeExecutor(ctx context.Context, project *records.Project) string {
	if lease := project.Events.Lease; lease != nil && s.now().Before(lease.ExpiresAt) && s.configuredForgeMachine(ctx, project, lease.Machine) {
		return lease.Machine
	}
	hosts := s.records.Hosts()
	for i := range hosts {
		host := &hosts[i]
		if s.configuredForgeMachine(ctx, project, host.ID) {
			return host.ID
		}
	}
	return ""
}

func (s *Service) configuredForgeMachine(ctx context.Context, project *records.Project, host string) bool {
	if s.ownerOf(host) != project.Owner || !s.router.Reaches(host) {
		return false
	}
	if machine := s.records.Host(host); machine == nil ||
		s.router.Holds(host) && !slices.Contains(hostCapabilities(machine), wire.CapForgeProjectConfigured1) {
		return false
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	return err == nil && folders[project.ID]
}

func (s *Service) configuredForgeGrantLevel(project *records.Project, host string, destination *projectForgeDestination,
	use *wire.ConnectorActionUse) wire.ConnectorToolLevel {
	if !validConfiguredForgeOperation(destination.target.Provider, &use.Operation) || use.Kind == "person" && use.ID != project.Owner {
		return wire.ConnectorToolLevelOff
	}
	caller, ok := projectConnectorCaller(project, host, use)
	if !ok {
		return wire.ConnectorToolLevelOff
	}
	target := destination.target
	target.Item = use.Item
	return s.projectActionGrantLevel(project.Events, &connectorAction{Connector: destination.connector, Revision: destination.revision,
		Connection: destination.route.Connection, Caller: caller, Operation: use.Operation, Target: target}, wire.ConnectorToolLevelAllow)
}

func validConfiguredForgeOperation(provider string, operation *wire.ConnectorActionOperation) bool {
	switch operation.Name {
	case wire.CallForgeIssues.Name, wire.CallForgePulls.Name, wire.CallForgeIssue.Name, wire.CallForgePull.Name, wire.CallForgeLabels.Name:
		return !operation.Writes
	case wire.CallForgeRelease.Name, wire.CallForgeReleases.Name:
		return !operation.Writes && wire.ConfiguredProjectReleaseForge(provider)
	case wire.CallForgeDiff.Name, wire.CallForgeLog.Name:
		return !operation.Writes && wire.ConfiguredProjectForgeReadsPullDetails(provider, operation.Name)
	case wire.CallForgeComment.Name, wire.CallForgeLabel.Name, wire.CallForgeClose.Name:
		return operation.Writes
	case wire.CallForgeApprove.Name, wire.CallForgeRequestChanges.Name:
		return operation.Writes && wire.ConfiguredProjectReviewForge(provider, operation.Name)
	case wire.CallForgeAssign.Name:
		return operation.Writes && wire.ConfiguredProjectAssignmentForge(provider)
	case wire.CallForgePriority.Name, wire.CallForgeHold.Name, wire.CallForgeAddChild.Name, wire.CallForgeBlockedBy.Name:
		return operation.Writes && wire.ConfiguredProjectPlanFieldForge(provider)
	case wire.CallForgePlan.Name:
		return !operation.Writes && wire.ConfiguredProjectPlanReadForge(provider)
	case wire.CallForgeImage.Name:
		return !operation.Writes && wire.ConfiguredProjectImageForge(provider)
	case wire.CallForgeMerge.Name, wire.CallForgeRerun.Name, wire.CallForgeCancelAutoMerge.Name, wire.CallForgeReady.Name:
		return operation.Writes && wire.ConfiguredProjectForgeRunsPullAction(provider, operation.Name)
	default:
		return false
	}
}
