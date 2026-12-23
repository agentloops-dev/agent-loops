package wire

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// ConfiguredProjectForge identifies repository forges that use the project's own connection.
func ConfiguredProjectForge(provider string) bool {
	return ProjectRepositoryForge(provider) && provider != "github" || ProjectIssueTracker(provider)
}

func ProjectRepositoryForge(provider string) bool {
	return provider == "github" || provider == "gitlab" || provider == "forgejo" || provider == "bitbucket" || provider == "azuredevops"
}

func ProjectIssueTracker(provider string) bool {
	return provider == "azureboards" || provider == "linear" || provider == "jira"
}

func ConfiguredProjectReleaseForge(provider string) bool {
	return provider == "gitlab" || provider == "forgejo"
}

// ConfiguredProjectPlanFieldForge names the forges whose priority, on hold, children and blockers Work writes through the project
// (GitLab and Bitbucket then refuse a child or a blocker, as the machine path does).
func ConfiguredProjectPlanFieldForge(provider string) bool {
	return provider == "gitlab" || provider == "forgejo" || provider == "bitbucket"
}

// ConfiguredProjectPlanReadForge names the forges whose plan (an issue's children and blockers) Work reads through the project.
func ConfiguredProjectPlanReadForge(provider string) bool {
	return provider == "gitlab" || provider == "forgejo"
}

// ConfiguredProjectImageForge names the forges whose images (attachments and avatars) Work reads through the project.
func ConfiguredProjectImageForge(provider string) bool {
	return provider == "gitlab" || provider == "forgejo" || provider == "bitbucket"
}

func ConfiguredProjectAssignmentForge(provider string) bool {
	return provider == "gitlab" || provider == "forgejo"
}

func ConfiguredProjectForgeReadsPullDetails(provider, operation string) bool {
	return provider != "github" && ProjectRepositoryForge(provider) &&
		(operation == CallForgeDiff.Name || operation == CallForgeLog.Name && provider != "forgejo")
}

func ConfiguredProjectForgeRunsPullAction(provider, operation string) bool {
	if provider == "github" || !ProjectRepositoryForge(provider) {
		return false
	}
	switch operation {
	case CallForgeMerge.Name, CallForgeReady.Name:
		return true
	case CallForgeRerun.Name:
		return provider != "forgejo"
	case CallForgeCancelAutoMerge.Name:
		return provider != "bitbucket"
	default:
		return false
	}
}

func ConfiguredProjectReviewForge(provider, operation string) bool {
	return provider == "forgejo" || provider == "bitbucket" || provider == "azuredevops" ||
		provider == "gitlab" && operation == CallForgeApprove.Name
}

func ConfiguredProjectForgeContainer(provider, endpoint string) string {
	if provider == "linear" {
		_, endpoint, _ = strings.Cut(endpoint, "/")
	}
	return strings.ToLower(endpoint)
}

// GitHubConnectorTarget uses the installation and repository IDs from GitHub.
// The repository name can change without changing either ID.
func GitHubConnectorTarget(installation, repository int64) ConnectorActionTarget {
	return ConnectorActionTarget{
		Provider: "github", Account: strconv.FormatInt(installation, 10),
		Container: strconv.FormatInt(repository, 10),
	}
}

// ProjectForgeListInScope checks the rows and count returned for one repository.
func ProjectForgeListInScope(list *ForgeList, provider, repository string) bool {
	if !slices.Equal(list.Scopes, []string{provider + ":" + repository}) || list.Total != nil && *list.Total < int64(len(list.Items)) {
		return false
	}
	for i := range list.Items {
		if !ProjectForgeNodeInScope(&list.Items[i].Node, provider, repository) {
			return false
		}
	}
	return true
}

func ProjectForgeNodeInScope(node *LineageNode, provider, repository string) bool {
	ref, err := ParseRef(node.Ref)
	return err == nil && ref.Provider == provider && strings.EqualFold(ref.Topic, repository)
}

