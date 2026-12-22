package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectPollTestConnector struct {
	poll func(map[string]any) json.RawMessage
}

func (f projectPollTestConnector) call(_ context.Context, _ int, method string, params any) (json.RawMessage, error) {
	switch method {
	case "server/discover":
		return mustRaw(map[string]any{
			"supportedVersions": []string{mcpevents.BetaProtocolVersion},
			"capabilities":      map[string]any{"extensions": map[string]any{mcpevents.ExtensionID: map[string]any{}}},
		}), nil
	case mcpEventsListMethod:
		return mustRaw(map[string]any{"events": []map[string]any{{"name": emailmcp.EventName, "delivery": []string{"poll"}}}, "resultType": "complete"}), nil
	case mcpEventsPollMethod:
		return f.poll(params.(map[string]any)), nil
	default:
		return nil, errors.New("unexpected request")
	}
}
func (projectPollTestConnector) notify(context.Context, string) error { return nil }
func (projectPollTestConnector) end()                                 {}

func TestProjectEmailPollUsesCommittedCursorAndOnlySendsReferences(t *testing.T) {
	t.Parallel()

	d := &Daemon{}
	source := wire.ProjectEventSource{ConnectionId: "project-email:p:1", TopicId: "urn:agentloops:topic:org:mail"}
	plan := &wire.ProjectEventPoll{Connector: "mailbox", Source: source, SubscriptionId: "email:mailbox", Cursor: new("held-cursor")}
	lease := wire.ProjectEventLeaseRequest{Scope: wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "p"},
		FolderId: "file:///project", Generation: new(wire.ProjectEventLeaseGeneration(7))}
	server := &eventServer{name: "mailbox", scope: "p", beta: true}
	conns := newMCPEventConns(nil)
	defer conns.endAll()
	const ref = "INBOX:17:9"
	ready := &mcpEventConn{c: projectPollTestConnector{poll: func(params map[string]any) json.RawMessage {
		if cursor := params["cursor"].(*string); cursor == nil || *cursor != "held-cursor" || params["_meta"] == nil {
			t.Fatalf("poll params: %+v", params)
		}
		return mustRaw(map[string]any{
			"resultType": "complete", "cursor": "current", "hasMore": true, "truncated": true,
			"events": []map[string]any{{
				"eventId": "email.received:" + ref, "name": emailmcp.EventName, "timestamp": "2026-12-21T23:00:00Z",
				"data": map[string]string{"id": ref, "subject": "private", "body": "private"},
			}},
		})
	}}}
	if err := ready.discoverEventsBeta(conns.timeout); err != nil {
		t.Fatal(err)
	}
	conns.held[server.pool()] = ready
	var batch wire.ProjectEventBatch
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != wire.CallBusProjectCommit.Name || batch.BatchId != "" {
			t.Fatalf("unexpected commit: %s", method)
		}
		batch = params.(wire.ProjectEventBatch)
		return mustRaw(wire.ProjectEventCommitResult{BatchId: batch.BatchId}), nil
	})
	more, err := d.pollProjectConnector(t.Context(), conns, server, &lease, plan, "")
	if err != nil || !more || batch.BatchId == "" || batch.Generation != 7 || deref(batch.Cursor) != "current" ||
		deref(batch.PreviousCursor) != "held-cursor" || batch.Truncated == nil || !*batch.Truncated || len(batch.Events) != 1 {
		t.Fatalf("poll did not commit its checkpoint: %+v, %t, %v", batch, more, err)
	}
	event := batch.Events[0]
	if len(event.Data) != 1 || string(event.Data["id"]) != `"INBOX:17:9"` || event.EventId != emailmcp.ProjectOccurrenceID(source.TopicId, ref) {
		t.Fatalf("poll did not project event references: %+v", event)
	}
}
