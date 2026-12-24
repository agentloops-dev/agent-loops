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

// eventLogFixture is a store with two projects (alex's and sam's), six project events a minute
// apart (the third and sixth are sam's), and the old bus log's four, half a minute after each.
func eventLogFixture(t *testing.T) *Service {
	t.Helper()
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
	return service
}

func eventLogIDs(page wire.EventLogPage) string {
	out := make([]string, 0, len(page.Events))
	for i := range page.Events {
		e := &page.Events[i]
		id := e.Event.ID
		if e.Older != nil && *e.Older {
			id += "*"
		}
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

// eventLogAll pages through events/log, size at a time, and answers the ids in order and the
// number of pages.
func eventLogAll(t *testing.T, service *Service, person string, admin bool, q wire.EventLogQuery, size int64) (string, int) {
	t.Helper()
	var got []string
	q.Limit = &size
	for pages := 1; pages <= 20; pages++ {
		page, err := service.eventLog(t.Context(), person, admin, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Events) > int(size) {
			t.Fatalf("a page of %d, asked for %d", len(page.Events), size)
		}
		if s := eventLogIDs(page); s != "" {
			got = append(got, s)
		}
		if !page.HasMore {
			if page.Next != nil {
				t.Fatalf("next with no more: %+v", page)
			}
			return strings.Join(got, " "), pages
		}
		q.Before = page.Next
	}
	t.Fatal("paging does not end")
	return "", 0
}

// #10379: events/log reads the project event log for the projects the caller may see, with the
// old bus log's envelopes marked older, newest first, a page at a time.
func TestEventLogMergesProjectAndOldBusLogs(t *testing.T) {
	t.Parallel()
	service := eventLogFixture(t)
	for _, size := range []int64{1, 2, 3, 100} {
		if got, _ := eventLogAll(t, service, "alex", false, wire.EventLogQuery{}, size); got != "e4 b3* e3 b2* b1* e1 b0* e0" {
			t.Errorf("page of %d: %q", size, got)
		}
	}
	first, err := service.eventLog(t.Context(), "alex", false, wire.EventLogQuery{})
	if err != nil || len(first.Events) != 8 || first.HasMore || first.Next != nil {
		t.Fatalf("%v %+v", err, first)
	}
	for _, e := range first.Events {
		if e.Event.Sealed != nil {
			t.Fatalf("events/log gave the sealed data: %+v", e)
		}
	}
	if e := first.Events[0].Event; e.Provider != "app" || e.Topic != "mine" || e.Type != "pr.opened" {
		t.Fatalf("project event row: %+v", e)
	}
	if e := first.Events[0].Event; e.Subject == nil || e.Subject.String() != "app:pr:repo#7" {
		t.Fatalf("project event subject: %+v", e.Subject)
	}
}

func TestEventLogShowsOnlyWhatTheCallerMaySee(t *testing.T) {
	t.Parallel()
	service := eventLogFixture(t)
	if got, _ := eventLogAll(t, service, "alex", true, wire.EventLogQuery{Provider: str("app")}, 2); got != "e5 e4 e3 e2 e1 e0" {
		t.Errorf("admin: %q", got)
	}
	if got, _ := eventLogAll(t, service, "sam", false, wire.EventLogQuery{Provider: str("app")}, 2); got != "e5 e2" {
		t.Errorf("sam: %q", got)
	}
}

func TestEventLogNarrowsAndEnds(t *testing.T) {
	t.Parallel()
	service := eventLogFixture(t)
	if got, pages := eventLogAll(t, service, "alex", false, wire.EventLogQuery{Type: str("agent.*")}, 1); got != "b3* b2* b1* b0*" || pages > 6 {
		t.Errorf("old only: %q in %d pages", got, pages)
	}
	if got, _ := eventLogAll(t, service, "alex", false, wire.EventLogQuery{Topic: str("Mine")}, 1); got != "e4 e3 e1 e0" {
		t.Errorf("topic: %q", got)
	}
	if _, err := service.eventLog(t.Context(), "alex", false, wire.EventLogQuery{Before: str("not a place")}); err == nil {
		t.Error("took a place it did not give")
	}
}
