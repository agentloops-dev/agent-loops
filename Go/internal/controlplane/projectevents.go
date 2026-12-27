package controlplane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/betterstackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/projectforgeevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/connectorroute"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	// store-bounds: kind=document; count=1 per control plane; size=512KiB; age=until-deleted; applied=on write
	projectEventDirectoryKey   = "v1/project-events/directory.json"
	projectEventDirectoryBytes = 512 << 10
	projectEventMostTopics     = 4096
	projectEventMostRoutes     = 128
	projectEventMaxSourceBytes = 256
)

type projectEventDirectory struct {
	Organisation string            `json:"organisation"`
	Topics       map[string]string `json:"topics"`
}

// registerProjectEventRoute adds a route for a source whose connection and
// resource ID the ingress adapter has already verified.
func (s *Service) registerProjectEventRoute(ctx context.Context, user, project, connection, source string) (string, error) {
	return s.registerNamedProjectEventRoute(ctx, user, project, connection, source, "")
}

func (s *Service) registerNamedProjectEventRoute(ctx context.Context, user, project, connection, source, label string) (string, error) {
	return s.registerProjectEventRouteWithTools(ctx, user, project, connection, source, label, nil)
}

func (s *Service) registerProjectEventRouteWithTools(ctx context.Context, user, project, connection, source, label string,
	definition *wire.ProjectConnectorDefinition) (string, error) {
	record := s.records.Project(project)
	if record == nil || user == "" || record.Owner != user {
		return "", fail(notPermitted, "Only the project's owner can register an event route.")
	}
	if connection == "" || source == "" || len(connection) > projectEventMaxSourceBytes || len(source) > projectEventMaxSourceBytes {
		return "", fail(invalidParams, "Give the verified connection and source IDs.")
	}

	organisation, topic, err := s.registerProjectEventTopic(ctx, connection, source)
	if err != nil {
		return "", err
	}
	err = store.RetryConflicts(5, errors.New("project event route changed during registration"), func() error {
		_, err := s.records.ChangeProject(ctx, project, func(current *records.Project) (*records.Project, error) {
			next, err := addProjectEventRoute(current, user, organisation, topic, connection, source)
			if err != nil {
				return next, err
			}
			next = labelProjectEventRoute(current, next, topic, label)
			if definition == nil {
				return next, nil
			}
			return attachPlatformProjectTools(current, next, topic, definition)
		})
		return err
	})
	return topic, err
}

func labelProjectEventRoute(current, next *records.Project, topic, label string) *records.Project {
	if label == "" {
		return next
	}
	if next == nil && current != nil && current.Events != nil {
		if current.Events.Routes[topic].Label == label {
			return nil
		}
		copy := *current
		events := *current.Events
		events.Routes = maps.Clone(events.Routes)
		copy.Events = &events
		next = &copy
	}
	route := next.Events.Routes[topic]
	if route.Label != label {
		route.Label, route.Revision = label, int64(current.Rev)+1
	}
	next.Events.Routes[topic] = route
	return next
}

func addProjectEventRoute(current *records.Project, user, organisation, topic, connection, source string) (*records.Project, error) {
	if current == nil || current.IsRemoved() || current.Owner != user {
		return nil, fail(notPermitted, "Only the project's owner can register an event route.")
	}
	events := records.ProjectEventState{Organisation: organisation}
	if current.Events != nil {
		events = *current.Events
	}
	verified := connectorroute.Source{Organisation: organisation, Connection: connection, ID: source, Active: true}
	route := connectorroute.Route{
		Organisation: organisation, Connection: connection, Source: source,
		ProjectOrganisation: events.Organisation, Project: current.ID, Active: true,
	}
	if !connectorroute.RouteAllowed(verified, route) {
		return nil, fail(notPermitted, "The event source is outside the project's organisation.")
	}
	nextRoute := records.ProjectEventRoute{Connection: connection, Source: source, Active: true}
	oldRoute, exists := events.Routes[topic]
	nextRoute.Label, nextRoute.Revision = oldRoute.Label, oldRoute.Revision
	if oldRoute == nextRoute {
		return nil, nil
	}
	if !exists && len(events.Routes) >= projectEventMostRoutes {
		return nil, fail(invalidParams, "The project has too many event routes.")
	}
	nextRoute.Revision = int64(current.Rev) + 1
	routes := make(map[string]records.ProjectEventRoute, len(events.Routes)+1)
	maps.Copy(routes, events.Routes)
	routes[topic] = nextRoute
	events.Routes = routes
	next := *current
	next.Events = &events
	return &next, nil
}

