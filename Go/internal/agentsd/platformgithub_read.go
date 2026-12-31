package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A project's GitHub reads (list, item, checks) are answered by the project leader (#10632):
// any machine of the project relays them with projects/leaderRead, and the leader reads with its
// own GitHub App connection. A leader without that connection reports no credential. No other
// machine's installation access is borrowed, and none is sent to the caller.

const githubConnector = "github"

// githubReadOperations are the operations the leader answers: the reads of the project's
// GitHub tools. A write is never relayed.
var githubReadOperations = []string{
	wire.CallForgeIssues.Name, wire.CallForgePulls.Name, wire.CallForgeIssue.Name, wire.CallForgePull.Name, wire.CallForgeChecks.Name,
}

// githubLeaderRead is the leader's reader for a project's GitHub reads: arguments are the read's
// request, as the caller built it. The leader holds the request to the action the read was
// checked under, reads the project's repository (the connector's, never the caller's), and
// checks the level again after taking its installation token.
func (d *Daemon) githubLeaderRead(ctx context.Context, operation string, arguments json.RawMessage) (json.RawMessage, error) {
	scope, _ := ctx.Value(platformScopeKey{}).(platformScope)
	check, _ := ctx.Value(platformCheckKey{}).(*wire.ConnectorActionCheck)
	if check == nil || !slices.Contains(githubReadOperations, operation) {
		return nil, errors.New("this GitHub read is unavailable")
	}
	use, ok := wire.GitHubActionScope(operation, arguments)
	if !ok || use.Operation.Writes || use.Operation != check.Action.Operation || deref(use.Item) != deref(check.Action.Item) {
		return nil, errors.New("the GitHub read does not match the action it was checked under")
	}
	entries, err := d.currentProjectMCP(scope.project)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(entries, func(entry wire.ProjectConnector) bool {
		return entry.Name == scope.connector && entry.Definition.Kind == githubConnector
	})
	if index < 0 {
		return nil, errors.New("the project has no such GitHub connector")
	}
	repository := entries[index].Definition.Endpoint
	if len(check.Containers) != 1 || !strings.EqualFold(check.Containers[0], repository) {
		return nil, errors.New("the GitHub read names another repository")
	}
	folder := d.githubProjectFolder(scope.project, repository)
	if folder == "" {
		return nil, fmt.Errorf("%w: this machine has no folder of the project's GitHub repository", ErrNoPlatformCredential)
	}
	if _, err := d.projectGitHubCredential(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoPlatformCredential, err)
	}
	target, err := d.projectGitHubToolTarget(ctx, folder)
	if err != nil {
		return nil, err
	}
	again := func(ctx context.Context) error {
		if level, err := d.projectActionLevel(ctx, check); err != nil || level != wire.ConnectorToolLevelAllow {
			return errors.New("the project GitHub approval changed before the read")
		}
		return nil
	}
	call := wire.ForgeProjectExecute{Project: scope.project, Repository: target.repo, Operation: operation, Request: arguments}
	result, err := d.runProjectForge(ctx, folder, target, &call, again)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

// githubProjectFolder is a folder on this machine in the project whose repository is repository.
func (d *Daemon) githubProjectFolder(project, repository string) string {
	for _, folder := range slices.Sorted(maps.Keys(d.projectFolders(project))) {
		if repo := d.folderRepo(folder); repo.forge == githubConnector && strings.EqualFold(repo.path, repository) {
			return folder
		}
	}
	return ""
}

// projectActionLevel asks the control plane the caller's level for the checked action.
func (d *Daemon) projectActionLevel(ctx context.Context, check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	if levelOf := d.platformReads.level; levelOf != nil {
		return levelOf(ctx, check)
	}
	return projectPollAsk[wire.ConnectorToolLevel](ctx, d, wire.CallProjectsCheckAction.Name, check)
}
