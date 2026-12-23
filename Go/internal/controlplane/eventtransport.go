package controlplane

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	projectEventVersion     = 1
	projectEventRecordBytes = 64 << 10
	projectEventProcessTime = 15 * time.Second
	projectEventPartitions  = 8
	projectEventRetained    = 1024
	projectEventAge         = 90 * 24 * time.Hour
	projectEventAgeChecks   = 16
	projectEventLease       = 2 * projectEventProcessTime
	projectEventGroup       = "connector-dispatch-v1"
)

// store-bounds: kind=log; count=8192; size=512MiB; age=90d; applied=on publish (8 partitions of 1024 events of at most 64KiB, and the oldest beyond 1024 in a partition, or older than 90 days, are deleted)
const projectEventLogPrefix = "v1/project-events/log/"

// store-bounds: kind=document; count=8; size=1KiB; age=until-deleted; applied=on write (one cursor per partition, for one group)
const projectEventCursorKey = "v1/project-events/cursor/"

// errProjectEventGap says a checkpoint points before the first retained event.
// Consumption of that partition stops until someone reconciles it.
var errProjectEventGap = errors.New("project event retention gap")

type projectEventRecord struct {
	Version    int                 `json:"version"`
	Occurrence wire.MCPOccurrence  `json:"occurrence"`
	Routing    projectEventRouting `json:"routing"`
}

type projectEventRouting struct {
	Organisation string                    `json:"organisationId"`
	Project      string                    `json:"scopeId"`
	ScopeKind    string                    `json:"scopeKind"`
	Connection   string                    `json:"connectionId"`
	Topic        wire.VerifiedEventTopicId `json:"topicId"`
}

type projectEventPosition struct {
	Partition int32
	Offset    int64
}

// projectEventTransport carries accepted project events from the outbox to the
// dispatcher. Publish returns once the event is durable. Consume gives each
// event to accept or quarantine, then moves the group's checkpoint past it; a
// failure ends the run so the next run resumes at the last checkpoint. A
// partition with no checkpoint starts at its first retained event; a
// checkpoint before the first retained event ends the run with
// errProjectEventGap.
type projectEventTransport interface {
	Publish(ctx context.Context, event *projectEventRecord) error
	Consume(ctx context.Context, group string,
		accept func(context.Context, *projectEventRecord) error,
		quarantine func(context.Context, projectEventPosition, error) error) error
}

// storeEventTransport is a log per partition on the control plane's store, so
// every copy over that store sees one log. An offset is taken by a conditional
// write that only one copy wins. A cursor holds the group's next offset and a
// lease, and moves only by a conditional write, so one copy at a time handles
// a partition.
type storeEventTransport struct {
	store store.Store
	owner string
	now   func() time.Time
	// idle is how long Consume waits when no partition has an event.
	idle time.Duration
}

type projectEventCursor struct {
	Next  int64     `json:"next"`
	Owner string    `json:"owner"`
	Until time.Time `json:"until"`
}

func newStoreEventTransport(backing store.Store, now func() time.Time) *storeEventTransport {
	owner := make([]byte, 8)
	_, _ = rand.Read(owner)
	return &storeEventTransport{store: backing, owner: hex.EncodeToString(owner), now: now, idle: time.Second}
}

func projectEventPartition(routing *projectEventRouting) int {
	hash := fnv.New32a()
	_, _ = hash.Write(routing.key())
	return int(hash.Sum32() % projectEventPartitions)
}

func projectEventLogDir(partition int) string {
	return projectEventLogPrefix + strconv.Itoa(partition) + "/"
}

func projectEventOffsetKey(partition int, offset int64) string {
	return fmt.Sprintf("%s%020d", projectEventLogDir(partition), offset)
}

func projectEventOffset(key string) (int64, error) {
	return strconv.ParseInt(key[strings.LastIndexByte(key, '/')+1:], 10, 64)
}

func (t *storeEventTransport) Publish(ctx context.Context, event *projectEventRecord) error {
	if err := event.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(raw) > projectEventRecordBytes {
		return errors.New("project event record is too large")
	}
	partition := projectEventPartition(&event.Routing)
	for range 10 {
		keys, err := t.store.List(ctx, projectEventLogDir(partition))
		if err != nil {
			return err
		}
		var next int64
		if len(keys) != 0 {
			last, parseErr := projectEventOffset(keys[len(keys)-1].Key)
			if parseErr != nil {
				return errors.New("invalid project event log key")
			}
			next = last + 1
		}
		if _, err := t.store.Put(ctx, projectEventOffsetKey(partition, next), raw, store.Absent); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return err
		}
		// A failed trim leaves old events for the next publish to remove.
		t.trim(ctx, keys)
		return nil
	}
	return errors.New("project event log is busy")
}