// GitHubWorkAction resolves the authenticated person's Work action. The
// reference in the request supplies the item scope for item reads and comments.
func GitHubWorkAction(operation string, request json.RawMessage, person string) (ConnectorActionUse, bool) {
	action, ok := GitHubActionScope(operation, request)
	action.Kind, action.ID = "person", person
	return action, ok
}

// GitHubActionScope resolves the operation and item for Work and MCP.
func GitHubActionScope(operation string, request json.RawMessage) (ConnectorActionUse, bool) {
	return ProjectForgeActionScope("github", operation, request)
}

func ProjectForgeActionScope(provider, operation string, request json.RawMessage) (ConnectorActionUse, bool) {
	action := ConnectorActionUse{Operation: ConnectorActionOperation{
		Name: operation, Writes: operation == CallForgeComment.Name || operation == CallForgeLabel.Name || operation == CallForgeClose.Name ||
			operation == CallForgeApprove.Name || operation == CallForgeRequestChanges.Name || operation == CallForgeAssign.Name ||
			operation == CallForgeMerge.Name || operation == CallForgeRerun.Name ||
			operation == CallForgeCancelAutoMerge.Name || operation == CallForgeReady.Name ||
			operation == CallForgePriority.Name || operation == CallForgeHold.Name ||
			operation == CallForgeAddChild.Name || operation == CallForgeBlockedBy.Name,
	}}
	switch operation {
	case CallForgeChecks.Name:
		return action, provider == "github"
	case CallForgeIssues.Name:
		return action, provider != "azuredevops"
	case CallForgePulls.Name:
		return action, !ProjectIssueTracker(provider)
	case CallForgeReleases.Name:
		return action, ConfiguredProjectReleaseForge(provider)
	case CallForgeImage.Name:
		return action, ConfiguredProjectImageForge(provider)
	case CallForgeRelease.Name:
		var release ForgeReleaseRequest
		if !ConfiguredProjectReleaseForge(provider) || json.Unmarshal(request, &release) != nil {
			return action, false
		}
		ref, err := ParseRef(release.Node.Ref)
		if err != nil || ref.Provider != provider || ref.Type != "release" || release.Node.Kind != "release" || ref.ID == "" {
			return action, false
		}
		action.Item = new("release:" + ref.ID)
		return action, true
	case CallForgeIssue.Name, CallForgePull.Name, CallForgeComment.Name, CallForgeLabels.Name, CallForgeLabel.Name, CallForgeClose.Name,
		CallForgeApprove.Name, CallForgeRequestChanges.Name, CallForgeAssign.Name, CallForgeDiff.Name, CallForgeLog.Name,
		CallForgeMerge.Name, CallForgeRerun.Name, CallForgeCancelAutoMerge.Name, CallForgeReady.Name,
		CallForgePriority.Name, CallForgeHold.Name, CallForgeAddChild.Name, CallForgeBlockedBy.Name, CallForgePlan.Name:
		item := projectForgeActionItem(provider, operation, request)
		if item == "" {
			return action, false
		}
		action.Item = &item
		return action, true
	default:
		return action, false
	}
}

func ProjectForgeReleaseInScope(release *ForgeRelease, provider, repository string) bool {
	ref, err := ParseRef(release.Node.Ref)
	return err == nil && ref.Provider == provider && ref.Type == "release" && ref.ID == release.Tag &&
		release.Node.Kind == "release" && strings.EqualFold(ref.Topic, repository) &&
		release.Forge == provider && strings.EqualFold(release.Repo, repository)
}

