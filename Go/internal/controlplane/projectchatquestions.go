package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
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
	if !wire.ValidProjectID(post.Scope.ProjectId) || post.TopicId.Organisation() != post.Scope.OrganisationId ||
		!records.IsUUID(string(post.Question.Session)) || post.Caller.ID != string(post.Question.Session) ||
		!googlechatmcp.ValidProjectQuestion(post.Question.ID, post.Space, post.Thread, post.Message, post.Options) {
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
			return s.updateProjectChatQuestion(project, host, post)
		})
		return err
	})
	if err != nil || post.Message == nil {
		return err
	}
	return s.replayProjectChatAnswer(ctx, post.Scope, post.Question.ID)
}

func (s *Service) updateProjectChatQuestion(project *records.Project, host string, post *wire.ProjectChatQuestionPost) (*records.Project, error) {
	if !s.canHearProjectEvents(host, project, post.Scope.OrganisationId) {
		return nil, fail(notPermitted, "This machine cannot ask a question in this project.")
	}
	destination := projectGoogleChatDestination(project, post.Connector)
	if !sameProjectChatQuestionDestination(destination, post) {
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
			ref, valid := googlechatmcp.ProjectAnswer(answer, post.Space)
			if !valid || ref.Message != *post.Message || ref.Thread != *post.Thread {
				question.Answer = nil
			}
		}
	} else {
		if post.Message != nil || !s.projectChatQuestionGranted(project, host, destination, post) {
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

func sameProjectChatQuestionDestination(dest *wire.ConnectorActionDestination, post *wire.ProjectChatQuestionPost) bool {
	return dest != nil && dest.Revision == post.Revision && dest.Target.Account == string(post.TopicId) && dest.Target.Container == post.Space
}

func sameProjectChatQuestion(q *records.ProjectChatQuestion, host string, post *wire.ProjectChatQuestionPost) bool {
	original := &q.Post
	return q.Machine == host && original.Scope == post.Scope && original.TopicId == post.TopicId &&
		original.Connector == post.Connector && original.Revision == post.Revision && original.Question == post.Question &&
		original.Caller.Kind == post.Caller.Kind && deref(original.Caller.Run) == deref(post.Caller.Run) &&
		original.Space == post.Space && (post.Message == nil || original.Thread == nil || deref(original.Thread) == deref(post.Thread)) &&
		slices.Equal(original.Options, post.Options)
}

func (s *Service) projectChatQuestionGranted(project *records.Project, host string, dest *wire.ConnectorActionDestination, post *wire.ProjectChatQuestionPost) bool {
	action := post.Caller
	action.Operation = wire.ConnectorActionOperation{Name: googlechatmcp.ProjectAskQuestion, Writes: true}
	action.Item = post.Thread
	if post.Thread != nil {
		action.Operation.Name = googlechatmcp.ProjectAskThread
	}
	check := wire.ConnectorActionCheck{Project: project.ID, Connector: post.Connector, Revision: post.Revision, Action: action, Containers: []string{post.Space}}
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
	return q, sameProjectChatQuestionDestination(projectGoogleChatDestination(project, q.Post.Connector), &q.Post)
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
	ref, ok := googlechatmcp.ProjectAnswer(&event.Occurrence, "")
	if !ok {
		return nil
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: event.Routing.Organisation, ProjectId: event.Routing.Project}
	return s.changeProjectChatQuestion(ctx, scope, ref.Question, func(q *records.ProjectChatQuestion) bool {
		if q.Answer != nil || q.Post.TopicId != event.Routing.Topic || q.Post.Space != ref.Space || !slices.Contains(q.Post.Options, ref.Option) ||
			q.Post.Thread != nil && *q.Post.Thread != ref.Thread || q.Post.Message != nil && *q.Post.Message != ref.Message {
			return false
		}
		q.Answer = &event.Occurrence
		return true
	})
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

func (s *Service) projectChatAnswerTarget(project *records.Project, scope wire.ProjectDeliveryScope, event *projectEventRecord) (records.ProjectChatQuestion, bool) {
	ref, valid := googlechatmcp.ProjectAnswer(&event.Occurrence, "")
	if !valid {
		return records.ProjectChatQuestion{}, false
	}
	q, live := liveProjectChatQuestion(project, scope, ref.Question, s.now())
	if !live || q.Answer == nil || q.WaitID == "" || q.Post.TopicId != event.Routing.Topic ||
		q.Post.Space != ref.Space || deref(q.Post.Message) != ref.Message || deref(q.Post.Thread) != ref.Thread {
		return records.ProjectChatQuestion{}, false
	}
	accepted, valid := googlechatmcp.ProjectAnswer(q.Answer, q.Post.Space)
	return q, valid && accepted == ref
}
