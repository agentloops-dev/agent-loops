package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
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
	got, err := decodeProjectEvent(data)
	if err != nil || got.Routing != event.Routing || got.Occurrence.EventId != event.Occurrence.EventId {
		t.Fatalf("decode event = %+v, %v", got, err)
	}
	foreign := event.Routing
	foreign.Organisation = "other"
	if bytes.Equal(key, foreign.key()) {
		t.Fatal("different organisations share a record key")
	}
	if _, err := decodeProjectEvent(append(data, []byte(" {}")...)); err == nil {
		t.Fatal("accepted trailing data")
	}
	event.Version++
	if err := event.validate(); err == nil {
		t.Fatal("accepted an unsupported record version")
	}
}

var _ projectEventTransport = (*storeEventTransport)(nil)

func testProjectEvent(id string, project string) *projectEventRecord {
	return &projectEventRecord{
		Version: projectEventVersion,
		Occurrence: wire.MCPOccurrence{
			EventId: id, Name: "pr.opened", Timestamp: "2026-12-21T10:00:00Z",
			Data: map[string]wire.JSONValue{"repositoryId": json.RawMessage(`"repo"`), "number": json.RawMessage(`7`)},
		},
		Routing: projectEventRouting{
			Organisation: "org", Project: project, ScopeKind: "project", Connection: "app",
			Topic: "urn:agentloops:topic:org:topic",
		},
	}
}

// testProjectEventNow is the clock of the test transports: the fixture events are dated the day before.
var testProjectEventNow = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

func newTestTransport(backing store.Store) *storeEventTransport {
	transport := newStoreEventTransport(backing, func() time.Time { return testProjectEventNow })
	transport.idle = 5 * time.Millisecond
	return transport
}

// consumeUntil runs Consume until want events are accepted or it fails.
func consumeUntil(t *testing.T, transport projectEventTransport, want int) (ids []string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	err = transport.Consume(ctx, "test-group", func(_ context.Context, event *projectEventRecord) error {
		mu.Lock()
		defer mu.Unlock()
		ids = append(ids, event.Occurrence.EventId)
		if len(ids) == want {
			cancel()
		}
		return nil
	}, func(context.Context, projectEventPosition, error) error { return nil })
	if len(ids) == want && errors.Is(err, context.Canceled) {
		err = nil
	}
	return ids, err
}

func TestProjectEventTransportResumesAtCheckpoint(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	first := newTestTransport(backing)
	for i := range 3 {
		if err := first.Publish(t.Context(), testProjectEvent(fmt.Sprintf("e%d", i), "project")); err != nil {
			t.Fatal(err)
		}
	}
	// A partition with no checkpoint starts at its first retained event.
	if got, err := consumeUntil(t, first, 2); err != nil || len(got) != 2 || got[0] != "e0" || got[1] != "e1" {
		t.Fatalf("first run: %v, %v", got, err)
	}
	// A new process resumes at the durable checkpoint, not at the start.
	second := newTestTransport(backing)
	if err := second.Publish(t.Context(), testProjectEvent("e3", "project")); err != nil {
		t.Fatal(err)
	}
	second.now = func() time.Time { return testProjectEventNow.Add(time.Hour) }
	if got, err := consumeUntil(t, second, 2); err != nil || len(got) != 2 || got[0] != "e2" || got[1] != "e3" {
		t.Fatalf("second run: %v, %v", got, err)
	}
}

func TestProjectEventTransportStopsAtExpiredCheckpoint(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	transport := newTestTransport(backing)
	if err := transport.Publish(t.Context(), testProjectEvent("old", "project")); err != nil {
		t.Fatal(err)
	}
	if got, err := consumeUntil(t, transport, 1); err != nil || len(got) != 1 {
		t.Fatalf("consume: %v, %v", got, err)
	}
	// Retention removes events the checkpoint has not reached.
	for i := range projectEventRetained + 2 {
		if err := transport.Publish(t.Context(), testProjectEvent(fmt.Sprintf("n%d", i), "project")); err != nil {
			t.Fatal(err)
		}
	}
	// Move the checkpoint behind the retained range.
	key := projectEventCursorKey + "test-group/" + strconv.Itoa(projectEventPartition(&testProjectEvent("x", "project").Routing)) + ".json"
	object, err := backing.Get(t.Context(), key)
	if err != nil || object == nil {
		t.Fatalf("checkpoint: %v, %v", object, err)
	}
	if _, err := backing.Put(t.Context(), key, []byte(`{"next":0}`), store.Matching(object.ETag)); err != nil {
		t.Fatal(err)
	}
	_, err = consumeUntil(t, transport, 1)
	if !errors.Is(err, errProjectEventGap) {
		t.Fatalf("an expired checkpoint must stop consumption, got %v", err)
	}
}

func TestProjectEventTransportBoundsTheLog(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	transport := newTestTransport(backing)
	for i := range projectEventRetained + 20 {
		if err := transport.Publish(t.Context(), testProjectEvent(fmt.Sprintf("e%d", i), "project")); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := backing.List(t.Context(), projectEventLogPrefix)
	if err != nil || len(keys) != projectEventRetained {
		t.Fatalf("retained %d events, %v", len(keys), err)
	}
}

func TestProjectEventTransportTwoCopiesHandleEachEventOnce(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	a, b := newTestTransport(backing), newTestTransport(backing)
	const total = 40
	for i := range total {
		if err := a.Publish(t.Context(), testProjectEvent(fmt.Sprintf("e%d", i), fmt.Sprintf("project-%d", i%5))); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for _, transport := range []*storeEventTransport{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = transport.Consume(ctx, "test-group", func(_ context.Context, event *projectEventRecord) error {
				mu.Lock()
				defer mu.Unlock()
				seen[event.Occurrence.EventId]++
				if len(seen) == total {
					cancel()
				}
				return nil
			}, func(context.Context, projectEventPosition, error) error { return nil })
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != total {
		t.Fatalf("handled %d of %d events", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("event %s handled %d times", id, n)
		}
	}
}

func TestProjectEventTransportQuarantinesAForgedRecord(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	transport := newTestTransport(backing)
	if _, err := backing.Put(t.Context(), projectEventOffsetKey(3, 0), []byte(`{"version":1}`), store.Absent); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var at projectEventPosition
	err := transport.Consume(ctx, "test-group", func(context.Context, *projectEventRecord) error {
		t.Error("accepted an invalid record")
		return nil
	}, func(_ context.Context, position projectEventPosition, _ error) error {
		at = position
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || at != (projectEventPosition{Partition: 3, Offset: 0}) {
		t.Fatalf("quarantine at %+v, %v", at, err)
	}
}

func TestProjectEventTransportAgesOutOldEvents(t *testing.T) {
	t.Parallel()
	backing := store.NewMemory()
	transport := newTestTransport(backing)
	old := testProjectEvent("old", "project")
	old.Occurrence.Timestamp = testProjectEventNow.Add(-100 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	fresh := testProjectEvent("fresh", "project")
	fresh.Occurrence.Timestamp = testProjectEventNow.UTC().Format(time.RFC3339Nano)
	for _, event := range []*projectEventRecord{old, fresh, testProjectEvent("later", "project")} {
		if err := transport.Publish(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := backing.List(t.Context(), projectEventLogPrefix)
	if err != nil || len(keys) != 2 {
		t.Fatalf("kept %d events, %v", len(keys), err)
	}
}
