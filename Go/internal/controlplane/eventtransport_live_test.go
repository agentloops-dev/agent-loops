//go:build live

package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl"
	kplain "github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

// Broker conformance for a managed Kafka broker (#10333, T043 of #10129).
// Run: AGENTS_KAFKA_BROKERS=host:port AGENTS_KAFKA_USER=u AGENTS_KAFKA_PASSWORD=p
// [AGENTS_KAFKA_SASL=plain|scram-sha-256|scram-sha-512] go test -tags live -run TestLiveKafka ./internal/controlplane/
// Secrets come from the environment, never from the repo.

func liveKafkaConfig(t *testing.T) ProjectEventKafkaConfig {
	t.Helper()
	brokers := os.Getenv("AGENTS_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("AGENTS_KAFKA_BROKERS is not set")
	}
	user, pass := os.Getenv("AGENTS_KAFKA_USER"), os.Getenv("AGENTS_KAFKA_PASSWORD")
	var mech sasl.Mechanism
	switch strings.ToLower(os.Getenv("AGENTS_KAFKA_SASL")) {
	case "", "plain":
		mech = kplain.Auth{User: user, Pass: pass}.AsMechanism()
	case "scram-sha-256":
		mech = scram.Auth{User: user, Pass: pass}.AsSha256Mechanism()
	case "scram-sha-512":
		mech = scram.Auth{User: user, Pass: pass}.AsSha512Mechanism()
	default:
		t.Fatal("unknown AGENTS_KAFKA_SASL")
	}
	id := fmt.Sprintf("conf%d", time.Now().UnixNano())
	return ProjectEventKafkaConfig{
		Brokers: strings.Split(brokers, ","), Mechanism: mech,
		Topic: "agentloops." + id + ".events.v1", Group: "group-" + id,
	}
}

func liveEvent(org, project, id string) *projectEventRecord {
	return &projectEventRecord{
		Version: projectEventVersion,
		Occurrence: wire.MCPOccurrence{
			EventId: id, Name: "pr.opened", Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			Data: map[string]wire.JSONValue{"n": json.RawMessage(`1`)},
		},
		Routing: projectEventRouting{
			Organisation: org, Project: project, ScopeKind: "project", Connection: "app",
			Topic: wire.VerifiedEventTopicId("urn:agentloops:topic:" + org + ":t"),
		},
	}
}

func liveTopic(t *testing.T, c ProjectEventKafkaConfig, partitions int32) *kgo.Client {
	t.Helper()
	opts, err := c.options()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := kgo.NewClient(opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		del := kmsg.NewPtrDeleteTopicsRequest()
		del.TopicNames = []string{c.Topic}
		del.TimeoutMillis = 30000
		_, _ = del.RequestWith(context.Background(), admin)
		admin.Close()
	})
	create := kmsg.NewPtrCreateTopicsRequest()
	topic := kmsg.NewCreateTopicsRequestTopic()
	topic.Topic, topic.NumPartitions, topic.ReplicationFactor = c.Topic, partitions, -1
	create.Topics = append(create.Topics, topic)
	create.TimeoutMillis = 30000
	resp, err := create.RequestWith(t.Context(), admin)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if err := kerr.ErrorForCode(resp.Topics[0].ErrorCode); err != nil {
		t.Fatalf("create topic: %v", err)
	}
	return admin
}

// liveConsumeOne runs one consumer step with a new client, as a restarted
// control-plane process would: accept, then commit.
func liveConsumeOne(ctx context.Context, c ProjectEventKafkaConfig) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	client, err := openProjectEventConsumer(c)
	if err != nil {
		return "", err
	}
	defer client.Close()
	var got string
	for got == "" {
		err := consumeProjectEvent(ctx, client, func(_ context.Context, e *projectEventRecord) error {
			got = e.Occurrence.EventId
			return nil
		}, func(context.Context, projectEventPosition, error) error { return errors.New("quarantined") })
		if err != nil {
			return "", err
		}
	}
	return got, nil
}

func TestLiveKafkaDeliveryOrderAndCheckpoint(t *testing.T) {
	c := liveKafkaConfig(t)
	liveTopic(t, c, 2)
	pub, err := openProjectEventPublisher(c)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	for _, e := range []*projectEventRecord{
		liveEvent("org", "project-1", "a"), liveEvent("org", "project-1", "b"), liveEvent("org", "project-2", "x"),
	} {
		if err := publishProjectEvent(t.Context(), pub, e); err != nil {
			t.Fatal(err)
		}
	}
	// A new group starts at the first retained event, then each run commits
	// one record: a replacement client resumes after the checkpoint.
	seen := map[string]bool{}
	for range 3 {
		id, err := liveConsumeOne(t.Context(), c)
		if err != nil {
			t.Fatalf("consume: %v", err)
		}
		if seen[id] {
			t.Fatalf("event %q delivered twice after its commit", id)
		}
		seen[id] = true
	}
	if !seen["a"] || !seen["b"] || !seen["x"] {
		t.Fatalf("delivered %v, want a, b and x", seen)
	}
}

func TestLiveKafkaStopsOnExpiredCheckpoint(t *testing.T) {
	c := liveKafkaConfig(t)
	admin := liveTopic(t, c, 1)
	pub, err := openProjectEventPublisher(c)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	for _, id := range []string{"a", "b", "c"} {
		if err := publishProjectEvent(t.Context(), pub, liveEvent("org", "project-1", id)); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := liveConsumeOne(t.Context(), c); err != nil || id != "a" {
		t.Fatalf("first event = %q, %v", id, err)
	}
	// Expire the checkpoint: delete records up to the end of the log.
	list := kmsg.NewPtrListOffsetsRequest()
	lt := kmsg.NewListOffsetsRequestTopic()
	lt.Topic = c.Topic
	lp := kmsg.NewListOffsetsRequestTopicPartition()
	lp.Partition, lp.Timestamp = 0, -1
	lt.Partitions = append(lt.Partitions, lp)
	list.Topics = append(list.Topics, lt)
	ends, err := list.RequestWith(t.Context(), admin)
	if err != nil || len(ends.Topics) == 0 || len(ends.Topics[0].Partitions) == 0 {
		t.Fatalf("list end offsets: %v", err)
	}
	del := kmsg.NewPtrDeleteRecordsRequest()
	dt := kmsg.NewDeleteRecordsRequestTopic()
	dt.Topic = c.Topic
	dp := kmsg.NewDeleteRecordsRequestTopicPartition()
	dp.Partition, dp.Offset = 0, ends.Topics[0].Partitions[0].Offset
	dt.Partitions = append(dt.Partitions, dp)
	del.Topics = append(del.Topics, dt)
	del.TimeoutMillis = 30000
	dres, err := del.RequestWith(t.Context(), admin)
	if err != nil {
		t.Fatalf("delete records: %v", err)
	}
	if err := kerr.ErrorForCode(dres.Topics[0].Partitions[0].ErrorCode); err != nil {
		t.Fatalf("delete records: %v", err)
	}
	if err := publishProjectEvent(t.Context(), pub, liveEvent("org", "project-1", "d")); err != nil {
		t.Fatal(err)
	}
	id, err := liveConsumeOne(t.Context(), c)
	if id != "" || !errors.Is(err, kerr.OffsetOutOfRange) {
		t.Fatalf("expired checkpoint: delivered %q, err %v; want a stop with OffsetOutOfRange", id, err)
	}
}