func (s *Service) registerProjectEventTopic(ctx context.Context, connection, source string) (organisation, topic string, err error) {
	// A JSON tuple keeps the two IDs distinct even when either contains punctuation.
	tuple, err := json.Marshal([2]string{connection, source})
	if err != nil {
		return "", "", err
	}
	key := string(tuple)
	err = store.RetryConflicts(5, errors.New("event topic directory changed during registration"), func() error {
		directory, condition, err := s.readProjectEventDirectory(ctx)
		if err != nil {
			return err
		}
		id := directory.Topics[key]
		if id == "" {
			if len(directory.Topics) >= projectEventMostTopics {
				return fail(invalidParams, "The control plane has too many event topics.")
			}
			id = strings.ToLower(records.NewUUID())
			directory.Topics[key] = id
			raw, err := json.Marshal(directory)
			if err != nil {
				return err
			}
			if len(raw) > projectEventDirectoryBytes {
				return fail(invalidParams, "The event topic directory is full.")
			}
			if _, err = s.cfg.Store.Put(ctx, projectEventDirectoryKey, raw, condition); err != nil {
				return err
			}
		}
		organisation = directory.Organisation
		topic = "urn:agentloops:topic:" + organisation + ":" + id
		return nil
	})
	return organisation, topic, err
}

func (s *Service) readProjectEventDirectory(ctx context.Context) (projectEventDirectory, store.Condition, error) {
	var directory projectEventDirectory
	object, err := s.cfg.Store.Get(ctx, projectEventDirectoryKey)
	if err != nil {
		return directory, store.Absent, err
	}
	if object == nil {
		directory.Organisation = strings.ToLower(records.NewUUID())
		directory.Topics = map[string]string{}
		return directory, store.Absent, nil
	}
	if len(object.Data) > projectEventDirectoryBytes ||
		json.Unmarshal(object.Data, &directory) != nil ||
		directory.Organisation == "" || directory.Topics == nil {
		return projectEventDirectory{}, store.Absent, errors.New("invalid project event directory")
	}
	return directory, store.Matching(object.ETag), nil
}

// Staged batches stay invisible until the project state points to them.
const (
	// store-bounds: kind=document; size=64KiB; age=until-deleted; applied=on write
	projectEventSegmentPrefix = "v1/project-events/segments/"
	projectEventSegmentBytes  = 64 << 10
	projectEventMostPending   = 64
	projectEventMostBatch     = 100
)

type projectEventSegment struct {
	Machine string                 `json:"machine"`
	Batch   wire.ProjectEventBatch `json:"batch"`
}

func (s *Service) commitProjectEventBatch(ctx context.Context, machine string, batch *wire.ProjectEventBatch) (wire.ProjectEventCommitResult, error) {
	var result wire.ProjectEventCommitResult
	if machine == "" || !wire.ValidProjectID(batch.Scope.ProjectId) || batch.Scope.OrganisationId == "" ||
		batch.BatchId == "" || len(batch.BatchId) > 128 || batch.FolderId == "" ||
		batch.SubscriptionId == "" || len(batch.SubscriptionId) > 128 ||
		batch.Generation <= 0 || len(batch.Events) > projectEventMostBatch {
		return result, fail(invalidParams, "Give the project, lease and a bounded event batch.")
	}
	for _, event := range batch.Events {
		if event.EventId == "" || event.Name == "" || event.Data == nil {
			return result, fail(invalidParams, "Each occurrence needs an ID, name and reference data.")
		}
		if _, err := time.Parse(time.RFC3339Nano, event.Timestamp); err != nil {
			return result, fail(invalidParams, "Each occurrence needs an RFC 3339 timestamp.")
		}
	}
	data, err := json.Marshal(projectEventSegment{Machine: machine, Batch: *batch})
	if err != nil {
		return result, err
	}
	if len(data) > projectEventSegmentBytes {
		return result, fail(invalidParams, "The project event batch is too large.")
	}
	identity, err := json.Marshal([4]string{batch.Scope.OrganisationId, batch.Scope.ProjectId, batch.SubscriptionId, batch.BatchId})
	if err != nil {
		return result, err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(identity))
	err = store.RetryConflicts(5, errors.New("project event checkpoint changed during commit"), func() error {
		_, err := s.records.ChangeProject(ctx, batch.Scope.ProjectId, func(project *records.Project) (*records.Project, error) {
			return s.prepareProjectEventCommit(ctx, project, machine, id, data, batch)
		})
		return err
	})
	if err != nil {
		// A store may report an error after accepting the conditional write.
		// Check the authoritative project record before reporting a failure.
		if !s.projectEventBatchCommitted(ctx, batch, id, data) {
			return result, err
		}
	}
	return wire.ProjectEventCommitResult{BatchId: batch.BatchId}, nil
}

