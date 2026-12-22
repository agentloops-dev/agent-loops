package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (s *Service) postProjectChatQuestionReport(ctx context.Context, host string, raw json.RawMessage) error {
	request, err := require[wire.ProjectChatQuestionPost](raw, "ProjectChatQuestionPost")
	if err != nil {
		return err
	}
	return s.postProjectChatQuestion(ctx, host, &request)
}

const (
	projectChatQuestionsMost = 64
	projectChatQuestionLife  = 24 * time.Hour
)

func (s *Service) postProjectChatQuestion(ctx context.Context, host string, post *wire.ProjectChatQuestionPost) error {
	if s.cfg.ProjectEventKafka == nil {
		return fail(notPermitted, "The project event broker is unavailable.")
	}
	if !wire.ValidProjectID(post.Scope.ProjectId) || post.Scope.OrganisationId == "" || post.TopicId.Organisation() != post.Scope.OrganisationId ||
		!records.IsUUID(string(post.Question.Session)) || post.Caller.ID != string(post.Question.Session) ||
		!validProjectChatQuestion(post) {
		return fail(invalidParams, "Give the project question, original session and provider references.")
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil {
		return err
	}
	if !folders[post.Scope.ProjectId] {
		return fail(notPermitted, "This machine has no registered folder in the project.")
	}
	err = store.RetryConflicts(5, errors.New("the project question changed"), func() error {
		_, err := s.records.ChangeProject(ctx, post.Scope.ProjectId, func(project *records.Project) (*records.Project, error) {
			return s.updateProjectChatQuestion(ctx, project, host, post)
		})
		return err
	})
	if err != nil || post.Message == nil {
		return err
	}
	return s.replayProjectChatAnswer(ctx, post.Scope, post.Question.ID)
}

func validProjectChatQuestion(post *wire.ProjectChatQuestionPost) bool {
	switch post.Provider {
	case googlechatmcp.Provider:
		return googlechatmcp.ValidProjectQuestion(post.Question.ID, post.Space, post.Thread, post.Message, post.Options)
	case whatsappmcp.Provider:
		return whatsappmcp.ValidProjectQuestion(post.Question.ID, post.Space, post.Thread, post.Message, post.Options)
	case slackmcp.Provider:
		return slackmcp.ValidProjectQuestion(post.Question.ID, post.Space, post.Thread, post.Message, post.Options)
	default:
		return false
	}
}

func (s *Service) updateProjectChatQuestion(ctx context.Context, project *records.Project, host string, post *wire.ProjectChatQuestionPost) (*records.Project, error) {
	if !s.canHearProjectEvents(host, project, post.Scope.OrganisationId) {
		return nil, fail(notPermitted, "This machine cannot ask a question in this project.")
	}
	destination, route := projectChatQuestionDestination(project, post)
	if destination == nil {
		return nil, fail(notPermitted, "The project question's connector changed.")
	}
	state := *project.Events
	question, found := state.ChatQuestions[post.Question.ID]
	now := s.now()
	if found && now.Before(question.ExpiresAt) {
		if !sameProjectChatQuestion(&question, host, post) {
			return nil, fail(notPermitted, "The question belongs to another post.")
		}
		if post.Message == nil || question.Post.Message != nil {
			if post.Message != nil && (deref(question.Post.Message) != *post.Message || deref(question.Post.Thread) != deref(post.Thread)) {
				return nil, fail(notPermitted, "The question already has a provider message.")
			}
			return nil, nil
		}
		question.Post.Message, question.Post.Thread = post.Message, post.Thread
		if answer := question.Answer; answer != nil {
			ref, valid := projectChatAnswer(route.Connection, answer)
			if !valid || !matchesProjectChatAnswer(&question.Post, &ref) {
				question.Answer = nil
			}
		}
	} else {
		if post.Message != nil || !s.projectChatQuestionGranted(ctx, project, host, destination, &route, post) {
			return nil, fail(notPermitted, "The original session has no grant to post this question.")
		}
		question = records.ProjectChatQuestion{Post: *post, Machine: host, ExpiresAt: now.Add(projectChatQuestionLife)}
	}
	state.ChatQuestions = maps.Clone(state.ChatQuestions)
	if state.ChatQuestions == nil {
		state.ChatQuestions = map[string]records.ProjectChatQuestion{}
	}
	maps.DeleteFunc(state.ChatQuestions, func(_ string, q records.ProjectChatQuestion) bool { return !now.Before(q.ExpiresAt) })
	if len(state.ChatQuestions) >= projectChatQuestionsMost && !found {
		return nil, fail(invalidParams, "This project has too many open chat questions.")
	}
	state.ChatQuestions[post.Question.ID] = question
	next := *project
	next.Events = &state
	return &next, nil
}

func projectChatQuestionDestination(project *records.Project, post *wire.ProjectChatQuestionPost) (*wire.ConnectorActionDestination, records.ProjectEventRoute) {
	route := project.Events.Routes[string(post.TopicId)]
	var dest *wire.ConnectorActionDestination
	switch post.Provider {
	case googlechatmcp.Provider:
		dest = projectGoogleChatDestination(project, post.Connector)
		if dest == nil || dest.Target.Account != string(post.TopicId) || dest.Target.Container != post.Space {
			return nil, route
		}
	case whatsappmcp.Provider:
		dest, _ = projectWhatsAppDestination(project, post.Connector)
		if dest == nil {
			return nil, route
		}
		_, number, ok := whatsappmcp.ParseProjectEndpoint(dest.Target.Account)
		if !ok || route.Source != number {
			return nil, route
		}
	case slackmcp.Provider:
		dest, _ = projectSlackDestination(project, post.Connector)
		if dest == nil || dest.Target.Container != post.Space || route.Source != dest.Target.Account+"/"+dest.Target.Container {
			return nil, route
		}
	}
	if dest == nil || dest.Connection != route.Connection || !route.Active || dest.Revision != post.Revision {
		return nil, route
	}
	return dest, route
}

func sameProjectChatQuestion(q *records.ProjectChatQuestion, host string, post *wire.ProjectChatQuestionPost) bool {
	original := &q.Post
	sameThread := deref(original.Thread) == deref(post.Thread) ||
		original.Provider != whatsappmcp.Provider && original.Thread == nil && post.Message != nil
	return q.Machine == host && original.Scope == post.Scope && original.TopicId == post.TopicId &&
		original.Connector == post.Connector && original.Provider == post.Provider && original.Revision == post.Revision && original.Question == post.Question &&
		original.Caller.Kind == post.Caller.Kind && deref(original.Caller.Run) == deref(post.Caller.Run) &&
		original.Space == post.Space && sameThread &&
		slices.Equal(original.Options, post.Options)
}

func (s *Service) projectChatQuestionGranted(ctx context.Context, project *records.Project, host string, dest *wire.ConnectorActionDestination,
	route *records.ProjectEventRoute, post *wire.ProjectChatQuestionPost) bool {
	action := post.Caller
	action.Operation = wire.ConnectorActionOperation{Name: googlechatmcp.ProjectAskQuestion, Writes: true}
	action.Item = post.Thread
	if post.Thread != nil {
		action.Operation.Name = googlechatmcp.ProjectAskThread
	}
	check := wire.ConnectorActionCheck{Project: project.ID, Connector: post.Connector, Revision: post.Revision, Action: action, Containers: []string{post.Space}}
	if post.Provider == whatsappmcp.Provider {
		check.Containers = []string{route.Source, post.Space}
		check.Action.Operation.Name = whatsappmcp.ProjectAskQuestion
		if post.Thread != nil {
			check.Action.Operation.Name = whatsappmcp.ProjectAskReply
		}
		level, err := s.projectWhatsAppGrantLevel(ctx, project, host, &check, dest, route)
		return err == nil && (level == wire.ConnectorToolLevelAsk || level == wire.ConnectorToolLevelAllow)
	}
	if post.Provider == slackmcp.Provider {
		if active, err := s.platformEventSourceActive(ctx, *route); err != nil || !active {
			return false
		}
		check.Action.Operation.Name = slackmcp.ProjectAskQuestion
		if post.Thread != nil {
			check.Action.Operation.Name = slackmcp.ProjectAskThread
		}
	}
	level := s.projectMessagingGrantLevel(project, host, &check, dest)
	return level == wire.ConnectorToolLevelAsk || level == wire.ConnectorToolLevelAllow
}

func liveProjectChatQuestion(project *records.Project, scope wire.ProjectDeliveryScope, id string, now time.Time) (records.ProjectChatQuestion, bool) {
	if project == nil || project.IsRemoved() || project.Events == nil || project.Events.Organisation != scope.OrganisationId {
		return records.ProjectChatQuestion{}, false
	}
	q, ok := project.Events.ChatQuestions[id]
	if !ok || q.Post.Scope != scope || !now.Before(q.ExpiresAt) {
		return records.ProjectChatQuestion{}, false
	}
	destination, _ := projectChatQuestionDestination(project, &q.Post)
	return q, destination != nil
}

func (s *Service) changeProjectChatQuestion(ctx context.Context, scope wire.ProjectDeliveryScope, id string,
	update func(*records.ProjectChatQuestion) bool) error {
	return store.RetryConflicts(5, errors.New("the project question changed"), func() error {
		_, err := s.records.ChangeProject(ctx, scope.ProjectId, func(project *records.Project) (*records.Project, error) {
			q, ok := liveProjectChatQuestion(project, scope, id, s.now())
			if !ok || !update(&q) {
				return nil, nil
			}
			state := *project.Events
			state.ChatQuestions = maps.Clone(state.ChatQuestions)
			state.ChatQuestions[id] = q
			next := *project
			next.Events = &state
			return &next, nil
		})
		return err
	})
}

func (s *Service) bindProjectChatWait(ctx context.Context, host string, wait *wire.ProjectEventWait) (bool, error) {
	match := false
	err := s.changeProjectChatQuestion(ctx, wait.Scope, wait.ChatQuestion.ID, func(q *records.ProjectChatQuestion) bool {
		match = q.Machine == host && q.Post.TopicId == wait.TopicId && q.Post.Question == *wait.ChatQuestion &&
			(q.WaitID == "" || q.WaitID == wait.WaitId)
		if !match || q.WaitID == wait.WaitId {
			return false
		}
		q.WaitID = wait.WaitId
		return true
	})
	return match, err
}

func (s *Service) rememberProjectChatAnswer(ctx context.Context, event *projectEventRecord) error {
	ref, ok := projectChatAnswer(event.Routing.Connection, &event.Occurrence)
	if !ok {
		return nil
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: event.Routing.Organisation, ProjectId: event.Routing.Project}
	return s.changeProjectChatQuestion(ctx, scope, ref.Question, func(q *records.ProjectChatQuestion) bool {
		if q.Answer != nil || q.Post.TopicId != event.Routing.Topic || !matchesProjectChatAnswer(&q.Post, &ref) {
			return false
		}
		q.Answer = &event.Occurrence
		return true
	})
}

func projectChatAnswer(connection string, occurrence *wire.MCPOccurrence) (wire.ProjectChatAnswerReference, bool) {
	provider, _, _ := strings.Cut(connection, ":")
	switch provider {
	case googlechatmcp.ProjectProvider:
		return googlechatmcp.ProjectAnswer(occurrence, "")
	case whatsappmcp.Provider:
		return whatsappmcp.ProjectAnswer(occurrence, "")
	case slackmcp.Provider:
		return slackmcp.ProjectAnswer(occurrence)
	default:
		return wire.ProjectChatAnswerReference{}, false
	}
}

func (s *Service) matchesPlatformChatQuestion(project *records.Project, connection string, topic wire.VerifiedEventTopicId,
	occurrence *wire.MCPOccurrence) bool {
	ref, ok := projectChatAnswer(connection, occurrence)
	if !ok {
		return false
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: topic.Organisation(), ProjectId: project.ID}
	q, live := liveProjectChatQuestion(project, scope, ref.Question, s.now())
	return live && q.Post.TopicId == topic && project.Events.Routes[string(topic)].Source == ref.Source &&
		matchesProjectChatAnswer(&q.Post, &ref)
}

func matchesProjectChatAnswer(post *wire.ProjectChatQuestionPost, ref *wire.ProjectChatAnswerReference) bool {
	return post.Provider == ref.Provider &&
		post.Space == ref.Space && slices.Contains(post.Options, ref.Option) &&
		(post.Provider == whatsappmcp.Provider || post.Thread == nil || *post.Thread == ref.Thread) &&
		(post.Message == nil || *post.Message == ref.Message)
}

func (s *Service) replayProjectChatAnswer(ctx context.Context, scope wire.ProjectDeliveryScope, id string) error {
	project, err := s.readEventProject(ctx, scope.ProjectId)
	if err != nil {
		return err
	}
	q, live := liveProjectChatQuestion(project, scope, id, s.now())
	if !live || q.WaitID == "" || q.Answer == nil || q.Post.Message == nil {
		return nil
	}
	route := project.Events.Routes[string(q.Post.TopicId)]
	return s.deliverProjectWaits(ctx, &projectEventRecord{Version: projectEventVersion, Occurrence: *q.Answer,
		Routing: projectEventRouting{Organisation: scope.OrganisationId, Project: scope.ProjectId, ScopeKind: "project",
			Connection: route.Connection, Topic: q.Post.TopicId}})
}

func (s *Service) replayProjectChatWaits(ctx context.Context, waits []wire.ProjectEventWait) error {
	for _, wait := range waits {
		if wait.ChatQuestion != nil {
			if err := s.replayProjectChatAnswer(ctx, wait.Scope, wait.ChatQuestion.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) projectChatWaitTarget(ctx context.Context, project *records.Project, scope wire.ProjectDeliveryScope,
	event *projectEventRecord, route *records.ProjectEventRoute) (records.ProjectChatQuestion, bool, error) {
	if event.Occurrence.Name != googlechatmcp.AnswerEvent {
		return records.ProjectChatQuestion{}, true, nil
	}
	active, err := s.platformEventSourceActive(ctx, *route)
	if err != nil || !active {
		return records.ProjectChatQuestion{}, false, err
	}
	ref, valid := projectChatAnswer(event.Routing.Connection, &event.Occurrence)
	if !valid {
		return records.ProjectChatQuestion{}, false, nil
	}
	q, live := liveProjectChatQuestion(project, scope, ref.Question, s.now())
	if !live || q.Answer == nil || q.WaitID == "" || q.Post.TopicId != event.Routing.Topic ||
		q.Post.Message == nil || !matchesProjectChatAnswer(&q.Post, &ref) {
		return records.ProjectChatQuestion{}, false, nil
	}
	accepted, valid := projectChatAnswer(event.Routing.Connection, q.Answer)
	return q, valid && accepted == ref, nil
}
