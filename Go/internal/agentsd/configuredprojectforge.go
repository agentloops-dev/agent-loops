package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/azureboardsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/azuredevopsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/bitbucketmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/jiramcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) executeConfiguredProjectForge(call *wire.ForgeProjectExecute) (any, error) {
	folders := d.foldersInProject(call.Project)
	if len(folders) == 0 {
		return nil, errors.New("this machine has no folder in the forge project")
	}
	entry, err := d.configuredProjectForgeEntry(call.Project, call.Target)
	if err != nil || call.Target.Container != call.Repository {
		return nil, errors.New("the project forge destination changed")
	}
	folder := folders[0]
	use := &projectMCPUse{project: call.Project, name: entry.Name, kind: entry.Definition.Kind, revision: entry.Revision,
		digest: projectMCPDigest(call.Project, entry)}
	action, ok := wire.ProjectForgeActionScope(entry.Definition.Kind, call.Operation, call.Request)
	if !ok || deref(call.Person) == "" {
		return nil, Invalid("Give an authorised project Work action.")
	}
	action.Kind, action.ID = "person", *call.Person
	check := func(ctx context.Context) error {
		if !d.projectMCPAllowed(use) {
			return errors.New("this machine's approval of the project forge connector changed")
		}
		request := wire.ConnectorActionCheck{Project: use.project, Connector: use.name, Revision: use.revision,
			Action: action, Containers: []string{call.Repository}}
		level, err := d.projectToolLevel(ctx, folder, wire.GitHubActionToolName(call.Operation), &request)
		if err != nil || level == wire.ConnectorToolLevelOff {
			return errors.New("the project grant does not cover this Work action")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(d.ctx, 25*time.Second)
	defer cancel()
	if err := check(ctx); err != nil {
		return nil, err
	}
	return d.runConfiguredProjectForge(ctx, folder, &entry.Definition, call, check)
}

func (d *Daemon) runConfiguredProjectForge(ctx context.Context, folder string, definition *wire.ProjectConnectorDefinition,
	call *wire.ForgeProjectExecute, check func(context.Context) error) (any, error) {
	forge, scope, err := d.scopedProjectForge(ctx, definition, folder)
	if err != nil {
		return nil, err
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	switch call.Operation {
	case wire.CallForgeIssues.Name, wire.CallForgePulls.Name:
		return d.projectForgeList(ctx, forge, scope, call)
	case wire.CallForgeIssue.Name, wire.CallForgePull.Name:
		return projectForgeItem(ctx, forge, call)
	case wire.CallForgeComment.Name:
		return d.configuredProjectForgeComment(ctx, forge, call, check)
	case wire.CallForgeLabels.Name, wire.CallForgeLabel.Name:
		return d.configuredProjectForgeLabels(ctx, forge, call, check)
	case wire.CallForgeClose.Name:
		return d.configuredProjectForgeClose(ctx, forge, call, check)
	case wire.CallForgeAssign.Name:
		return d.configuredProjectForgeAssign(ctx, forge, call, check)
	case wire.CallForgePriority.Name, wire.CallForgeHold.Name:
		return d.configuredProjectForgePlanField(ctx, forge, call, check)
	case wire.CallForgeAddChild.Name, wire.CallForgeBlockedBy.Name, wire.CallForgePlan.Name:
		return d.configuredProjectForgePlanWrite(ctx, forge, call, check)
	case wire.CallForgeImage.Name:
		return d.configuredProjectForgeImage(ctx, definition, call)
	case wire.CallForgeApprove.Name, wire.CallForgeRequestChanges.Name:
		return d.configuredProjectForgeReview(ctx, forge, call, check)
	case wire.CallForgeDiff.Name, wire.CallForgeLog.Name:
		return configuredProjectForgeReadPull(ctx, forge, call)
	case wire.CallForgeMerge.Name, wire.CallForgeRerun.Name, wire.CallForgeCancelAutoMerge.Name, wire.CallForgeReady.Name:
		return d.configuredProjectForgeRunPullAction(ctx, forge, call, check)
	case wire.CallForgeRelease.Name, wire.CallForgeReleases.Name:
		return configuredProjectForgeReleases(ctx, forge, scope, call, check)
	default:
		return nil, Invalid("That operation is unavailable for this project forge connection.")
	}
}

func configuredProjectForgeReadPull(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute) (any, error) {
	var request wire.ForgeLogRequest
	if json.Unmarshal(call.Request, &request) != nil || !wire.ConfiguredProjectForgeReadsPullDetails(forge.Name(), call.Operation) {
		return nil, Invalid("Give a supported project pull request read.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !ref.pr() || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return nil, Invalid("Give a pull request from the project's repository.")
	}
	if call.Operation == wire.CallForgeLog.Name {
		result, err := forge.Log(ctx, ref, strings.TrimSpace(deref(request.Check)))
		return result, forgeCannotErr(call.Operation, forge, err)
	}
	result, err := forge.Diff(ctx, ref)
	return result, forgeCannotErr(call.Operation, forge, err)
}

func (d *Daemon) configuredProjectForgeAssign(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var request wire.ForgeAssignRequest
	if json.Unmarshal(call.Request, &request) != nil || !wire.ConfiguredProjectAssignmentForge(forge.Name()) {
		return wire.ForgeDone{}, Invalid("Give an assignment request for a supported project forge.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give an item from the project's repository.")
	}
	add, remove, err := forgeAssigneeChanges(&request)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the item")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	if err := forge.SetAssignees(ctx, ref, add, remove); err != nil {
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it changed the assignees")
	}
	d.forgeWrote()
	return wire.ForgeDone{}, nil
}

// configuredProjectForgePlan reads an issue's plan (its children in steps) on the project's connector.
// Only the project repository's issues are in it: a child or a blocker from another repository is left out,
// so the read shows nothing that the grant does not cover. A standing epic's plan reads a query across
// repositories, so it is refused.
func configuredProjectForgePlan(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute) (wire.ForgePlan, error) {
	var request wire.ForgePlanRequest
	if json.Unmarshal(call.Request, &request) != nil || !wire.ConfiguredProjectPlanReadForge(forge.Name()) {
		return wire.ForgePlan{}, Invalid("Give a project forge plan request.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || ref.pr() || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgePlan{}, Invalid("Give an issue from the project's repository.")
	}
	answer, err := forge.Plan(ctx, ref)
	if err != nil {
		return wire.ForgePlan{}, forgeCannotErr(call.Operation, forge, err)
	}
	if answer.epic.Node.Ref != request.Node.Ref {
		return wire.ForgePlan{}, errors.New("the forge could not verify the item")
	}
	if answer.epic.Standing != nil && *answer.epic.Standing {
		return wire.ForgePlan{}, Invalid("A standing epic's plan reads outside the project's repository.")
	}
	inScope := func(node *wire.LineageNode) bool { return wire.ProjectForgeNodeInScope(node, forge.Name(), call.Repository) }
	children := make([]planChild, 0, len(answer.children))
	for i := range answer.children {
		child := answer.children[i]
		if !inScope(&child.item.Node) {
			continue
		}
		child.blockedBy = slices.DeleteFunc(slices.Clone(child.blockedBy), func(b planRef) bool { return !inScope(&b.node) })
		children = append(children, child)
	}
	return planOf(&answer.epic, children, false), nil
}

// configuredProjectForgePlanField sets an issue's priority or on hold after the grant check.
// The item is read first, so a number from another repository cannot stand in for the project's issue.
func (d *Daemon) configuredProjectForgePlanField(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var node wire.LineageNode
	var priority string
	var on bool
	if call.Operation == wire.CallForgePriority.Name {
		var request wire.ForgePriorityRequest
		if json.Unmarshal(call.Request, &request) != nil {
			return wire.ForgeDone{}, Invalid("Give a project forge priority request.")
		}
		node, priority = request.Node, deref(request.Priority)
		if priority != "" && !slices.Contains(planPriorities, priority) {
			return wire.ForgeDone{}, Invalid("%q is not a supported priority", priority)
		}
	} else {
		var request wire.ForgeHoldRequest
		if json.Unmarshal(call.Request, &request) != nil {
			return wire.ForgeDone{}, Invalid("Give a project forge hold request.")
		}
		node, on = request.Node, request.On
	}
	ref, ok := forge.Owns(node)
	if !ok || !wire.ConfiguredProjectPlanFieldForge(forge.Name()) || ref.pr() || !wire.ProjectForgeNodeInScope(&node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give an issue from the project's repository.")
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the item")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	if call.Operation == wire.CallForgePriority.Name {
		err = forge.SetPriority(ctx, ref, priority)
	} else {
		err = forge.SetHold(ctx, ref, on)
	}
	if err != nil {
		var refused *forgeCannot
		if errors.As(err, &refused) {
			return wire.ForgeDone{}, forgeCannotErr(call.Operation, forge, err)
		}
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it changed the item")
	}
	d.forgeWrote()
	return wire.ForgeDone{}, nil
}

func (d *Daemon) configuredProjectForgeClose(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var request wire.ForgeCloseRequest
	if json.Unmarshal(call.Request, &request) != nil {
		return wire.ForgeDone{}, Invalid("Give a project forge status request.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give an item from the project's repository.")
	}
	closed, transition, reason, err := forgeCloseArguments(&request)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	if !closed && transition != "" {
		return wire.ForgeDone{}, Invalid("Choose either reopen or a status transition.")
	}
	if reason == wire.ForgeCloseReasonNotPlanned {
		return wire.ForgeDone{}, Invalid("This project connector does not support closing an item as not planned.")
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the item")
	}
	action := wire.ForgeActionClose
	switch {
	case transition != "":
		action = wire.ForgeActionTransition
		if !slices.ContainsFunc(item.Transitions, func(option wire.ForgeTransition) bool { return option.ID == transition }) {
			return wire.ForgeDone{}, Invalid("Choose a status the item can move to.")
		}
	case !closed:
		action = wire.ForgeActionReopen
	}
	if !slices.Contains(forge.Caps().itemActions(item), action) {
		return wire.ForgeDone{}, Invalid("This status change is unavailable for the item.")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	if err := forge.SetState(ctx, ref, closed, transition); err != nil {
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it changed the status")
	}
	d.forgeWrote()
	return wire.ForgeDone{}, nil
}

func (d *Daemon) configuredProjectForgeLabels(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (any, error) {
	var request wire.ForgeLabelRequest
	if json.Unmarshal(call.Request, &request) != nil {
		return nil, Invalid("Give a project forge label request.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return nil, Invalid("Give an item from the project's repository.")
	}
	if call.Operation == wire.CallForgeLabels.Name {
		labels, err := forge.Labels(ctx, ref)
		return wire.ForgeLabels{Labels: labels}, err
	}
	add, remove, err := forgeLabelChanges(&request)
	if err != nil {
		return nil, err
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref {
		return nil, errors.New("the forge could not verify the item")
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	if err := forge.SetLabels(ctx, ref, add, remove); err != nil {
		return nil, errors.New("the forge did not confirm whether it changed the labels")
	}
	d.forgeWrote()
	return wire.ForgeDone{}, nil
}

func (d *Daemon) configuredProjectForgeEntry(project string, target *wire.ConnectorActionTarget) (*wire.ProjectConnector, error) {
	entries, err := d.currentProjectMCP(project)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entry := &entries[i]
		if entry.TopicId != nil && string(*entry.TopicId) == target.Account && entry.Definition.Kind == target.Provider &&
			wire.ConfiguredProjectForgeContainer(entry.Definition.Kind, entry.Definition.Endpoint) == target.Container {
			return entry, nil
		}
	}
	return nil, errors.New("the project forge connector is unavailable")
}

func (d *Daemon) scopedProjectForge(ctx context.Context, settings *wire.ProjectConnectorDefinition, folder string) (Forge, forgeScope, error) {
	secrets := d.secrets()
	value := strings.TrimSpace(secrets[settings.UserSecret])
	missing := errors.New("this machine does not have the registered forge credential")
	if value == "" || d.secretIsSealed("", settings.UserSecret) {
		return nil, nil, missing
	}
	token := func() string { return value }
	server := deref(settings.Server)
	// Keep the provider's configured spelling for requests. Ref topics use lower case.
	repository := settings.Endpoint
	paths := []string{repository}
	locations := map[string]string{strings.ToLower(repository): folder}
	defaultRepo := func(context.Context) (string, error) { return repository, nil }
	emailName := deref(settings.IdentitySecret)
	email := strings.TrimSpace(secrets[emailName])
	if emailName != "" && (email == "" || d.secretIsSealed("", emailName)) {
		return nil, nil, missing
	}
	switch settings.Kind {
	case "gitlab":
		client := gitlabmcp.NewRealGitLab(server, token, defaultRepo)
		return gitlabForge{d: d, scoped: client, folder: folder, repository: repository}, gitlabScope{root: client.Base, projects: paths, folderOf: locations}, nil
	case "forgejo":
		client := forgejomcp.NewRealForgejo(server, token, defaultRepo)
		return forgejoForge{d: d, scoped: client, folder: folder, repository: repository}, forgejoScope{root: client.Base, repos: paths, folderOf: locations}, nil
	case "bitbucket":
		client := bitbucketmcp.NewRealBitbucket(server, token, func() string { return email }, defaultRepo)
		return bitbucketForge{d: d, scoped: client, folder: folder, repository: repository}, bitbucketScope{root: client.Base, repos: paths, folderOf: locations}, nil
	case "azuredevops":
		client := azuredevopsmcp.NewRealAzureDevOps(server, token, defaultRepo)
		return azureDevOpsForge{d: d, scoped: client, folder: folder, repository: repository}, azureDevOpsScope{root: client.Base, repos: paths, folderOf: locations}, nil
	case "azureboards":
		client := azureboardsmcp.NewRealBoards(server, token, defaultRepo)
		return azureBoardsForge{d: d, scoped: client, folder: folder, project: repository}, boardsScope{issues: true, projects: paths, projectFolder: locations}, nil
	case "jira":
		client := jiramcp.NewRealJira(func() jiramcp.Auth { return jiramcp.TokenAuth(server, email, value) })
		return jiraForge{d: d, scoped: client, folder: folder}, jiraScope{issues: true, projects: paths, projectFolder: map[string]string{strings.ToUpper(repository): folder}}, nil
	case "linear":
		workspace, team, _ := strings.Cut(repository, "/")
		client := linearmcp.NewRealLinear("", token)
		if err := client.VerifyProjectWorkspace(ctx, workspace); err != nil {
			return nil, nil, err
		}
		team = strings.ToUpper(team)
		return linearForge{d: d, scoped: client, folder: folder}, linearScope{issues: true, teams: []string{team}, teamFolder: map[string]string{team: folder}}, nil
	default:
		return nil, nil, Invalid("This forge does not have a project Work connector.")
	}
}

func (d *Daemon) configuredProjectForgeComment(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var request wire.ForgeCommentRequest
	if json.Unmarshal(call.Request, &request) != nil {
		return wire.ForgeDone{}, Invalid("Give a project forge comment request.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give an item from the project's repository.")
	}
	body := strings.TrimSpace(request.Body)
	if body == "" || len(body) > forgeCommentMost {
		return wire.ForgeDone{}, Invalid("Give a comment of 1 to %d bytes.", forgeCommentMost)
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the item")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	result, err := forge.Comment(ctx, ref, body)
	if err != nil {
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it posted the comment")
	}
	d.forgeWrote()
	return result, nil
}