func (s *Service) prepareProjectEventCommit(ctx context.Context, project *records.Project, machine, id string, data []byte, batch *wire.ProjectEventBatch) (*records.Project, error) {
	if project == nil || project.IsRemoved() || project.Events == nil || project.Events.Organisation != batch.Scope.OrganisationId {
		return nil, fail(notPermitted, "The project does not own this event scope.")
	}
	state := *project.Events
	checkpoint, exists := state.Subscriptions[batch.SubscriptionId]
	topic := string(batch.Source.TopicId)
	route := state.Routes[topic]
	if !route.Active || route.Connection != batch.Source.ConnectionId || (exists && checkpoint.Topic != topic) {
		return nil, fail(notPermitted, "The project does not have an active route for this subscription.")
	}
	if err := validateProjectPollBatch(route, batch); err != nil {
		return nil, err
	}
	if slices.Contains(checkpoint.Pending, id) || slices.Contains(checkpoint.Published, id) {
		return nil, s.sameProjectEventSegment(ctx, id, data)
	}
	now := s.now()
	lease := state.Lease
	if lease == nil || lease.Machine != machine || lease.Folder != batch.FolderId ||
		lease.Generation != int64(batch.Generation) || !now.Before(lease.ExpiresAt) {
		return nil, fail(notPermitted, "This folder does not hold the current project event lease.")
	}
	if !sameProjectEventCursor(checkpoint.Cursor, batch.PreviousCursor) {
		return nil, fail(invalidParams, "Read the current project event cursor before committing a batch.")
	}
	if projectEventPendingCount(&state) >= projectEventMostPending {
		return nil, fail(notPermitted, "The project event queue is full.")
	}
	name := projectPollBatchEvent(&route, batch.SubscriptionId)
	if !s.projectPollHasListener(ctx, project, batch.Source.TopicId, name) {
		return nil, fail(notPermitted, "There are no listeners for this project subscription.")
	}
	now = s.now()
	if !now.Before(lease.ExpiresAt) {
		return nil, fail(notPermitted, "This folder does not hold the current project event lease.")
	}
	if err := s.stageProjectEventSegment(ctx, id, data); err != nil {
		return nil, err
	}
	checkpoint.Topic, checkpoint.Head = topic, id
	checkpoint.Pending = append(slices.Clone(checkpoint.Pending), id)
	checkpoint.Cursor = batch.Cursor
	if deref(batch.Truncated) {
		checkpoint.TruncatedAt = &now
	}
	state.Subscriptions = maps.Clone(state.Subscriptions)
	if state.Subscriptions == nil {
		state.Subscriptions = map[string]records.ProjectEventCheckpoint{}
	}
	state.Subscriptions[batch.SubscriptionId] = checkpoint
	next := *project
	next.Events = &state
	return &next, nil
}

