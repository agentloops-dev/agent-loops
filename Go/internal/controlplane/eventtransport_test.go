package controlplane

import (
	"bytes"
	"encoding/json"
	"testing"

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
