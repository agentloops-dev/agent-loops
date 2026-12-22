package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	// store-bounds: kind=document; count=128 per control plane; size=32KiB; age=until-deleted; applied=on write
	gitHubPlatformPrefix           = "v1/platform-connectors/github/"
	gitHubPlatformMost             = 128
	gitHubPlatformRecordBytes      = 32 << 10
	gitHubPlatformRepositoriesMost = 512
)

type gitHubPlatformInstallation struct {
	Executor     string      `json:"executor,omitempty"`
	App          int64       `json:"app"`
	Installation int64       `json:"installation"`
	Owner        int64       `json:"owner"`
	Repositories []int64     `json:"repositories"`
	Active       bool        `json:"active"`
	Verification *kms.Sealed `json:"verification"`
}

func gitHubPlatformKey(hook string) string {
	return gitHubPlatformPrefix + strings.ToLower(hook) + ".json"
}

func gitHubPlatformConnection(hook string) string { return "github:" + strings.ToLower(hook) }

// registerGitHubPlatformInstallation accepts verified identifiers from an
// organisation administrator's machine. The API key and PEM stay on that machine.
func (s *Service) registerGitHubPlatformInstallation(ctx context.Context, admin, hook string, installation *gitHubPlatformInstallation, secret string) error {
	if !s.isAdmin(admin) || s.suspended(admin) {
		return fail(notPermitted, "Only an organisation admin can register a GitHub App.")
	}
	if !records.IsUUID(hook) || installation.App <= 0 || installation.Installation <= 0 ||
		installation.Owner <= 0 || len(installation.Repositories) == 0 ||
		len(installation.Repositories) > gitHubPlatformRepositoriesMost || secret == "" || len(secret) > 1024 {
		return fail(invalidParams, "Give the verified GitHub App, installation, owner, repositories and webhook secret.")
	}
	for _, repo := range installation.Repositories {
		if repo <= 0 {
			return fail(invalidParams, "Give a verified ID for each GitHub repository.")
		}
	}
	key := gitHubPlatformKey(hook)
	return store.RetryConflicts(5, errors.New("GitHub connection changed during registration"), func() error {
		return s.keepGitHubInstallation(ctx, key, installation, secret)
	})
}

