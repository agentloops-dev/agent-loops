package leadtargets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

func uuid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func issue(n int) Target {
	return Target{Kind: KindIssue, Ref: fmt.Sprintf("github:issue:acme/app#%d", n)}
}

// ledger is a scope of one machine that has cut over (#8108).
func ledger(now *time.Time) Ledger {
	l := Ledger{Store: store.NewMemory(), Key: "scope.json"}
	if now != nil {
		l.Now = func() time.Time { return *now }
	}
	if cut, _, err := l.MarkImported(context.Background(), "host-0"); err != nil || !cut {
		panic(fmt.Sprintf("cutover: %v %v", cut, err))
	}
	return l
}

// One reservation for each target: of many racing starts, one makes the lead and the others
// get it (#8105).
func TestReserveRaceGivesOneLead(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	var wg sync.WaitGroup
	leads := make([]Lead, 12)
	made := make([]bool, 12)
	for n := range leads {
		wg.Go(func() {
			var err error
			leads[n], made[n], err = l.Reserve(ctx, fmt.Sprintf("host-%d", n%3), issue(1), uuid(n+1), uuid(100+n))
			if err != nil {
				t.Errorf("reserve %d: %v", n, err)
			}
		})
	}
	wg.Wait()
	count := 0
	for n := range leads {
		if made[n] {
			count++
		}
		if leads[n].Session != leads[0].Session || leads[n].State != Pending {
			t.Fatalf("start %d got %+v, start 0 %+v", n, leads[n], leads[0])
		}
	}
	if count != 1 {
		t.Fatalf("%d starts made the lead, want 1", count)
	}
}

// A retry with the same request gets the same lead, and a timeout does not release it: only Set
// does.
func TestReserveRetryAndRelease(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	first, made, err := l.Reserve(ctx, "host", issue(2), uuid(1), uuid(9))
	if err != nil || !made {
		t.Fatalf("first: %+v %v %v", first, made, err)
	}
	again, made, err := l.Reserve(ctx, "host", issue(2), uuid(1), uuid(9))
	if err != nil || made || again.Session != first.Session {
		t.Fatalf("retry: %+v %v %v", again, made, err)
	}
	if _, err := l.Set(ctx, issue(2), uuid(5), Active, ""); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("another session's set: %v", err)
	}
	active, err := l.Set(ctx, issue(2), uuid(1), Active, "")
	if err != nil || active.State != Active || active.Version != first.Version+1 {
		t.Fatalf("active: %+v %v", active, err)
	}
	moved, err := l.Set(ctx, issue(2), uuid(1), Active, "other")
	if err != nil || moved.Machine != "other" || moved.Session != uuid(1) {
		t.Fatalf("moved: %+v %v", moved, err)
	}
	if _, err := l.Set(ctx, issue(2), uuid(1), Ended, ""); err != nil {
		t.Fatal(err)
	}
	next, made, err := l.Reserve(ctx, "host", issue(2), uuid(2), uuid(10))
	if err != nil || !made || next.Session != uuid(2) || next.Version <= moved.Version {
		t.Fatalf("after the end: %+v %v %v", next, made, err)
	}
}

// At the cap a new target is refused while every record is kept, and the leads there stay; an
// ended pointer makes room for it (#8445), and an ended lead goes after 90 days.
func TestCapAndEndedPointer(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	l := Ledger{Store: store.NewMemory(), Key: "scope.json", Now: func() time.Time { return now }}
	cut := now
	full := Record{Leads: map[string]Lead{}, Cutover: &cut}
	for n := range MaxLeads {
		full.Leads[issue(n).key()] = Lead{Target: issue(n), Session: uuid(n + 1), Machine: "host", State: Pending, Version: 1, At: now}
	}
	data, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Store.Put(ctx, l.Key, data, store.Absent); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Reserve(ctx, "host", issue(MaxLeads), uuid(MaxLeads+1), ""); !errors.Is(err, ErrFull) {
		t.Fatalf("over the cap: %v", err)
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(7)}); err != nil || answer.Lead == nil || answer.Lead.Session != uuid(8) {
		t.Fatalf("a lead at the cap: %+v %v", answer, err)
	}
	if _, err := l.Set(ctx, issue(7), uuid(8), Ended, ""); err != nil {
		t.Fatal(err)
	}
	if _, made, err := l.Reserve(ctx, "host", issue(MaxLeads), uuid(MaxLeads+1), ""); err != nil || !made {
		t.Fatalf("an ended pointer makes room: %v %v", made, err)
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(7)}); err != nil || answer.Lead != nil {
		t.Fatal("the ended pointer is kept at the cap")
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(8)}); err != nil || answer.Lead == nil || !answer.Lead.Live() {
		t.Fatalf("a live lead went at the cap: %+v %v", answer, err)
	}
	if _, err := l.Set(ctx, issue(9), uuid(10), Ended, ""); err != nil {
		t.Fatal(err)
	}
	now = now.Add(KeptEnded)
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookup, Target: issue(9)}); err != nil || answer.Lead != nil {
		t.Fatal("an ended lead is kept past 90 days")
	}
}

