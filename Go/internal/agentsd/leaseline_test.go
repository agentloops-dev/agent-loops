package agentsd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A lease's line in `by` order (#4268).

func TestLeaseByReadsMinutesAndTimes(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 9, 14, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		raw  string
		want time.Time
	}{
		{`5`, at.Add(5 * time.Minute)},
		{`"5"`, at.Add(5 * time.Minute)},
		{`"14:30"`, at.Add(30 * time.Minute)},
		{`"2026-11-09T22:10:00Z"`, time.Date(2026, 11, 9, 22, 10, 0, 0, time.UTC)},
	} {
		got := leaseBy(json.RawMessage(tc.raw), at)
		if got == nil || !got.Time().Equal(tc.want) {
			t.Fatalf("%s: %v, want %v", tc.raw, got, tc.want)
		}
	}
	for _, raw := range []string{``, `0`, `"soon"`, `true`} {
		if got := leaseBy(json.RawMessage(raw), at); got != nil {
			t.Fatalf("%q: %v", raw, *got)
		}
	}
}

func TestTheLineIsInByOrder(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)
	when := func(m int) *wire.Date { d := wire.DateOf(at.Add(time.Duration(m) * time.Minute)); return &d }
	e := &leaseEntry{}
	w := func(id string, asked int, by *wire.Date) waiter {
		return waiter{AgentID: wire.UUID(id), AskedAt: wire.DateOf(at.Add(time.Duration(asked) * time.Second)), By: by}
	}
	same := func(wire.UUID) int { return 2 }
	places := []int{
		joinLine(e, w("none-1", 1, nil), same),
		joinLine(e, w("by-10", 2, when(10)), same),
		joinLine(e, w("by-5", 3, when(5)), same),
		joinLine(e, w("none-2", 4, nil), same),
		joinLine(e, w("by-5-later", 5, when(5)), same),
	}
	got := make([]string, 0, len(e.Line))
	for _, l := range e.Line {
		got = append(got, string(l.AgentID))
	}
	if strings.Join(got, " ") != "by-5 by-5-later by-10 none-1 none-2" || places[2] != 1 || places[3] != 4 || places[4] != 2 {
		t.Fatalf("%v %v", got, places)
	}
}

// A lease's line and the start queue go by the session's priority (#5848).

func lineDaemon(t *testing.T) (*Daemon, string) {
	t.Helper()
	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)
	t.Cleanup(d.stopFolderWatches)
	return d, t.TempDir()
}

func savePrioritised(t *testing.T, d *Daemon, folder string, state wire.AgentState, created wire.Date, p *wire.SessionPriority) wire.UUID {
	t.Helper()
	id := store.NewUUID()
	starter := store.NewUUID()
	if err := d.Store.Save(wire.Agent{ID: id, RuntimeID: "claude", Cwd: store.FolderURL(folder), State: state,
		CreatedAt: created, LastActivityAt: created, StartedByAgent: &starter, PrioritySet: p}); err != nil {
		t.Fatal(err)
	}
	d.refreshPriorities(map[wire.UUID]bool{id: true})
	return id
}

func TestLeaseLineOrdersSessionPriorities(t *testing.T) {
	t.Parallel()

	d, folder := lineDaemon(t)
	urgent, high, low, lowest := wire.SessionPriorityUrgent, wire.SessionPriorityHigh, wire.SessionPriorityLow, wire.SessionPriorityLowest
	holder := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	none1 := savePrioritised(t, d, folder, wire.AgentStateRunning, 2, nil)
	none2 := savePrioritised(t, d, folder, wire.AgentStateRunning, 3, nil)
	lowID := savePrioritised(t, d, folder, wire.AgentStateRunning, 4, &low)
	highID := savePrioritised(t, d, folder, wire.AgentStateRunning, 5, &high)
	urgentID := savePrioritised(t, d, folder, wire.AgentStateRunning, 6, &urgent)
	lowestID := savePrioritised(t, d, folder, wire.AgentStateRunning, 7, &lowest)
	at := now()
	d.leaseMu.Lock()
	d.loadLeases()
	e := &leaseEntry{Kind: "named", DisplayName: "build", Rules: standardRules, Line: []waiter{},
		Leases: []wire.Lease{{Resource: "build", DisplayName: "build", Holder: holder, GrantedAt: at, ExpiresAt: wire.DateOf(at.Time().Add(time.Hour))}}}
	arrivals := []wire.UUID{lowestID, none1, none2, lowID, highID, urgentID}
	places := make([]int, len(arrivals))
	for i, id := range arrivals {
		places[i] = joinLine(e, waiter{AgentID: id, AskedAt: wire.DateOf(at.Time().Add(time.Duration(i) * time.Second))}, d.lineRank)
	}
	ahead := higherAhead(e, none2, d.lineRank)
	d.book.Entries["build"] = e
	// The holder is not disturbed: the line only moves.
	held := len(e.Leases) == 1 && e.Leases[0].Holder == holder
	e.Leases = nil
	events := d.handOn("build", e)
	d.leaseMu.Unlock()
	if !held || !slices.Equal(places, []int{1, 1, 2, 3, 1, 1}) || ahead != 2 {
		t.Fatalf("held %v, places %v, ahead %d", held, places, ahead)
	}
	if len(events) != 1 || events[0].lease.Holder != urgentID {
		t.Fatalf("granted %+v, want the urgent session", events)
	}
	if got := lineOf(d, "build"); !slices.Equal(got, []wire.UUID{highID, none1, none2, lowID, lowestID}) {
		t.Fatalf("line %v", got)
	}
	raised := d.raiseLeaseEvent(&events[0])
	if raised == nil || raised.Details["priority"] != "urgent" || raised.Details["waited_seconds"] == "" {
		t.Fatalf("event %+v", raised)
	}
}