// trim removes the oldest events beyond the retained count, and a few older
// than the retained age. The keys are the partition's before the new event.
func (t *storeEventTransport) trim(ctx context.Context, keys []store.Key) {
	surplus := max(0, len(keys)+1-projectEventRetained)
	for i, old := range keys {
		if i >= surplus && !t.expired(ctx, old.Key, i-surplus) {
			return
		}
		if t.store.Delete(ctx, old.Key) != nil {
			return
		}
	}
}

// expired reports whether a retained event is older than the retained age. It
// reads at most projectEventAgeChecks events a publish.
func (t *storeEventTransport) expired(ctx context.Context, key string, checked int) bool {
	if checked >= projectEventAgeChecks {
		return false
	}
	object, err := t.store.Get(ctx, key)
	if err != nil || object == nil {
		return false
	}
	var event projectEventRecord
	if json.Unmarshal(object.Data, &event) != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, event.Occurrence.Timestamp)
	return err == nil && t.now().Sub(at) > projectEventAge
}

func (t *storeEventTransport) Consume(ctx context.Context, group string,
	accept func(context.Context, *projectEventRecord) error,
	quarantine func(context.Context, projectEventPosition, error) error,
) error {
	for {
		worked := false
		for partition := range projectEventPartitions {
			done, err := t.consumeOne(ctx, group, partition, accept, quarantine)
			if err != nil {
				return err
			}
			worked = worked || done
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if worked {
			continue
		}
		timer := time.NewTimer(t.idle)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// consumeOne handles at most one event of a partition. It reports whether it
// moved the checkpoint.
func (t *storeEventTransport) consumeOne(ctx context.Context, group string, partition int,
	accept func(context.Context, *projectEventRecord) error,
	quarantine func(context.Context, projectEventPosition, error) error,
) (bool, error) {
	cursorKey := projectEventCursorKey + group + "/" + strconv.Itoa(partition) + ".json"
	keys, err := t.store.List(ctx, projectEventLogDir(partition))
	if err != nil || len(keys) == 0 {
		return false, err
	}
	first, err := projectEventOffset(keys[0].Key)
	if err != nil {
		return false, errors.New("invalid project event log key")
	}
	last, err := projectEventOffset(keys[len(keys)-1].Key)
	if err != nil {
		return false, errors.New("invalid project event log key")
	}
	var cursor projectEventCursor
	condition := store.Absent
	object, err := t.store.Get(ctx, cursorKey)
	if err != nil {
		return false, err
	}
	if object == nil {
		cursor.Next = first
	} else {
		if len(object.Data) > 1<<10 || json.Unmarshal(object.Data, &cursor) != nil || cursor.Next < 0 {
			return false, errors.New("invalid project event checkpoint")
		}
		condition = store.Matching(object.ETag)
	}
	if cursor.Next < first {
		return false, fmt.Errorf("partition %d starts at %d, checkpoint is %d: %w", partition, first, cursor.Next, errProjectEventGap)
	}
	if cursor.Next > last {
		return false, nil
	}
	now := t.now()
	if cursor.Owner != "" && cursor.Owner != t.owner && now.Before(cursor.Until) {
		return false, nil
	}
	cursor.Owner, cursor.Until = t.owner, now.Add(projectEventLease)
	claimed, err := t.writeCursor(ctx, cursorKey, &cursor, condition)
	if store.IsConflict(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record, err := t.store.Get(ctx, projectEventOffsetKey(partition, cursor.Next))
	if err != nil {
		return false, err
	}
	if record == nil {
		return false, fmt.Errorf("partition %d event %d was trimmed: %w", partition, cursor.Next, errProjectEventGap)
	}
	work, cancel := context.WithTimeout(ctx, projectEventProcessTime)
	defer cancel()
	event, problem := decodeProjectEvent(record.Data)
	if problem == nil && projectEventPartition(&event.Routing) != partition {
		problem = errors.New("project event is in the wrong partition")
	}
	if problem == nil {
		err = accept(work, &event)
	} else {
		err = quarantine(work, projectEventPosition{Partition: int32(partition), Offset: cursor.Next}, problem) //nolint:gosec // G115: partition is below projectEventPartitions
	}
	if err != nil {
		return false, err
	}
	cursor.Next++
	cursor.Until = t.now().Add(projectEventLease)
	if _, err := t.writeCursor(ctx, cursorKey, &cursor, store.Matching(claimed)); err != nil {
		return false, err
	}
	return true, nil
}

func (t *storeEventTransport) writeCursor(ctx context.Context, key string, cursor *projectEventCursor, when store.Condition) (string, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return t.store.Put(ctx, key, raw, when)
}

func decodeProjectEvent(raw []byte) (projectEventRecord, error) {
	var event projectEventRecord
	if len(raw) > projectEventRecordBytes {
		return event, errors.New("project event record is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return projectEventRecord{}, errors.New("invalid project event record")
	}
	if err := event.validate(); err != nil {
		return projectEventRecord{}, err
	}
	return event, nil
}

func (event *projectEventRecord) validate() error {
	if event.Version != projectEventVersion {
		return errors.New("unsupported project event version")
	}
	routing := event.Routing
	if routing.Organisation == "" || routing.ScopeKind != "project" || !wire.ValidProjectID(routing.Project) ||
		routing.Connection == "" || routing.Topic.Organisation() != routing.Organisation {
		return errors.New("invalid project event routing")
	}
	occurrence := event.Occurrence
	if occurrence.EventId == "" || occurrence.Name == "" || occurrence.Data == nil {
		return errors.New("invalid project event occurrence")
	}
	if _, err := time.Parse(time.RFC3339Nano, occurrence.Timestamp); err != nil {
		return errors.New("invalid project event timestamp")
	}
	return nil
}

func (routing *projectEventRouting) key() []byte {
	key, _ := json.Marshal([3]string{routing.Organisation, routing.ScopeKind, routing.Project})
	return key
}

const (
	projectEventWorkInterval  = 2 * time.Second
	projectEventPublishedMost = 16
	projectEventWorkMost      = 32
)

func (s *Service) startProjectEventTransport() {
	if !s.cfg.ProjectEvents || s.phase.now() == phaseReceiving {
		return
	}
	transport := newStoreEventTransport(s.cfg.Store, s.now)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-s.stop
		cancel()
	}()
	go func() {
		for ctx.Err() == nil {
			if err := s.drainProjectEvents(ctx, transport.Publish); err != nil && ctx.Err() == nil {
				s.log("project event outbox could not advance")
			}
			if !waitProjectEventWork(ctx) {
				return
			}
		}
	}()
	go func() {
		for ctx.Err() == nil {
			err := transport.Consume(ctx, projectEventGroup, s.processProjectEvent, s.keepProjectEventQuarantine)
			if errors.Is(err, errProjectEventGap) {
				s.log("project event consumption paused after a retention gap")
				return
			}
			if err != nil && ctx.Err() == nil {
				s.log("project event consumer will retry")
			}
			if !waitProjectEventWork(ctx) {
				return
			}
		}
	}()
}

func waitProjectEventWork(ctx context.Context) bool {
	timer := time.NewTimer(projectEventWorkInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// drainProjectEvents replays referenced segments after a process restart. It
// removes a pending pointer only after the transport accepts the entire batch.
func (s *Service) drainProjectEvents(ctx context.Context, publish func(context.Context, *projectEventRecord) error) error {
	var failure error
	remaining := projectEventWorkMost
	projects := s.records.Projects()
	for i := range projects {
		project := &projects[i]
		if project.Events == nil {
			continue
		}
		for _, sub := range slices.Sorted(maps.Keys(project.Events.Subscriptions)) {
			checkpoint := project.Events.Subscriptions[sub]
			for _, id := range checkpoint.Pending {
				if remaining == 0 || ctx.Err() != nil {
					return errors.Join(failure, ctx.Err())
				}
				remaining--
				if err := s.publishProjectSegment(ctx, project.ID, sub, id, publish); err != nil {
					failure = errors.Join(failure, err)
					break
				}
			}
		}
		for _, id := range slices.Sorted(maps.Keys(project.Events.Runs)) {
			if remaining == 0 || ctx.Err() != nil {
				return errors.Join(failure, ctx.Err())
			}
			if project.Events.Runs[id].Receipt != nil {
				continue
			}
			remaining--
			_, err := s.dispatchProjectRun(ctx, wire.ProjectDeliveryScope{
				OrganisationId: project.Events.Organisation, ProjectId: project.ID,
			}, id)
			failure = errors.Join(failure, err)
		}
	}
	return failure
}

func (s *Service) publishProjectSegment(ctx context.Context, projectID, subscription, id string, publish func(context.Context, *projectEventRecord) error) error {
	project, err := s.readEventProject(ctx, projectID)
	if err != nil || project == nil || project.Events == nil {
		return err
	}
	checkpoint := project.Events.Subscriptions[subscription]
	if !slices.Contains(checkpoint.Pending, id) {
		return nil
	}
	object, err := s.cfg.Store.Get(ctx, projectEventSegmentPrefix+id+".json")
	if err != nil {
		return err
	}
	var segment projectEventSegment
	if object == nil || len(object.Data) > projectEventSegmentBytes || json.Unmarshal(object.Data, &segment) != nil ||
		segment.Batch.Scope.ProjectId != projectID || segment.Batch.SubscriptionId != subscription ||
		segment.Batch.Scope.OrganisationId != project.Events.Organisation || string(segment.Batch.Source.TopicId) != checkpoint.Topic {
		return errors.New("invalid committed project event segment")
	}
	route := project.Events.Routes[checkpoint.Topic]
	if route.Active && segment.Batch.Source.ConnectionId == route.Connection {
		routing := projectEventRouting{
			Organisation: project.Events.Organisation, Project: project.ID, ScopeKind: "project",
			Connection: route.Connection, Topic: segment.Batch.Source.TopicId,
		}
		for _, occurrence := range segment.Batch.Events {
			if err := publish(ctx, &projectEventRecord{Version: projectEventVersion, Occurrence: occurrence, Routing: routing}); err != nil {
				return err
			}
		}
	}
	return s.noteProjectSegmentPublished(ctx, projectID, subscription, id)
}

func (s *Service) noteProjectSegmentPublished(ctx context.Context, project, subscription, id string) error {
	return store.RetryConflicts(5, errors.New("project event checkpoint changed while publishing"), func() error {
		_, err := s.records.ChangeProject(ctx, project, func(current *records.Project) (*records.Project, error) {
			if current == nil || current.IsRemoved() || current.Events == nil {
				return nil, nil
			}
			state := *current.Events
			checkpoint := state.Subscriptions[subscription]
			if !slices.Contains(checkpoint.Pending, id) {
				return nil, nil
			}
			checkpoint.Pending = slices.DeleteFunc(slices.Clone(checkpoint.Pending), func(pending string) bool { return pending == id })
			checkpoint.Published = append(slices.Clone(checkpoint.Published), id)
			if len(checkpoint.Published) > projectEventPublishedMost {
				checkpoint.Published = checkpoint.Published[1:]
			}
			state.Subscriptions = maps.Clone(state.Subscriptions)
			state.Subscriptions[subscription] = checkpoint
			next := *current
			next.Events = &state
			return &next, nil
		})
		return err
	})
}

func (s *Service) processProjectEvent(ctx context.Context, event *projectEventRecord) error {
	routing := event.Routing
	project, err := s.readEventProject(ctx, routing.Project)
	if err != nil || project == nil || project.Events == nil || project.Events.Organisation != routing.Organisation {
		return err
	}
	route := project.Events.Routes[string(routing.Topic)]
	if route.Connection != routing.Connection {
		return nil
	}
	active, err := s.platformEventSourceActive(ctx, route)
	if err != nil || !active {
		return err
	}
	allowed, err := s.platformActorAllowed(ctx, project, event.Routing.Connection, &event.Occurrence)
	if err != nil || !allowed {
		return err
	}
	if event.Occurrence.Name == googlechatmcp.AnswerEvent {
		if err := s.rememberProjectChatAnswer(ctx, event); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(project.Events.Workflows)) {
		if !projectAllowsWorkflowEvent(project, id, event) {
			continue
		}
		workflow := project.Events.Workflows[id]
		if _, err := s.admitProjectRun(ctx, event, id, workflow.Machine, workflow.Folder); err != nil {
			return err
		}
	}
	if err := s.deliverProjectWaits(ctx, event); err != nil {
		return err
	}
	if s.mesh != nil {
		s.mesh.broadcast(encodePeer("projectEvent", event))
	}
	return nil
}

// store-bounds: kind=document; count=1; size=16KiB; age=until-deleted; applied=on write (keep at most 64 compact entries)
const projectEventQuarantineKey = "v1/project-events/quarantine.json"

type projectEventQuarantine struct {
	Partition int32  `json:"partition"`
	Offset    int64  `json:"offset"`
	Reason    string `json:"reason"`
}

func (s *Service) keepProjectEventQuarantine(ctx context.Context, at projectEventPosition, reason error) error {
	return store.RetryConflicts(5, errors.New("project event quarantine changed"), func() error {
		var entries []projectEventQuarantine
		object, err := s.cfg.Store.Get(ctx, projectEventQuarantineKey)
		if err != nil {
			return err
		}
		condition := store.Absent
		if object != nil {
			condition = store.Matching(object.ETag)
			if len(object.Data) > 16<<10 || json.Unmarshal(object.Data, &entries) != nil || len(entries) > 64 {
				return errors.New("invalid project event quarantine")
			}
		}
		if slices.ContainsFunc(entries, func(entry projectEventQuarantine) bool {
			return entry.Partition == at.Partition && entry.Offset == at.Offset
		}) {
			return nil
		}
		entries = append(entries, projectEventQuarantine{
			Partition: at.Partition, Offset: at.Offset, Reason: strings.TrimSpace(reason.Error()),
		})
		if len(entries) > 64 {
			entries = entries[1:]
		}
		raw, err := json.Marshal(entries)
		if err != nil {
			return err
		}
		if len(raw) > 16<<10 {
			return errors.New("project event quarantine exceeds its size limit")
		}
		_, err = s.cfg.Store.Put(ctx, projectEventQuarantineKey, raw, condition)
		return err
	})
}