func validateProjectPollBatch(route records.ProjectEventRoute, batch *wire.ProjectEventBatch) error {
	if len(projectPollNames(route.Connection)) == 0 {
		return fail(notPermitted, "This event source does not accept batches from a polling machine.")
	}
	name := projectPollBatchEvent(&route, batch.SubscriptionId)
	if name == "" {
		return fail(invalidParams, "Give the subscription for this project's event source.")
	}
	if provider, ok := projectforgeevents.ForConnection(route.Connection); ok {
		for i := range batch.Events {
			if !provider.OccurrenceInScope(route.Label, name, &batch.Events[i]) {
				return fail(invalidParams, "A forge batch contains only references from its approved repository.")
			}
		}
		return nil
	}
	switch name {
	case emailmcp.EventName:
		if !validProjectEmailOccurrences(batch.Source.TopicId, batch.Events) {
			return fail(invalidParams, "A mailbox batch contains only reference events from its connector.")
		}
	case googlechatmcp.MessageEvent:
		for i := range batch.Events {
			if _, ok := googlechatmcp.ProjectAnswer(&batch.Events[i], route.Label); ok {
				continue
			}
			if _, ok := googlechatmcp.ProjectMessageSender(&batch.Events[i], route.Label); !ok {
				return fail(invalidParams, "A Google Chat batch contains only message references from the project's space.")
			}
		}
	case sentrymcp.IssueNew, sentrymcp.IssueRegressed:
		for i := range batch.Events {
			if !sentrymcp.ProjectOccurrenceInScope(route.Label, name, &batch.Events[i]) {
				return fail(invalidParams, "A Sentry batch contains only issue references from its project.")
			}
		}
	case betterstackmcp.IncidentStarted, betterstackmcp.IncidentResolved:
		for i := range batch.Events {
			if !betterstackmcp.ProjectOccurrenceInScope(route.Label, name, &batch.Events[i]) {
				return fail(invalidParams, "A Better Stack batch contains only incident references from its monitor.")
			}
		}
	}
	return nil
}

func projectPollBatchEvent(route *records.ProjectEventRoute, subscription string) string {
	for _, event := range projectPollNames(route.Connection) {
		if projectPollSubscription(route.Connection, route.Source, event) == subscription {
			return event
		}
	}
	return ""
}

func validProjectEmailOccurrences(topic wire.VerifiedEventTopicId, events []wire.MCPOccurrence) bool {
	for _, occurrence := range events {
		var id string
		if occurrence.Name != emailmcp.EventName || len(occurrence.Data) != 1 ||
			json.Unmarshal(occurrence.Data["id"], &id) != nil || !emailmcp.EventMessageIDValid(id) ||
			occurrence.EventId != emailmcp.ProjectOccurrenceID(topic, id) {
			return false
		}
	}
	return true
}

func sameProjectEventCursor(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Service) stageProjectEventSegment(ctx context.Context, id string, data []byte) error {
	_, err := s.cfg.Store.Put(ctx, projectEventSegmentPrefix+id+".json", data, store.Absent)
	if err != nil && s.sameProjectEventSegment(ctx, id, data) == nil {
		return nil
	}
	return err
}

func (s *Service) sameProjectEventSegment(ctx context.Context, id string, data []byte) error {
	object, err := s.cfg.Store.Get(ctx, projectEventSegmentPrefix+id+".json")
	if err != nil {
		return err
	}
	if object == nil || !bytes.Equal(object.Data, data) {
		return fail(invalidParams, "This batch ID does not identify the same staged data.")
	}
	return nil
}

func (s *Service) projectEventBatchCommitted(ctx context.Context, batch *wire.ProjectEventBatch, id string, data []byte) bool {
	object, err := s.cfg.Store.Get(ctx, records.ProjectKey(batch.Scope.ProjectId))
	if err != nil || object == nil {
		return false
	}
	var project records.Project
	if json.Unmarshal(object.Data, &project) != nil || project.Events == nil ||
		project.Events.Organisation != batch.Scope.OrganisationId {
		return false
	}
	checkpoint := project.Events.Subscriptions[batch.SubscriptionId]
	return (slices.Contains(checkpoint.Pending, id) || slices.Contains(checkpoint.Published, id)) &&
		s.sameProjectEventSegment(ctx, id, data) == nil
}

const projectEventMostRuns = 128

