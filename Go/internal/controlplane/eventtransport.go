package controlplane

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl"
)

const (
	projectEventVersion     = 1
	projectEventRecordBytes = 64 << 10
	projectEventProcessTime = 15 * time.Second
)

// ProjectEventKafkaConfig belongs to a control-plane process. Mechanism gets
// fresh credentials from the provider on reconnect and reauthentication.
type ProjectEventKafkaConfig struct {
	Brokers   []string
	Topic     string
	Group     string
	Mechanism sasl.Mechanism
}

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

func (c ProjectEventKafkaConfig) options() ([]kgo.Opt, error) {
	if len(c.Brokers) == 0 || c.Topic == "" {
		return nil, errors.New("kafka brokers and a provisioned event topic are required")
	}
	opts := []kgo.Opt{kgo.SeedBrokers(c.Brokers...), kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})}
	if c.Mechanism != nil {
		opts = append(opts, kgo.SASL(c.Mechanism))
	}
	return opts, nil
}

func openProjectEventPublisher(c ProjectEventKafkaConfig) (*kgo.Client, error) {
	opts, err := c.options()
	if err != nil {
		return nil, err
	}
	return kgo.NewClient(append(opts, kgo.DefaultProduceTopic(c.Topic), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.DisableIdempotentWrite(), kgo.MaxProduceRequestsInflightPerBroker(1),
		kgo.RecordDeliveryTimeout(projectEventProcessTime))...)
}

func publishProjectEvent(ctx context.Context, client *kgo.Client, event *projectEventRecord) error {
	if err := event.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(raw) > projectEventRecordBytes {
		return errors.New("kafka event record is too large")
	}
	return client.ProduceSync(ctx, &kgo.Record{Key: event.Routing.key(), Value: raw}).FirstErr()
}

func openProjectEventConsumer(c ProjectEventKafkaConfig) (*kgo.Client, error) {
	opts, err := c.options()
	if err != nil {
		return nil, err
	}
	if c.Group == "" {
		return nil, errors.New("kafka event consumer group is required")
	}
	// A partition without a checkpoint starts at its first retained event.
	// A checkpoint outside retention still requires reconciliation.
	return kgo.NewClient(append(opts, kgo.ConsumeTopics(c.Topic), kgo.ConsumerGroup(c.Group),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(), kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.FetchMaxBytes(4<<20), kgo.FetchMaxPartitionBytes(1<<20))...)
}

// consumeProjectEvents owns the client for one consumer run. A failed handler
// or offset commit ends the run so the next client resumes from the last
// committed offset. Both callbacks return success only after a durable write.
func consumeProjectEvents(ctx context.Context, c ProjectEventKafkaConfig,
	accept func(context.Context, *projectEventRecord) error,
	quarantine func(context.Context, projectEventPosition, error) error,
) error {
	client, err := openProjectEventConsumer(c)
	if err != nil {
		return err
	}
	defer client.Close()
	for {
		err := consumeProjectEvent(ctx, client, accept, quarantine)
		if err != nil {
			return err
		}
	}
}

type projectEventReader interface {
	PollRecords(context.Context, int) kgo.Fetches
	AllowRebalance()
	CommitRecords(context.Context, ...*kgo.Record) error
}

