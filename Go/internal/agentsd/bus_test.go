package agentsd

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #4729, #10380: a machine publishes only what a poll it holds makes; a machine event stays
// on its own log, and a delivery for no poll it stands by on is not recorded.
func TestBusPublishesOnlyPollEvents(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	var mu sync.Mutex
	var sent []wire.BusEvent
	d.SetControlCapabilities(func() []string { return []string{wire.CapEventsBus1} })
	d.SetControlAsk(askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == wire.CallBusPublish.Name {
			mu.Lock()
			sent = append(sent, params.(wire.BusPublish).Events...)
			mu.Unlock()
		}
		return json.RawMessage(`{}`), nil
	}))
	took := func() []wire.BusEvent {
		t.Helper()
		d.publishBus()
		mu.Lock()
		defer mu.Unlock()
		out := sent
		sent = nil
		return out
	}

	// A machine event stays on this machine's own log (#10380).
	d.raise(wire.EventDraft{Name: "machine.woke", At: wire.DateOf(nowFunc()), Scope: macScope(), Sentence: "woke",
		Details: map[string]string{}})
	if got := took(); len(got) != 0 {
		t.Fatalf("published %+v", got)
	}

	// A delivery for no poll this machine stands by on is not recorded.
	subject := wire.Ref{Provider: "github", Type: "pr", Topic: "alexec/agents", ID: "4702"}
	bus := wire.BusEvent{Specversion: "1.0", ID: subject.String() + "@pr.merged", Type: "pr.merged", Provider: "github",
		Topic: "alexec/agents", Subject: &subject, Source: "github:alexec/agents", Time: "2026-11-11T17:02:11Z",
		Producer: "agents:machine:#linux-b"}
	raw, _ := json.Marshal(wire.BusDelivery{Event: bus})
	d.Told(wire.NotifyBusDeliver.Name, raw)
	d.Told(wire.NotifyBusDeliver.Name, raw)
	if again := took(); len(again) != 0 {
		t.Fatalf("a delivered event was published: %+v", again)
	}
	for _, ev := range d.eventsPage(&wire.EventsListRequest{Limit: 200}).Events {
		if ev.ID != nil && *ev.ID == bus.ID {
			t.Fatalf("an event of no poll here was recorded: %+v", ev)
		}
	}
}