// admitProjectRun records one selected target under the project revision that
// authorises the event and workflow. A replay gets the original reservation.
func (s *Service) admitProjectRun(ctx context.Context, event *projectEventRecord, workflowID, machine, folder string) (records.ProjectEventRun, error) {
	var run records.ProjectEventRun
	if err := event.validate(); err != nil {
		return run, err
	}
	if workflowID == "" || len(workflowID) > 128 || machine == "" || folder == "" {
		return run, fail(invalidParams, "Give the project workflow and its execution target.")
	}
	routing := event.Routing
	identity, err := json.Marshal([5]string{routing.Organisation, routing.Project, workflowID, string(routing.Topic), event.Occurrence.EventId})
	if err != nil {
		return run, err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(identity))
	err = store.RetryConflicts(5, errors.New("project changed during workflow admission"), func() error {
		_, err := s.records.ChangeProject(ctx, routing.Project, func(project *records.Project) (*records.Project, error) {
			run = records.ProjectEventRun{}
			if !projectAllowsWorkflowEvent(project, workflowID, event) {
				return nil, fail(notPermitted, "The project workflow does not accept this event.")
			}
			state := *project.Events
			registered := state.Workflows[workflowID]
			if registered.Machine != "" && (registered.Machine != machine || registered.Folder != folder) {
				return nil, fail(notPermitted, "The workflow is registered on another target.")
			}
			if existing, ok := state.Runs[id]; ok {
				run = existing
				return nil, nil
			}
			if len(state.Runs) >= projectEventMostRuns {
				return nil, fail(notPermitted, "The project workflow admission queue is full.")
			}
			if !s.canHearProjectEvents(machine, project, routing.Organisation) {
				return nil, fail(notPermitted, "The execution target does not have project access.")
			}
			joined, err := s.eventFolderIsOnHost(ctx, machine, routing.Project, folder)
			if err != nil {
				return nil, err
			}
			if !joined {
				return nil, fail(notPermitted, "The execution folder is not in the project.")
			}
			scope := wire.ProjectDeliveryScope{OrganisationId: routing.Organisation, ProjectId: routing.Project}
			run = records.ProjectEventRun{Machine: machine, Start: wire.ProjectWorkflowStart{
				Scope: scope, RunId: id, WorkflowId: workflowID, WorkflowVersion: state.Workflows[workflowID].Version,
				FolderId: folder,
				Event: wire.ProjectEventDelivery{
					Scope: scope, Source: wire.ProjectEventSource{ConnectionId: routing.Connection, TopicId: routing.Topic},
					Occurrence: event.Occurrence, WaitIds: []string{},
				},
			}}
			runs := make(map[string]records.ProjectEventRun, len(state.Runs)+1)
			maps.Copy(runs, state.Runs)
			runs[id] = run
			state.Runs = runs
			next := *project
			next.Events = &state
			return &next, nil
		})
		return err
	})
	if err != nil {
		return records.ProjectEventRun{}, err
	}
	return run, nil
}

func projectAllowsWorkflowEvent(project *records.Project, workflowID string, event *projectEventRecord) bool {
	routing := event.Routing
	if event.Occurrence.Name == googlechatmcp.AnswerEvent || project == nil || project.IsRemoved() || project.ID != routing.Project ||
		project.Events == nil || project.Events.Organisation != routing.Organisation {
		return false
	}
	topic := string(routing.Topic)
	route := project.Events.Routes[topic]
	if !route.Active || route.Connection != routing.Connection {
		return false
	}
	workflow := project.Events.Workflows[workflowID]
	return workflow.Version != "" && slices.Contains(workflow.Triggers[topic], event.Occurrence.Name)
}