func (s *Service) keepGitHubInstallation(ctx context.Context, key string, installation *gitHubPlatformInstallation, secret string) error {
	record, err := s.cfg.Store.Get(ctx, key)
	if err != nil {
		return err
	}
	next := *installation
	condition := store.Absent
	if record == nil {
		directory, err := s.cfg.Store.List(ctx, gitHubPlatformPrefix)
		if err != nil {
			return err
		}
		if len(directory) >= gitHubPlatformMost {
			return fail(invalidParams, "The control plane has too many GitHub connections.")
		}
		sealed, err := s.users.SealFor(ctx, []byte(secret), []byte(key))
		if err != nil {
			return fail(storeUnavailable, "The GitHub webhook verification secret could not be stored.")
		}
		next.Verification, next.Active = sealed, true
		next.Repositories = slices.Clone(installation.Repositories)
	} else {
		if len(record.Data) > gitHubPlatformRecordBytes || json.Unmarshal(record.Data, &next) != nil {
			return errors.New("invalid GitHub platform connection record")
		}
		if !next.Active || next.App != installation.App || next.Owner != installation.Owner ||
			next.Installation != installation.Installation {
			return fail(notPermitted, "This address is assigned to another GitHub installation or was revoked.")
		}
		if installation.Executor != "" {
			next.Executor = installation.Executor
		}
		condition = store.Matching(record.ETag)
		next.Repositories = append(next.Repositories, installation.Repositories...)
	}
	slices.Sort(next.Repositories)
	next.Repositories = slices.Compact(next.Repositories)
	if len(next.Repositories) > gitHubPlatformRepositoriesMost {
		return fail(invalidParams, "The GitHub installation has too many registered repositories.")
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(raw) > gitHubPlatformRecordBytes {
		return fail(invalidParams, "The GitHub connection record is too large.")
	}
	_, err = s.cfg.Store.Put(ctx, key, raw, condition)
	return err
}

func (s *Service) readGitHubPlatformInstallation(ctx context.Context, hook string) (*gitHubPlatformInstallation, error) {
	if !records.IsUUID(hook) {
		return nil, nil
	}
	object, err := s.cfg.Store.Get(ctx, gitHubPlatformKey(hook))
	if err != nil || object == nil {
		return nil, err
	}
	var installation gitHubPlatformInstallation
	if len(object.Data) > gitHubPlatformRecordBytes || json.Unmarshal(object.Data, &installation) != nil ||
		installation.Verification == nil {
		return nil, errors.New("invalid GitHub platform connection record")
	}
	if !installation.Active {
		return nil, nil
	}
	return &installation, nil
}

func (s *Service) registerGitHubProjectRoute(ctx context.Context, user, project, hook string, repository int64) (string, error) {
	installation, err := s.readGitHubPlatformInstallation(ctx, hook)
	if err != nil {
		return "", err
	}
	if !installation.includes(repository) {
		return "", fail(notPermitted, "The GitHub connection does not cover this repository.")
	}
	return s.registerProjectEventRoute(ctx, user, project, gitHubPlatformConnection(hook), strconv.FormatInt(repository, 10))
}

func (installation *gitHubPlatformInstallation) includes(repository int64) bool {
	if installation == nil || repository <= 0 {
		return false
	}
	for _, approved := range installation.Repositories {
		if approved == repository {
			return true
		}
	}
	return false
}

func (s *Service) prepareGitHubPlatform(host string) (wire.GitHubPlatformSetup, error) {
	admin := s.ownerOf(host)
	if s.records.Host(host) == nil || !s.isAdmin(admin) || s.suspended(admin) {
		return wire.GitHubPlatformSetup{}, fail(notPermitted, "Only an organisation admin can register a GitHub App.")
	}
	if s.cfg.ProjectEventKafka == nil || s.cfg.SecretKeeper == "" || !strings.HasPrefix(s.origin, "https://") {
		return wire.GitHubPlatformSetup{}, fail(storeUnavailable, "Set up the project event transport, secret keeper and HTTPS before connecting GitHub.")
	}
	hook := strings.ToLower(records.NewUUID())
	return wire.GitHubPlatformSetup{Hook: hook, WebhookUrl: s.origin + gitHubWebhookBase + hook}, nil
}

func (s *Service) registerGitHubPlatform(ctx context.Context, host string, request *wire.GitHubPlatformRegister) (wire.GitHubPlatformRoute, error) {
	var response wire.GitHubPlatformRoute
	admin := s.ownerOf(host)
	project, err := s.readEventProject(ctx, request.ProjectId)
	if err != nil {
		return response, err
	}
	if s.records.Host(host) == nil || !s.isAdmin(admin) || s.suspended(admin) || project == nil || project.Owner != admin {
		return response, fail(notPermitted, "Register the installation from the project's organisation admin.")
	}
	installation := gitHubPlatformInstallation{
		Executor: host, App: request.App, Installation: request.Installation, Owner: request.Owner, Repositories: request.Repositories,
	}
	if !installation.includes(request.Repository) {
		return response, fail(notPermitted, "The GitHub installation does not cover the selected repository.")
	}
	if err := s.registerGitHubPlatformInstallation(ctx, admin, request.Hook, &installation, request.WebhookSecret); err != nil {
		return response, err
	}
	repo := strings.ToLower(request.RepositoryName)
	if repo == "" || len(repo) > 256 || strings.Count(repo, "/") != 1 {
		return response, fail(invalidParams, "Give the verified GitHub repository name.")
	}
	response.TopicId, err = s.registerNamedProjectEventRoute(ctx, admin, request.ProjectId,
		gitHubPlatformConnection(request.Hook), strconv.FormatInt(request.Repository, 10), repo)
	if err == nil {
		s.projectsChanged(request.ProjectId, false)
	}
	return response, err
}

func (s *Service) gitHubPlatformAccess(ctx context.Context, host string, request wire.GitHubPlatformAccess) (wire.GitHubPlatformRoute, error) {
	var response wire.GitHubPlatformRoute
	project, err := s.readEventProject(ctx, request.ProjectId)
	if err != nil {
		return response, err
	}
	if s.records.Host(host) == nil || project == nil || project.Events == nil ||
		!s.canHearProjectEvents(host, project, project.Events.Organisation) {
		return response, fail(notPermitted, "The machine cannot use this project's GitHub connection.")
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return response, err
	}
	if !folders[project.ID] {
		return response, fail(notPermitted, "The machine has no registered folder in the project.")
	}
	installation, err := s.readGitHubPlatformInstallation(ctx, request.Hook)
	if err != nil {
		return response, err
	}
	if !installation.includes(request.Repository) {
		return response, fail(notPermitted, "The GitHub installation does not cover this repository.")
	}
	connection, source := gitHubPlatformConnection(request.Hook), strconv.FormatInt(request.Repository, 10)
	for topic, route := range project.Events.Routes {
		if route.Active && route.Connection == connection && route.Source == source {
			target := wire.GitHubConnectorTarget(installation.Installation, request.Repository)
			answer := wire.GitHubPlatformRoute{TopicId: topic, Target: &target}
			if request.Action != nil {
				if installation.Executor != host && request.Action.Kind == "person" {
					return response, fail(notPermitted, "This machine is not the project's GitHub Work executor.")
				}
				level := s.gitHubProjectActionLevel(project, host, &route, target, request.Action)
				answer.Level = &level
			}
			return answer, nil
		}
	}
	return response, fail(notPermitted, "The repository has no active GitHub route in this project.")
}
