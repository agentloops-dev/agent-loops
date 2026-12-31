package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/connectorroute"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/google/go-github/v92/github"
)

const (
	gitHubWebhookBase      = "/v1/platform/github/"
	gitHubWebhookMostBytes = 2 << 20
)

func (s *Service) serveGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		plain(w, http.StatusMethodNotAllowed, "Use POST for GitHub webhook deliveries.\n")
		return
	}
	if !s.cfg.ProjectEvents {
		plain(w, http.StatusServiceUnavailable, "Project event transport is unavailable.\n")
		return
	}
	signature := r.Header.Get(github.SHA256SignatureHeader)
	if !strings.HasPrefix(signature, "sha256=") || len(signature) != len("sha256=")+64 {
		plain(w, http.StatusForbidden, "A GitHub signature is required.\n")
		return
	}

	hook := strings.TrimPrefix(r.URL.Path, gitHubWebhookBase)
	ctx := r.Context()
	installation, err := s.readGitHubPlatformInstallation(ctx, hook)
	if err != nil {
		plain(w, http.StatusServiceUnavailable, "GitHub connections are unavailable.\n")
		return
	}
	if installation == nil {
		plain(w, http.StatusForbidden, "The GitHub delivery could not be verified.\n")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gitHubWebhookMostBytes))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			plain(w, http.StatusRequestEntityTooLarge, "The GitHub delivery is too large.\n")
		} else {
			plain(w, http.StatusBadRequest, "The GitHub delivery could not be read.\n")
		}
		return
	}
	secret, err := s.users.OpenFor(ctx, installation.Verification, []byte(gitHubPlatformKey(hook)))
	if err != nil {
		plain(w, http.StatusServiceUnavailable, "The GitHub verification secret is unavailable.\n")
		return
	}
	if github.ValidateSignature(signature, body, secret) != nil {
		plain(w, http.StatusForbidden, "The GitHub delivery could not be verified.\n")
		return
	}
	kind := github.WebHookType(r)
	if kind != "pull_request" && kind != "installation" && kind != "installation_repositories" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	decoded, err := github.ParseWebHook(kind, body)
	if err != nil {
		plain(w, http.StatusBadRequest, "The GitHub delivery could not be read.\n")
		return
	}
	if kind != "pull_request" {
		if err := s.updateGitHubPlatformAccess(ctx, hook, installation, decoded); err != nil {
			plain(w, http.StatusServiceUnavailable, "The GitHub installation change could not be committed.\n")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pr, ok := decoded.(*github.PullRequestEvent)
	if !ok || pr.GetInstallation().GetID() != installation.Installation ||
		pr.GetOrganization().GetID() != installation.Owner || !installation.includes(pr.GetRepo().GetID()) {
		plain(w, http.StatusForbidden, "The repository is outside this GitHub installation.\n")
		return
	}
	event, ok, err := githubmcp.ProjectPullRequestOpened(ctx, pr, s.authorWrite.With(s.askGitHubAuthorWrite(hook, installation, pr.GetRepo().GetFullName())))
	if err != nil {
		// Refuse what could not be checked: a stranger's pull request must not reach the project.
		s.cfg.Logger.Warn("GitHub pull request refused: its author's access could not be checked",
			"hook", hook, "repository", pr.GetRepo().GetID(), "number", pr.GetPullRequest().GetNumber(),
			"author", pr.GetPullRequest().GetUser().GetLogin(), "association", pr.GetPullRequest().GetAuthorAssociation(), "error", err)
		plain(w, http.StatusServiceUnavailable, "The pull request author's access could not be checked.\n")
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.routeGitHubOccurrence(ctx, hook, pr.GetRepo().GetID(), event); err != nil {
		plain(w, http.StatusServiceUnavailable, "The GitHub delivery could not be committed.\n")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// askGitHubAuthorWrite asks the installation's executor machine, which has the App's key,
// whether login can write to the repository (#10701). The control plane has no App key.
func (s *Service) askGitHubAuthorWrite(hook string, installation *gitHubPlatformInstallation, repository string) githubmcp.CanWrite {
	return func(ctx context.Context, repo int64, login string) (bool, error) {
		host := installation.Executor
		if host == "" || !s.router.Reaches(host) {
			return false, errors.New("the GitHub App's executor machine is not connected")
		}
		request, err := json.Marshal(githubmcp.AuthorWriteRequest{Hook: hook, Login: login})
		if err != nil {
			return false, err
		}
		target := wire.GitHubConnectorTarget(installation.Installation, repo)
		answer := s.askProjectForge(ctx, host, &wire.ForgeProjectExecute{
			Repository: repository, Operation: githubmcp.AuthorWriteOperation, Target: &target, Request: request,
		})
		if answer == nil {
			return false, errors.New("the GitHub App's executor machine did not answer")
		}
		if len(answer.Error) != 0 {
			return false, fmt.Errorf("the GitHub App's executor machine refused: %s", answer.Error)
		}
		var write githubmcp.AuthorWriteAnswer
		if json.Unmarshal(answer.Result, &write) != nil {
			return false, errors.New("the GitHub App's executor machine gave no answer about the author")
		}
		return write.Write, nil
	}
}

// gitHubAuthorWriteForPeer passes a copy's author check to the executor machine this copy
// holds, when the hook's installation names that machine and includes the repository.
func (s *Service) gitHubAuthorWriteForPeer(ctx context.Context, host string, call *wire.ForgeProjectExecute) (any, bool) {
	var request githubmcp.AuthorWriteRequest
	if call.Target == nil || json.Unmarshal(call.Request, &request) != nil {
		return nil, false
	}
	installation, err := s.readGitHubPlatformInstallation(ctx, request.Hook)
	if err != nil || installation == nil || installation.Executor != host {
		return nil, false
	}
	repo, err := strconv.ParseInt(call.Target.Container, 10, 64)
	if err != nil || !installation.includes(repo) || *call.Target != wire.GitHubConnectorTarget(installation.Installation, repo) {
		return nil, false
	}
	answer := s.router.Ask(host, wire.CallForgeExecuteProject.Name, call, fanPatience)
	return answer, answer != nil
}

func (s *Service) routeGitHubOccurrence(ctx context.Context, hook string, repo int64, event wire.MCPOccurrence) error {
	return s.routePlatformOccurrence(ctx, gitHubPlatformConnection(hook), strconv.FormatInt(repo, 10), event, nil)
}

type platformHistoryReceiver func(*records.Project, wire.VerifiedEventTopicId) error

func (s *Service) routePlatformOccurrence(ctx context.Context, connection, source string, event wire.MCPOccurrence, receive platformHistoryReceiver) error {
	directory, _, err := s.readProjectEventDirectory(ctx)
	if err != nil {
		return err
	}
	identity, _ := json.Marshal([2]string{connection, source})
	topicID := directory.Topics[string(identity)]
	if topicID == "" {
		return nil
	}
	topic := "urn:agentloops:topic:" + directory.Organisation + ":" + topicID
	verified := connectorroute.Source{Organisation: directory.Organisation, Connection: connection, ID: source, Active: true}
	// Read the store's current index so an accepted webhook cannot miss a route
	// just registered by a different replica.
	entries, err := s.cfg.Store.List(ctx, records.ProjectsPrefix)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		project := strings.TrimSuffix(strings.TrimPrefix(entry.Key, records.ProjectsPrefix), ".json")
		if !wire.ValidProjectID(project) {
			continue
		}
		current, err := s.readEventProject(ctx, project)
		if err != nil {
			return err
		}
		if !allowsPlatformEvent(current, verified, topic) {
			continue
		}
		if event.Name == googlechatmcp.AnswerEvent && !s.matchesPlatformChatQuestion(current, connection, wire.VerifiedEventTopicId(topic), &event) {
			continue
		}
		allowed, err := s.platformActorAllowed(ctx, current, connection, &event)
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		if err := s.commitPlatformEvent(ctx, project, verified, topic, event, receive); err != nil {
			return err
		}
	}
	return nil
}

func allowsPlatformEvent(project *records.Project, source connectorroute.Source, topic string) bool {
	if project == nil || project.IsRemoved() || project.Events == nil {
		return false
	}
	state := project.Events
	route := state.Routes[topic]
	return connectorroute.RouteAllowed(source, connectorroute.Route{
		Organisation: state.Organisation, ProjectOrganisation: state.Organisation,
		Connection: route.Connection, Source: route.Source, Project: project.ID, Active: route.Active,
	})
}

func (s *Service) commitPlatformEvent(ctx context.Context, project string, source connectorroute.Source, topic string, event wire.MCPOccurrence, receive platformHistoryReceiver) error {
	batch := wire.ProjectEventBatch{
		Scope:          wire.ProjectDeliveryScope{OrganisationId: source.Organisation, ProjectId: project},
		Source:         wire.ProjectEventSource{ConnectionId: source.Connection, TopicId: wire.VerifiedEventTopicId(topic)},
		SubscriptionId: "webhook:" + topic, BatchId: event.EventId, Events: []wire.MCPOccurrence{event},
	}
	data, err := json.Marshal(projectEventSegment{Batch: batch})
	if err != nil {
		return err
	}
	if len(data) > projectEventSegmentBytes {
		return fail(invalidParams, "The event envelope is too large.")
	}
	id := fmt.Sprintf("%x", sha256.Sum256(data))
	checkAdmission := func(current *records.Project) (bool, error) {
		if !allowsPlatformEvent(current, source, topic) {
			return false, nil
		}
		if event.Name == googlechatmcp.AnswerEvent && !s.matchesPlatformChatQuestion(current, source.Connection, batch.Source.TopicId, &event) {
			return false, nil
		}
		checkpoint := current.Events.Subscriptions[batch.SubscriptionId]
		if slices.Contains(checkpoint.Pending, id) || slices.Contains(checkpoint.Published, id) {
			return false, nil
		}
		if projectEventPendingCount(current.Events) >= projectEventMostPending {
			return false, fail(notPermitted, "The project event queue is full.")
		}
		return true, nil
	}
	if receive != nil {
		current, err := s.readEventProject(ctx, project)
		if err != nil {
			return err
		}
		admitted, err := checkAdmission(current)
		if err != nil || !admitted {
			return err
		}
		// The receiver writes idempotently. Wait for it outside the project
		// write lock, then check admission again before staging the event.
		if err := receive(current, wire.VerifiedEventTopicId(topic)); err != nil {
			return err
		}
	}
	return store.RetryConflicts(5, errors.New("project changed during platform event commit"), func() error {
		_, err := s.records.ChangeProject(ctx, project, func(current *records.Project) (*records.Project, error) {
			admitted, err := checkAdmission(current)
			if err != nil || !admitted {
				return nil, err
			}
			state := *current.Events
			checkpoint := state.Subscriptions[batch.SubscriptionId]
			if err := s.stageProjectEventSegment(ctx, id, data); err != nil {
				return nil, err
			}
			checkpoint.Topic, checkpoint.Head = topic, id
			checkpoint.Pending = append(slices.Clone(checkpoint.Pending), id)
			checkpoints := make(map[string]records.ProjectEventCheckpoint, len(state.Subscriptions)+1)
			for key, value := range state.Subscriptions {
				checkpoints[key] = value
			}
			checkpoints[batch.SubscriptionId] = checkpoint
			state.Subscriptions = checkpoints
			next := *current
			next.Events = &state
			return &next, nil
		})
		return err
	})
}

// Changes from GitHub can remove access. Adding a repository requires fresh
// verification on the organisation administrator's machine.
func (s *Service) updateGitHubPlatformAccess(ctx context.Context, hook string, installation *gitHubPlatformInstallation, change any) error {
	var disable bool
	var removed []*github.Repository
	switch change := change.(type) {
	case *github.InstallationEvent:
		if change.GetInstallation().GetID() != installation.Installation ||
			change.GetInstallation().GetAccount().GetID() != installation.Owner {
			return nil
		}
		disable = change.GetAction() == "suspend" || change.GetAction() == "deleted"
	case *github.InstallationRepositoriesEvent:
		if change.GetInstallation().GetID() != installation.Installation ||
			change.GetInstallation().GetAccount().GetID() != installation.Owner {
			return nil
		}
		if change.GetAction() == "removed" {
			removed = change.RepositoriesRemoved
		}
	}
	if !disable && len(removed) == 0 {
		return nil
	}
	key := gitHubPlatformKey(hook)
	return store.RetryConflicts(5, errors.New("GitHub connection changed during revocation"), func() error {
		object, err := s.cfg.Store.Get(ctx, key)
		if err != nil || object == nil {
			return err
		}
		var kept gitHubPlatformInstallation
		if len(object.Data) > gitHubPlatformRecordBytes || json.Unmarshal(object.Data, &kept) != nil {
			return errors.New("invalid GitHub platform connection record")
		}
		if kept.Installation != installation.Installation || kept.Owner != installation.Owner {
			return nil
		}
		if disable {
			kept.Active = false
		}
		kept.Repositories = slices.DeleteFunc(kept.Repositories, func(repository int64) bool {
			return slices.ContainsFunc(removed, func(item *github.Repository) bool { return item.GetID() == repository })
		})
		raw, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		_, err = s.cfg.Store.Put(ctx, key, raw, store.Matching(object.ETag))
		return err
	})
}

func (s *Service) platformActorAllowed(ctx context.Context, project *records.Project, connection string, occurrence *wire.MCPOccurrence) (bool, error) {
	var sender wire.ChannelSender
	var valid bool
	switch {
	case strings.HasPrefix(connection, "slack:"):
		sender, valid = slackmcp.PlatformSender(occurrence)
	case strings.HasPrefix(connection, "whatsapp:"):
		sender, valid = whatsappmcp.PlatformSender(occurrence)
	case strings.HasPrefix(connection, "project-googlechat:"):
		sender, valid = googlechatmcp.ProjectMessageSender(occurrence, "")
		if answer, ok := googlechatmcp.ProjectAnswer(occurrence, ""); ok {
			sender, valid = wire.ChannelSender{Channel: googlechatmcp.Provider, Identity: answer.Sender}, true
		}
	default:
		return true, nil
	}
	if !valid {
		return false, nil
	}
	linked, err := s.links.linked(ctx, sender)
	if err != nil || linked == nil || linked.User != project.Owner {
		return false, err
	}
	if strings.HasPrefix(connection, "project-googlechat:") || occurrence.Name == googlechatmcp.AnswerEvent {
		// A replay from before the link was approved cannot start work.
		at, err := time.Parse(time.RFC3339Nano, occurrence.Timestamp)
		return err == nil && !at.Before(linked.ApprovedAt.Time), nil
	}
	return true, nil
}

func (s *Service) platformEventSourceActive(ctx context.Context, route records.ProjectEventRoute) (bool, error) {
	if hook, slack := strings.CutPrefix(route.Connection, "slack:"); slack {
		app, _, err := s.readSlackPlatformApp(ctx, hook)
		return err == nil && route.Active && app != nil && app.Active && slices.Contains(app.Channels, route.Source), err
	}
	if hook, whatsapp := strings.CutPrefix(route.Connection, "whatsapp:"); whatsapp {
		endpoint, err := s.readWhatsAppPlatform(ctx, hook)
		return err == nil && route.Active && endpoint != nil && endpoint.PhoneNumber == route.Source, err
	}
	hook, github := strings.CutPrefix(route.Connection, "github:")
	if !github {
		return route.Active, nil
	}
	installation, err := s.readGitHubPlatformInstallation(ctx, hook)
	if err != nil {
		return false, err
	}
	repository, err := strconv.ParseInt(route.Source, 10, 64)
	return err == nil && route.Active && installation.includes(repository), nil
}