func (s *Service) dispatchProjectRun(ctx context.Context, scope wire.ProjectDeliveryScope, runID string) (wire.ProjectWorkflowRunReceipt, error) {
	unknown := wire.ProjectWorkflowRunReceipt{RunId: runID, Status: wire.ProjectWorkflowRunStatusUnknown}
	project, err := s.readEventProject(ctx, scope.ProjectId)
	if err != nil || project == nil || project.Events == nil || project.Events.Organisation != scope.OrganisationId {
		return unknown, err
	}
	run, found := project.Events.Runs[runID]
	if !found {
		return unknown, nil
	}
	if run.Receipt != nil {
		return *run.Receipt, nil
	}
	if !s.canHearProjectEvents(run.Machine, project, scope.OrganisationId) {
		return unknown, nil
	}
	joined, err := s.eventFolderIsOnHost(ctx, run.Machine, scope.ProjectId, run.Start.FolderId)
	if err != nil || !joined {
		return unknown, err
	}

	// A run that may have started stays on its target. Check the receipt even
	// when its route or workflow version was revoked after admission.
	lookup := wire.ProjectWorkflowRunLookup{Scope: scope, RunId: runID}
	receipt := s.askProjectRun(ctx, run.Machine, wire.CallWorkflowsProjectRunReceipt.Name, lookup)
	if ctx.Err() != nil {
		return unknown, ctx.Err()
	}
	if receipt == nil && s.mesh == nil && !s.router.Holds(run.Machine) {
		return unknown, nil
	}
	event := projectEventRecord{Version: projectEventVersion, Occurrence: run.Start.Event.Occurrence,
		Routing: projectEventRouting{
			Organisation: scope.OrganisationId, Project: scope.ProjectId, ScopeKind: "project",
			Connection: run.Start.Event.Source.ConnectionId, Topic: run.Start.Event.Source.TopicId,
		}}
	active, err := s.platformEventSourceActive(ctx, project.Events.Routes[string(event.Routing.Topic)])
	if err != nil {
		return unknown, err
	}
	allowed, err := s.platformActorAllowed(ctx, project, event.Routing.Connection, &event.Occurrence)
	if err != nil {
		return unknown, err
	}
	if active && allowed && !isProjectRunReceipt(receipt, runID) &&
		project.Events.Workflows[run.Start.WorkflowId].Version == run.Start.WorkflowVersion &&
		projectAllowsWorkflowEvent(project, run.Start.WorkflowId, &event) {
		receipt = s.askProjectRun(ctx, run.Machine, wire.CallWorkflowsStartProjectRun.Name, run.Start)
	}
	if !isProjectRunReceipt(receipt, runID) {
		return unknown, nil
	}
	err = store.RetryConflicts(5, errors.New("project changed during run receipt commit"), func() error {
		_, err := s.records.ChangeProject(ctx, scope.ProjectId, func(current *records.Project) (*records.Project, error) {
			if current == nil || current.Events == nil || current.Events.Organisation != scope.OrganisationId {
				return nil, fail(notPermitted, "The project does not own this workflow run.")
			}
			state := *current.Events
			existing, found := state.Runs[runID]
			if !found || existing.Machine != run.Machine {
				return nil, fail(notPermitted, "The workflow run no longer has this execution target.")
			}
			if existing.Receipt != nil {
				receipt = existing.Receipt
				return nil, nil
			}
			existing.Receipt = receipt
			state.Runs = maps.Clone(state.Runs)
			state.Runs[runID] = existing
			next := *current
			next.Events = &state
			return &next, nil
		})
		return err
	})
	if err != nil {
		return unknown, err
	}
	return *receipt, nil
}

func isProjectRunReceipt(receipt *wire.ProjectWorkflowRunReceipt, runID string) bool {
	return receipt != nil && receipt.RunId == runID &&
		(receipt.Status == wire.ProjectWorkflowRunStatusStarted && receipt.SessionId != nil && *receipt.SessionId != "" ||
			receipt.Status == wire.ProjectWorkflowRunStatusCancelled)
}

func (s *Service) askProjectRun(ctx context.Context, host, method string, request any) *wire.ProjectWorkflowRunReceipt {
	work, cancel := context.WithTimeout(ctx, fireTimeout)
	defer cancel()
	var raw json.RawMessage
	if s.router.Holds(host) {
		answer := s.router.Ask(host, method, request, fireTimeout)
		if answer == nil || len(answer.Error) != 0 {
			return nil
		}
		raw = answer.Result
	} else if s.mesh != nil {
		var ok bool
		raw, ok = s.mesh.askHolder(work, host, method, request)
		if !ok {
			return nil
		}
	}
	var receipt wire.ProjectWorkflowRunReceipt
	if json.Unmarshal(raw, &receipt) != nil {
		return nil
	}
	return &receipt
}

func projectRunPeerMethod(method string) peerMethod {
	return func(ctx context.Context, s *Service, host string, params json.RawMessage) (any, bool) {
		var lookup wire.ProjectWorkflowRunLookup
		if json.Unmarshal(params, &lookup) != nil {
			return nil, false
		}
		project, err := s.readEventProject(ctx, lookup.Scope.ProjectId)
		if err != nil || !s.canHearProjectEvents(host, project, lookup.Scope.OrganisationId) {
			return nil, false
		}
		run, found := project.Events.Runs[lookup.RunId]
		if !found || run.Machine != host || !s.router.Holds(host) {
			return nil, false
		}
		var request any = lookup
		if method == wire.CallWorkflowsStartProjectRun.Name {
			request = run.Start
		}
		receipt := s.askProjectRun(ctx, host, method, request)
		return receipt, receipt != nil
	}
}