func TestAPriorityChangedWhileWaitingMovesItAhead(t *testing.T) {
	t.Parallel()

	d, folder := lineDaemon(t)
	low, high := wire.SessionPriorityLow, wire.SessionPriorityHigh
	first := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	second := savePrioritised(t, d, folder, wire.AgentStateRunning, 2, nil)
	waiting := savePrioritised(t, d, folder, wire.AgentStateRunning, 3, &low)
	at := now()
	d.leaseMu.Lock()
	d.loadLeases()
	e := &leaseEntry{Kind: "named", DisplayName: "ci", Rules: standardRules, Line: []waiter{},
		Leases: []wire.Lease{{Resource: "ci", DisplayName: "ci", Holder: store.NewUUID(), GrantedAt: at, ExpiresAt: wire.DateOf(at.Time().Add(time.Hour))}}}
	for i, id := range []wire.UUID{waiting, first, second} {
		joinLine(e, waiter{AgentID: id, AskedAt: wire.DateOf(at.Time().Add(time.Duration(i) * time.Second))}, d.lineRank)
	}
	d.book.Entries["ci"] = e
	d.leaseMu.Unlock()
	if got := lineOf(d, "ci"); got[2] != waiting {
		t.Fatalf("a low session first in time is behind: %v", got)
	}
	if _, err := d.setPriority(waiting, &high); err != nil {
		t.Fatal(err)
	}
	if got := lineOf(d, "ci"); got[0] != waiting || got[1] != first || got[2] != second {
		t.Fatalf("after low to high: %v", got)
	}
}

func TestStartQueueOrdersSessionPriorities(t *testing.T) {
	t.Parallel()

	// The machine at capacity, by the walk's file (#4748), from the first look: a look while
	// the machine is ok starts a queued helper (#4580), and the test reads the queue (#5980).
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, capacityOverrideFile), []byte("99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)
	t.Cleanup(d.stopFolderWatches)
	folder := t.TempDir()
	urgent, high, low, lowest := wire.SessionPriorityUrgent, wire.SessionPriorityHigh, wire.SessionPriorityLow, wire.SessionPriorityLowest
	last := savePrioritised(t, d, folder, wire.AgentStateQueued, 10, &lowest)
	lowID := savePrioritised(t, d, folder, wire.AgentStateQueued, 20, &low)
	highID := savePrioritised(t, d, folder, wire.AgentStateQueued, 30, &high)
	first := savePrioritised(t, d, folder, wire.AgentStateQueued, 40, &urgent)
	queue := d.helperQueue(folder)
	got := make([]wire.UUID, len(queue))
	for i, a := range queue {
		got[i] = a.ID
	}
	if want := []wire.UUID{first, highID, lowID, last}; !slices.Equal(got, want) {
		t.Fatalf("queue %v, want %v", got, want)
	}
}

func TestTheInLineReplySaysWhoIsAheadByPriority(t *testing.T) {
	t.Parallel()

	if got := placeWords(3, 2); got != "3rd in line; 2 sessions with a higher priority are ahead" {
		t.Fatal(got)
	}
	if got := placeWords(2, 1); got != "2nd in line; 1 session with a higher priority is ahead" {
		t.Fatal(got)
	}
	if got := placeWords(2, 0); got != "2nd in line" {
		t.Fatal(got)
	}
}

// A session queued by start_session with a #n label and no priority goes by its issue's
// priority before it starts (#5848): urgent work skips the queue.
func TestAQueuedSessionWithAHighIssueStartsBeforeAnOlderOne(t *testing.T) {
	t.Parallel()

	d, _, folder, _ := priorityDaemon(t, t.TempDir(), map[int][]string{77: {"priority:high"}})
	starter := store.NewUUID()
	older := seeded(t, d, folder, func(a *wire.Agent) {
		a.State, a.StartedByAgent, a.CreatedAt = wire.AgentStateQueued, &starter, 10
	})
	d.noteLineage(nil, older)
	newer := seeded(t, d, folder, func(a *wire.Agent) {
		a.State, a.StartedByAgent, a.CreatedAt = wire.AgentStateQueued, &starter, 20
		withRefs(a, "github", "alexec/agents", "#77")
	})
	d.noteLineage(nil, newer)
	settlePriorities(d)
	wantPriority(t, d, newer.ID, "high", wire.SessionPrioritySourceIssue)
	q := d.helperQueue(folder)
	if len(q) != 2 || q[0].ID != newer.ID || q[1].ID != older.ID {
		t.Fatalf("queue %v", q)
	}
}