// At a cap full of ended pointers the oldest goes first, and a record with Autopilot's choice
// or a conflict stays (#8445).
func TestCapDropsOldestEndedPointer(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	l := Ledger{Store: store.NewMemory(), Key: "scope.json", Now: func() time.Time { return now }}
	cut := now
	full := Record{Leads: map[string]Lead{}, Cutover: &cut}
	for n := range MaxLeads {
		lead := Lead{Target: issue(n), Session: uuid(n + 1), Machine: "host", State: Ended, Version: 1,
			At: now.Add(-time.Duration(MaxLeads-n) * time.Minute)}
		switch n {
		case 0:
			lead.Autopilot = true
		case 1:
			lead.Conflicts = []Claim{{Session: uuid(9000), Machine: "host", State: Active}}
		}
		full.Leads[issue(n).key()] = lead
	}
	data, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Store.Put(ctx, l.Key, data, store.Absent); err != nil {
		t.Fatal(err)
	}
	if _, made, err := l.Reserve(ctx, "host", issue(MaxLeads), uuid(MaxLeads+1), ""); err != nil || !made {
		t.Fatalf("at a cap of ended pointers: %v %v", made, err)
	}
	r, err := l.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Leads) != MaxLeads {
		t.Fatalf("%d records, want %d", len(r.Leads), MaxLeads)
	}
	for n, want := range map[int]bool{0: true, 1: true, 2: false, 3: true} {
		if _, ok := r.Leads[issue(n).key()]; ok != want {
			t.Fatalf("record %d kept %v, want %v", n, ok, want)
		}
	}
}

func TestApplyRefusals(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	a, err := l.Apply(ctx, "host", &Request{Operation: OpReserve, Target: Target{Kind: "epic", Ref: "x"}, Session: uuid(1)})
	if err != nil || a.Refusal != RefusalInvalid {
		t.Fatalf("a kind that is no target: %+v %v", a, err)
	}
	a, err = l.Apply(ctx, "host", &Request{Operation: OpReserve, Target: issue(1), Session: uuid(1)})
	if err != nil || !a.Made || a.Lead == nil {
		t.Fatalf("reserve: %+v %v", a, err)
	}
	a, err = l.Apply(ctx, "other", &Request{Operation: OpSet, Target: issue(1), Session: uuid(1), State: Active, Moved: true})
	if err != nil || a.Lead == nil || a.Lead.Machine != "other" {
		t.Fatalf("moved: %+v %v", a, err)
	}
	a, err = l.Apply(ctx, "other", &Request{Operation: OpSnapshot})
	if err != nil || len(a.Leads) != 1 {
		t.Fatalf("the host's leads: %+v %v", a, err)
	}
}

type countingStore struct {
	store.Store
	reads  int
	writes int
}

func (s *countingStore) Get(ctx context.Context, key string) (*store.Object, error) {
	s.reads++
	return s.Store.Get(ctx, key)
}

func (s *countingStore) Put(ctx context.Context, key string, data []byte, condition store.Condition) (string, error) {
	s.writes++
	return s.Store.Put(ctx, key, data, condition)
}

func TestLookupReadsLeadAndCutoverOnce(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	host := "host-0"
	target := issue(1)
	if _, _, err := l.Reserve(ctx, host, target, uuid(1), ""); err != nil {
		t.Fatal(err)
	}
	if err := l.MarkScheduled(ctx, host); err != nil {
		t.Fatal(err)
	}
	counted := &countingStore{Store: l.Store}
	l.Store = counted

	answer, err := l.Apply(ctx, host, &Request{Operation: OpLookup, Target: target})
	if err != nil || answer.Lead == nil || answer.Lead.Session != uuid(1) ||
		!answer.Cutover || !answer.Imported || !answer.Scheduled {
		t.Fatalf("lookup: %+v, %v", answer, err)
	}
	if counted.reads != 1 {
		t.Fatalf("lookup read the store %d times, want 1", counted.reads)
	}
}