func consumeProjectEvent(ctx context.Context, client projectEventReader,
	accept func(context.Context, *projectEventRecord) error,
	quarantine func(context.Context, projectEventPosition, error) error,
) error {
	fetched := client.PollRecords(ctx, 1)
	defer client.AllowRebalance()
	if problems := fetched.Errors(); len(problems) != 0 {
		problem := &problems[0]
		if errors.Is(problem.Err, kerr.OffsetOutOfRange) {
			return fmt.Errorf("kafka event retention gap in partition %d: %w", problem.Partition, problem.Err)
		}
		return problem.Err
	}
	for _, record := range fetched.Records() {
		work, cancel := context.WithTimeout(ctx, projectEventProcessTime)
		event, problem := decodeProjectEvent(record.Key, record.Value)
		var err error
		if problem == nil {
			err = accept(work, &event)
		} else {
			err = quarantine(work, projectEventPosition{Partition: record.Partition, Offset: record.Offset}, problem)
		}
		if err == nil {
			err = client.CommitRecords(work, record)
		}
		cancel()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func decodeProjectEvent(key, raw []byte) (projectEventRecord, error) {
	var event projectEventRecord
	if len(raw) > projectEventRecordBytes {
		return event, errors.New("kafka event record is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return projectEventRecord{}, errors.New("invalid kafka event record")
	}
	if err := event.validate(); err != nil {
		return projectEventRecord{}, err
	}
	if !bytes.Equal(key, event.Routing.key()) {
		return projectEventRecord{}, errors.New("kafka event key does not match its routing scope")
	}
	return event, nil
}

func (event *projectEventRecord) validate() error {
	if event.Version != projectEventVersion {
		return errors.New("unsupported kafka event version")
	}
	routing := event.Routing
	if routing.Organisation == "" || routing.ScopeKind != "project" || !wire.ValidProjectID(routing.Project) ||
		routing.Connection == "" || routing.Topic.Organisation() != routing.Organisation {
		return errors.New("invalid kafka event routing")
	}
	occurrence := event.Occurrence
	if occurrence.EventId == "" || occurrence.Name == "" || occurrence.Data == nil {
		return errors.New("invalid kafka event occurrence")
	}
	if _, err := time.Parse(time.RFC3339Nano, occurrence.Timestamp); err != nil {
		return errors.New("invalid kafka event timestamp")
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
	if s.cfg.ProjectEventKafka == nil || s.phase.now() == phaseReceiving {
		return
	}
	cfg := *s.cfg.ProjectEventKafka
	if cfg.Group == "" {
		cfg.Group = "connector-dispatch-v1"
	}
	publisher, err := openProjectEventPublisher(cfg)
	if err != nil {
		s.log("project event Kafka configuration is invalid")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-s.stop
		cancel()
	}()
	go func() {
		defer publisher.Close()
		for ctx.Err() == nil {
			if err := s.drainProjectEvents(ctx, func(ctx context.Context, event *projectEventRecord) error {
				return publishProjectEvent(ctx, publisher, event)
			}); err != nil && ctx.Err() == nil {
				s.log("project event outbox could not advance")
			}
			if !waitProjectEventWork(ctx) {
				return
			}
		}
	}()
	go func() {
		for ctx.Err() == nil {
			err := consumeProjectEvents(ctx, cfg, s.processProjectKafkaEvent, s.keepProjectEventQuarantine)
			if errors.Is(err, kerr.OffsetOutOfRange) {
				s.log("project event consumption paused after a Kafka retention gap")
				return
			}
			if err != nil && ctx.Err() == nil {
				s.log("project event Kafka consumer will reconnect")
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
// removes a pending pointer only after the broker acknowledges the entire batch.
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

func (s *Service) processProjectKafkaEvent(ctx context.Context, event *projectEventRecord) error {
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
	return store.RetryConflicts(5, errors.New("kafka event quarantine changed"), func() error {
		var entries []projectEventQuarantine
		object, err := s.cfg.Store.Get(ctx, projectEventQuarantineKey)
		if err != nil {
			return err
		}
		condition := store.Absent
		if object != nil {
			condition = store.Matching(object.ETag)
			if len(object.Data) > 16<<10 || json.Unmarshal(object.Data, &entries) != nil || len(entries) > 64 {
				return errors.New("invalid kafka event quarantine")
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
			return errors.New("kafka event quarantine exceeds its size limit")
		}
		_, err = s.cfg.Store.Put(ctx, projectEventQuarantineKey, raw, condition)
		return err
	})
}
