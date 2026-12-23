package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestProjectEventRecordScope(t *testing.T) {
	t.Parallel()

	event := projectEventRecord{
		Version: projectEventVersion,
		Occurrence: wire.MCPOccurrence{
			EventId: "pr-42-opened", Name: "pr.opened", Timestamp: "2026-12-21T10:00:00Z",
			Data: map[string]wire.JSONValue{"repositoryId": json.RawMessage(`"repo"`)},
		},
		Routing: projectEventRouting{
			Organisation: "org", Project: "project", ScopeKind: "project", Connection: "app",
			Topic: "urn:agentloops:topic:org:topic",
		},
	}
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	key := event.Routing.key()
	got, err := decodeProjectEvent(key, data)
	if err != nil || got.Routing != event.Routing || got.Occurrence.EventId != event.Occurrence.EventId {
		t.Fatalf("decode event = %+v, %v", got, err)
	}
	foreign := event.Routing
	foreign.Organisation = "other"
	if bytes.Equal(key, foreign.key()) {
		t.Fatal("different organisations share a record key")
	}
	if _, err := decodeProjectEvent(foreign.key(), data); err == nil {
		t.Fatal("accepted an event under a foreign key")
	}
	if _, err := decodeProjectEvent(key, append(data, []byte(" {}")...)); err == nil {
		t.Fatal("accepted trailing data")
	}
	event.Version++
	if err := event.validate(); err == nil {
		t.Fatal("accepted an unsupported record version")
	}
}

type retentionGapReader struct {
	committed, rebalanced bool
}

func (*retentionGapReader) PollRecords(context.Context, int) kgo.Fetches {
	return kgo.Fetches{{Topics: []kgo.FetchTopic{{Partitions: []kgo.FetchPartition{
		{Partition: 1, Err: kerr.OffsetOutOfRange},
		{Partition: 2, Records: []*kgo.Record{{Partition: 2, Offset: 10}}},
	}}}}}
}

func (r *retentionGapReader) AllowRebalance() { r.rebalanced = true }
func (r *retentionGapReader) CommitRecords(context.Context, ...*kgo.Record) error {
	r.committed = true
	return nil
}

func TestProjectEventConsumerStopsAtRetentionGap(t *testing.T) {
	t.Parallel()

	reader := &retentionGapReader{}
	err := consumeProjectEvent(t.Context(), reader, func(context.Context, *projectEventRecord) error {
		t.Fatal("the reader delivered an event after a retention gap")
		return nil
	}, func(context.Context, projectEventPosition, error) error {
		t.Fatal("the reader quarantined a later event after a retention gap")
		return nil
	})
	if !errors.Is(err, kerr.OffsetOutOfRange) || reader.committed || !reader.rebalanced {
		t.Fatalf("retention gap: %v, committed=%v, released=%v", err, reader.committed, reader.rebalanced)
	}
}

func TestProjectEventConsumerSeparatesFirstStartFromRetentionReset(t *testing.T) {
	t.Parallel()
	client, err := openProjectEventConsumer(ProjectEventKafkaConfig{
		Brokers: []string{"127.0.0.1:1"},
		Topic:   "test-project-events", Group: "test-project-consumer",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if got := client.OptValue(kgo.ConsumeStartOffset); got != kgo.NewOffset().AtStart() {
		t.Fatalf("first start must read retained events, got %v", got)
	}
	if got := client.OptValue(kgo.ConsumeResetOffset); got != kgo.NoResetOffset() {
		t.Fatalf("an expired checkpoint must stop consumption, got %v", got)
	}
}