// LookupMany reads the live leads of many targets with one read (#8106): an ended lead and a
// target with none are left out, and more than MaxLookup targets is refused.
func TestLookupManyGivesLiveLeads(t *testing.T) {
	ctx := context.Background()
	l := ledger(nil)
	for n := 1; n <= 3; n++ {
		if _, _, err := l.Reserve(ctx, "host", issue(n), uuid(n), uuid(100+n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Set(ctx, issue(2), uuid(2), Ended, ""); err != nil {
		t.Fatal(err)
	}
	answer, err := l.Apply(ctx, "other", &Request{Operation: OpLookupMany, Targets: []Target{issue(1), issue(2), issue(3), issue(4)}})
	if err != nil || answer.Refusal != "" {
		t.Fatalf("lookup-many: %+v, %v", answer, err)
	}
	if len(answer.Leads) != 2 || answer.Leads[0].Target != issue(1) || answer.Leads[1].Target != issue(3) {
		t.Fatalf("want the live leads of 1 and 3, got %+v", answer.Leads)
	}
	many := make([]Target, MaxLookup+1)
	for n := range many {
		many[n] = issue(n + 1)
	}
	if answer, err := l.Apply(ctx, "host", &Request{Operation: OpLookupMany, Targets: many}); err != nil || answer.Refusal != RefusalInvalid {
		t.Fatalf("over MaxLookup: %+v, %v", answer, err)
	}
}

func TestMigrationBatchesReadAndWriteOnce(t *testing.T) {
	ctx := t.Context()
	l := ledger(nil)
	if _, err := l.Import(ctx, "host-0", issue(1), uuid(1), Active); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Enroll(ctx, issue(1), false, false); err != nil {
		t.Fatal(err)
	}
	counted := &countingStore{Store: l.Store}
	l.Store = counted
	imports := Request{Operation: OpImportMany, Imports: []ImportEntry{
		{Target: issue(1), Session: uuid(1), State: Active},
		{Target: issue(1), Session: uuid(2), State: Queued},
		{Target: issue(2), Session: uuid(3), State: Ended},
	}}
	enroll := Request{Operation: OpEnrollMany, Targets: []Target{issue(1), issue(2), issue(3)}}
	for i, request := range []Request{imports, enroll, imports, enroll} {
		counted.reads, counted.writes = 0, 0
		answer, err := l.Apply(ctx, "host-0", &request)
		if err != nil || answer.Err() != nil {
			t.Fatalf("%s: %+v, %v", request.Operation, answer, err)
		}
		wantWrites := 0
		if i < 2 {
			wantWrites = 1
		}
		if counted.reads != 1 || counted.writes != wantWrites {
			t.Fatalf("%s: %d reads and %d writes, want 1 and %d", request.Operation, counted.reads, counted.writes, wantWrites)
		}
		if request.Operation == OpImportMany &&
			(len(answer.Imports) != 3 || !answer.Imports[0].Holder || answer.Imports[1].Holder || !answer.Imports[2].Holder) {
			t.Fatalf("import results: %+v", answer.Imports)
		}
	}
	r, err := l.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := r.Leads[issue(1).key()]
	if first.Autopilot || !first.AutopilotSet || len(first.Conflicts) != 1 || first.Conflicts[0].Session != uuid(2) {
		t.Fatalf("explicit choice and claim: %+v", first)
	}
	if !r.Leads[issue(2).key()].Autopilot || !r.Leads[issue(3).key()].Autopilot {
		t.Fatalf("missing enrollment: %+v", r.Leads)
	}
	for _, request := range []Request{
		{Operation: OpImportMany, Imports: make([]ImportEntry, MaxMigrationBatch+1)},
		{Operation: OpEnrollMany, Targets: make([]Target, MaxMigrationBatch+1)},
	} {
		counted.reads = 0
		if answer, err := l.Apply(ctx, "host-0", &request); err != nil || answer.Refusal != RefusalInvalid || counted.reads != 0 {
			t.Fatalf("oversized %s: %+v, %v, %d reads", request.Operation, answer, err, counted.reads)
		}
	}
}

func TestLoadDropsOldPlanningLaneLead(t *testing.T) {
	ctx := context.Background()
	l := Ledger{Store: store.NewMemory(), Key: "scope.json"}
	old := []byte(`{
		"revision": 1,
		"leads": {
			"lane github:lane:acme/app#old": {
				"target": {"kind": "lane", "ref": "github:lane:acme/app#old"},
				"session": "00000000-0000-4000-8000-000000000001",
				"state": "active"
			},
			"issue github:issue:acme/app#2": {
				"target": {"kind": "issue", "ref": "github:issue:acme/app#2"},
				"session": "00000000-0000-4000-8000-000000000002",
				"state": "active"
			}
		}
	}`)
	if _, err := l.Store.Put(ctx, l.Key, old, store.Absent); err != nil {
		t.Fatal(err)
	}
	record, err := l.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Leads) != 1 || record.Leads[issue(2).key()].Session != uuid(2) {
		t.Fatalf("expected only the issue lead, got %+v", record.Leads)
	}
}