func projectForgeActionItem(provider, operation string, request json.RawMessage) string {
	var item struct {
		Node LineageNode `json:"node"`
	}
	if json.Unmarshal(request, &item) != nil {
		return ""
	}
	ref, err := ParseRef(item.Node.Ref)
	if err != nil || ref.Provider != provider {
		return ""
	}
	kind := item.Node.Kind
	if !projectForgeOperationAllowsItem(provider, operation, kind) {
		return ""
	}
	if kind == "pr" && provider == "gitlab" {
		kind = "mr"
	}
	if ref.Type != kind {
		return ""
	}
	if provider == "linear" || provider == "jira" {
		team, _, ok := strings.Cut(ref.ID, "-")
		if !ok || !strings.EqualFold(team, ref.Topic) {
			return ""
		}
	}
	return ref.Type + ":" + ref.ID
}

func projectForgeOperationAllowsItem(provider, operation, kind string) bool {
	if kind != "issue" && kind != "pr" || kind == "issue" && provider == "azuredevops" || kind == "pr" && ProjectIssueTracker(provider) {
		return false
	}
	switch operation {
	case CallForgeLabels.Name, CallForgeLabel.Name:
		return ConfiguredProjectForge(provider) && (provider != "bitbucket" || kind == "issue")
	case CallForgeClose.Name:
		return ConfiguredProjectForge(provider)
	case CallForgeAssign.Name:
		return ConfiguredProjectAssignmentForge(provider)
	case CallForgePriority.Name, CallForgeHold.Name, CallForgeAddChild.Name, CallForgeBlockedBy.Name:
		return kind == "issue" && ConfiguredProjectPlanFieldForge(provider)
	case CallForgePlan.Name:
		return kind == "issue" && ConfiguredProjectPlanReadForge(provider)
	case CallForgeDiff.Name, CallForgeLog.Name:
		return kind == "pr" && ConfiguredProjectForgeReadsPullDetails(provider, operation)
	case CallForgeMerge.Name, CallForgeRerun.Name, CallForgeCancelAutoMerge.Name, CallForgeReady.Name:
		return kind == "pr" && ConfiguredProjectForgeRunsPullAction(provider, operation)
	case CallForgeApprove.Name, CallForgeRequestChanges.Name:
		return kind == "pr" && ConfiguredProjectReviewForge(provider, operation)
	default:
		return true
	}
}

// GitHubActionToolName identifies the MCP permission for the corresponding Work action.
func GitHubActionToolName(operation string) string {
	switch operation {
	case CallForgeComment.Name:
		return "add_issue_comment"
	case CallForgeIssue.Name:
		return "issue_read"
	case CallForgeIssues.Name:
		return "list_issues"
	case CallForgePulls.Name:
		return "list_pull_requests"
	case CallForgeChecks.Name:
		return "pull_request_checks"
	case CallForgeLabels.Name:
		return "list_labels"
	case CallForgeLabel.Name:
		return "set_labels"
	case CallForgeClose.Name:
		return "change_status"
	case CallForgeApprove.Name:
		return "approve_pull_request"
	case CallForgeRequestChanges.Name:
		return "request_pull_request_changes"
	case CallForgeAssign.Name:
		return "set_assignees"
	case CallForgeDiff.Name:
		return "pull_request_diff"
	case CallForgeLog.Name:
		return "pull_request_log"
	case CallForgeMerge.Name:
		return "merge_pull_request"
	case CallForgeRerun.Name:
		return "rerun_pull_request_checks"
	case CallForgeCancelAutoMerge.Name:
		return "cancel_pull_request_auto_merge"
	case CallForgeReady.Name:
		return "mark_pull_request_ready"
	case CallForgePriority.Name:
		return "set_priority"
	case CallForgeHold.Name:
		return "set_hold"
	case CallForgeAddChild.Name:
		return "add_sub_issue"
	case CallForgeBlockedBy.Name:
		return "set_blocked_by"
	case CallForgePlan.Name:
		return "read_plan"
	case CallForgeImage.Name:
		return "read_image"
	case CallForgeReleases.Name:
		return "list_releases"
	case CallForgeRelease.Name:
		return "get_release"
	default:
		return "pull_request_read"
	}
}
