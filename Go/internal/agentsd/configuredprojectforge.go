package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/bitbucketmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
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
	forge, scope := d.scopedProjectForge(definition, folder)
	if forge == nil {
		return nil, errors.New("this machine does not have the registered forge credential")
	}
	switch call.Operation {
	case wire.CallForgeIssues.Name, wire.CallForgePulls.Name:
		return d.projectForgeList(ctx, forge, scope, call)
	case wire.CallForgeIssue.Name, wire.CallForgePull.Name:
		return projectForgeItem(ctx, forge, call)
	case wire.CallForgeComment.Name:
		return d.configuredProjectForgeComment(ctx, forge, call, check)
	default:
		return nil, Invalid("That operation is unavailable for this project forge connection.")
	}
}

func (d *Daemon) configuredProjectForgeEntry(project string, target *wire.ConnectorActionTarget) (*wire.ProjectConnector, error) {
	entries, err := d.currentProjectMCP(project)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entry := &entries[i]
		if entry.TopicId != nil && string(*entry.TopicId) == target.Account && entry.Definition.Kind == target.Provider &&
			strings.EqualFold(entry.Definition.Endpoint, target.Container) {
			return entry, nil
		}
	}
	return nil, errors.New("the project forge connector is unavailable")
}

func (d *Daemon) scopedProjectForge(settings *wire.ProjectConnectorDefinition, folder string) (Forge, forgeScope) {
	secrets := d.secrets()
	value := strings.TrimSpace(secrets[settings.UserSecret])
	if value == "" || d.secretIsSealed("", settings.UserSecret) {
		return nil, nil
	}
	token := func() string { return value }
	server := deref(settings.Server)
	// Keep the provider's configured spelling for requests. Ref topics use lower case.
	repository := settings.Endpoint
	paths := []string{repository}
	locations := map[string]string{strings.ToLower(repository): folder}
	defaultRepo := func(context.Context) (string, error) { return repository, nil }
	switch settings.Kind {
	case "gitlab":
		client := gitlabmcp.NewRealGitLab(server, token, defaultRepo)
		return gitlabForge{d: d, scoped: client, folder: folder, repository: repository}, gitlabScope{root: client.Base, projects: paths, folderOf: locations}
	case "forgejo":
		client := forgejomcp.NewRealForgejo(server, token, defaultRepo)
		return forgejoForge{d: d, scoped: client, folder: folder, repository: repository}, forgejoScope{root: client.Base, repos: paths, folderOf: locations}
	case "bitbucket":
		emailName := deref(settings.IdentitySecret)
		email := strings.TrimSpace(secrets[emailName])
		if emailName != "" && (email == "" || d.secretIsSealed("", emailName)) {
			return nil, nil
		}
		client := bitbucketmcp.NewRealBitbucket(server, token, func() string { return email }, defaultRepo)
		return bitbucketForge{d: d, scoped: client, folder: folder, repository: repository}, bitbucketScope{root: client.Base, repos: paths, folderOf: locations}
	default:
		return nil, nil
	}
}

func (d *Daemon) configuredProjectForgeComment(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var request wire.ForgeCommentRequest
	if json.Unmarshal(call.Request, &request) != nil {
		return wire.ForgeDone{}, Invalid("Give a project forge comment request.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || ref.Repo != call.Repository {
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
