package controlplane

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10379: events/log reads the project event log for the projects the caller may see, with the
// old bus log's envelopes marked older, newest first, a page at a time.
func TestEventLogMergesProjectAndOldBusLogs(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	service := &Service{cfg: Config{Store: st, ProjectEvents: true}, records: records.New(st)}
	ctx := t.Context()
	for _, p := range []struct{ id, owner string }{{"mine", "alex"}, {"theirs", "sam"}} {
		_, err := service.records.ChangeProject(ctx, p.id, func(*records.Project) (*records.Project, error) {
			return &records.Project{ID: p.id, Name: p.id, Owner: p.owner, MadeAt: records.Now()}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	transport := newTestTransport(st)
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	// Six project events a minute apart, in two projects, and the old bus log's four between them.
	for i := range 6 {
		project := "mine"
		if i%3 == 2 {
			project = "theirs"
		}
		event := testProjectEvent(fmt.Sprintf("e%d", i), project)
		event.Occurrence.Timestamp = at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		if err := transport.Publish(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		when := at.Add(time.Duration(i)*time.Minute + 30*time.Second)
		bus := wire.BusEvent{Specversion: "1.0", ID: fmt.Sprintf("b%d", i), Type: "agent.started", Provider: "agents", Topic: "mac",
			Source: "agents:mac", Time: when.Format(time.RFC3339Nano), Producer: "agents:machine:#mac",
			Sealed: []wire.BusSealedData{{}}}
		raw, _ := json.Marshal(bus)
		if _, err := st.Put(ctx, busLogKey(busOf("alex"), when, fmt.Sprintf("%02d", i)), raw, store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(page wire.EventLogPage) string {
		out := make([]string, 0, len(page.Events))
		for _, e := range page.Events {
			id := e.Event.ID
			if e.Older != nil && *e.Older {
				id += "*"
			}
			out = append(out, id)
		}
		return strings.Join(out, " ")
	}
	all := func(person string, admin bool, q wire.EventLogQuery, size int64) (string, int) {
		t.Helper()
		var got []string
		pages := 0
		q.Limit = &size
		for {
			page, err := service.eventLog(ctx, person, admin, q)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Events) > int(size) {
				t.Fatalf("a page of %d, asked for %d", len(page.Events), size)
			}
			pages++
			if s := ids(page); s != "" {
				got = append(got, s)
			}
			if !page.HasMore {
				if page.Next != nil {
					t.Fatalf("next with no more: %+v", page)
				}
				return strings.Join(got, " "), pages
			}
			if pages > 20 {
				t.Fatal("paging does not end")
			}
			q.Before = page.Next
		}
	}
	// Alex's own projects, and the old bus log with its mark, whatever the page size.
	const mine = "e4 b3* e3 b2* b1* e1 b0* e0"
	for _, size := range []int64{1, 2, 3, 100} {
		if got, _ := all("alex", false, wire.EventLogQuery{}, size); got != mine {
			t.Errorf("page of %d: %q, want %q", size, got, mine)
		}
	}
	// The sealed copy never leaves the control plane.
	first, err := service.eventLog(ctx, "alex", false, wire.EventLogQuery{})
	if err != nil || len(first.Events) != 8 || first.HasMore || first.Next != nil {
		t.Fatalf("%v %+v", err, first)
	}
	for _, e := range first.Events {
		if e.Event.Sealed != nil {
			t.Fatalf("events/log gave the sealed data: %+v", e)
		}
	}
	if first.Events[0].Event.Provider != "app" || first.Events[0].Event.Topic != "mine" || first.Events[0].Event.Type != "pr.opened" {
		t.Fatalf("project event row: %+v", first.Events[0].Event)
	}
	// An admin reads every project; another person reads neither.
	if got, _ := all("alex", true, wire.EventLogQuery{Provider: str("app")}, 2); got != "e5 e4 e3 e2 e1 e0" {
		t.Errorf("admin: %q", got)
	}
	if got, _ := all("sam", false, wire.EventLogQuery{Provider: str("app")}, 2); got != "e5 e2" {
		t.Errorf("sam: %q", got)
	}
	// A filter that finds few still ends, and keeps its place.
	if got, pages := all("alex", false, wire.EventLogQuery{Type: str("agent.*")}, 1); got != "b3* b2* b1* b0*" || pages > 6 {
		t.Errorf("old only: %q in %d pages", got, pages)
	}
	if got, _ := all("alex", false, wire.EventLogQuery{Topic: str("Mine")}, 1); got != "e4 e3 e1 e0" {
		t.Errorf("topic: %q", got)
	}
	if _, err := service.eventLog(ctx, "alex", false, wire.EventLogQuery{Before: str("not a place")}); err == nil {
		t.Error("took a place it did not give")
	}
}