func projectEventPendingCount(state *records.ProjectEventState) int {
	pending := 0
	for _, checkpoint := range state.Subscriptions {
		pending += len(checkpoint.Pending)
	}
	return pending
}

// syncProjectWorkflows records approved definitions from the project's
// registered folder. Another folder cannot replace its definitions.
func (s *Service) syncProjectWorkflows(ctx context.Context, machine string, request wire.ProjectWorkflowSync) error {
	if !wire.ValidProjectID(request.ProjectId) || request.FolderId == "" || len(request.Workflows) > 64 {
		return fail(invalidParams, "Give the project folder and at most 64 workflows.")
	}
	joined, err := s.eventFolderIsOnHost(ctx, machine, request.ProjectId, request.FolderId)
	if err != nil {
		return err
	}
	if !joined {
		return fail(notPermitted, "The workflow folder is not registered in the project.")
	}
	return store.RetryConflicts(5, errors.New("project changed during workflow registration"), func() error {
		_, err := s.records.ChangeProject(ctx, request.ProjectId, func(project *records.Project) (*records.Project, error) {
			if project == nil || project.IsRemoved() || project.Events == nil ||
				!s.canHearProjectEvents(machine, project, project.Events.Organisation) {
				return nil, fail(notPermitted, "The machine cannot set this project's event workflows.")
			}
			state := *project.Events
			next, err := registeredProjectWorkflows(&state, machine, &request)
			if err != nil {
				return nil, err
			}
			if len(next) > 64 {
				return nil, fail(invalidParams, "The project has too many event workflows.")
			}
			if maps.EqualFunc(state.Workflows, next, sameProjectEventWorkflow) {
				return nil, nil
			}
			state.Workflows = next
			result := *project
			result.Events = &state
			return &result, nil
		})
		return err
	})
}

func registeredProjectWorkflows(state *records.ProjectEventState, machine string, request *wire.ProjectWorkflowSync) (map[string]records.ProjectEventWorkflow, error) {
	next := make(map[string]records.ProjectEventWorkflow, len(state.Workflows))
	for id, workflow := range state.Workflows {
		if workflow.Machine != machine || workflow.Folder != request.FolderId {
			next[id] = workflow
		}
	}
	for _, registered := range request.Workflows {
		if registered.WorkflowId == "" || len(registered.WorkflowId) > 128 || registered.Version == "" ||
			len(registered.Version) > 128 || len(registered.Triggers) == 0 || len(registered.Triggers) > 64 {
			return nil, fail(invalidParams, "Give a workflow ID, approved version and bounded trigger list.")
		}
		if _, exists := next[registered.WorkflowId]; exists {
			continue
		}
		triggers := make(map[string][]string)
		for _, trigger := range registered.Triggers {
			topic := string(trigger.TopicId)
			if trigger.Name == "" || len(trigger.Name) > 128 {
				return nil, fail(invalidParams, "Give the project event name.")
			}
			route := state.Routes[topic]
			provider, _, _ := strings.Cut(route.Connection, ":")
			if route.Active && (trigger.Provider == nil || *trigger.Provider == provider) {
				triggers[topic] = append(triggers[topic], trigger.Name)
			}
		}
		if len(triggers) != 0 {
			next[registered.WorkflowId] = records.ProjectEventWorkflow{
				Machine: machine, Folder: request.FolderId, Version: registered.Version, Triggers: triggers,
			}
		}
	}
	return next, nil
}

func sameProjectEventWorkflow(a, b records.ProjectEventWorkflow) bool {
	return a.Machine == b.Machine && a.Folder == b.Folder && a.Version == b.Version &&
		maps.EqualFunc(a.Triggers, b.Triggers, slices.Equal[[]string])
}

// fireTimeout is how long a machine has to say whether it takes a project's trigger.
const fireTimeout = 30 * time.Second
