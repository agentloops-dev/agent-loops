package agentsd

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session refused by project admission does not hold a lease it cannot use (#8360).

const refusedWords = "too many starts in the last 24 hours"

func refuseTurn(d *Daemon, id wire.UUID) {
	why := refusedWords
	d.change(id, func(a *wire.Agent) { a.CapacityWait = &why })
}

func admitTurn(d *Daemon, id wire.UUID) {
	d.change(id, func(a *wire.Agent) { a.CapacityWait = nil })
}

func leaseAdmissionDaemon(t *testing.T) (*Daemon, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The test drives admission itself. Do not let lease events start real turns.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return &Daemon{Store: st, ctx: ctx, jobBook: jobBook{jobsDone: true}}, t.TempDir()
}

func buildLine(d *Daemon, ids ...wire.UUID) *leaseEntry {
	d.leaseMu.Lock()
	defer d.leaseMu.Unlock()
	d.loadLeases()
	e := &leaseEntry{Kind: "named", DisplayName: "build", Rules: standardRules, Line: []waiter{}}
	for i, id := range ids {
		e.Line = append(e.Line, waiter{AgentID: id, AskedAt: wire.Date(i + 1)})
	}
	d.book.Entries["build"] = e
	return e
}

func TestARefusedSessionIsPassedOverAndKeepsItsPlace(t *testing.T) {
	t.Parallel()

	d, folder := leaseAdmissionDaemon(t)
	first := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	second := savePrioritised(t, d, folder, wire.AgentStateRunning, 2, nil)
	refuseTurn(d, first)
	e := buildLine(d, first, second)

	d.leaseMu.Lock()
	events := d.handOn("build", e)
	d.leaseMu.Unlock()
	if len(events) != 1 || events[0].lease.Holder != second {
		t.Fatalf("granted %+v, want the second", events)
	}
	if got := lineOf(d, "build"); len(got) != 1 || got[0] != first {
		t.Fatalf("line %v, want the first still in it", got)
	}

	// The second gives it back: the first is still refused, so it waits.
	d.leaseMu.Lock()
	e.Leases = nil
	events = d.handOn("build", e)
	d.leaseMu.Unlock()
	if len(events) != 0 {
		t.Fatalf("granted %+v to a refused session", events)
	}

	// Its turn gets a place: the line serves it, and the running turn has it.
	admitTurn(d, first)
	d.leasesAdmitted(first, true)
	if got := holdersOf(d, "build"); len(got) != 1 || got[0] != first {
		t.Fatalf("holders %v, want the first", got)
	}
}

func TestALeaseGoesOnWhenItsHoldersTurnIsRefused(t *testing.T) {
	t.Parallel()

	d, folder := leaseAdmissionDaemon(t)
	first := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	second := savePrioritised(t, d, folder, wire.AgentStateRunning, 2, nil)
	third := savePrioritised(t, d, folder, wire.AgentStateRunning, 3, nil)
	e := buildLine(d, first, second, third)

	d.leaseMu.Lock()
	events := d.handOn("build", e)
	d.leaseMu.Unlock()
	if len(events) != 1 || events[0].lease.Holder != first {
		t.Fatalf("granted %+v, want the first", events)
	}

	// The grant wakes the first, and admission refuses its turn.
	refuseTurn(d, first)
	d.leasesRefused(first, refusedWords)
	if got := holdersOf(d, "build"); len(got) != 1 || got[0] != second {
		t.Fatalf("holders %v, want the second at once", got)
	}
	if got := lineOf(d, "build"); len(got) != 2 || got[0] != first || got[1] != third {
		t.Fatalf("line %v, want the first back in its place before the third", got)
	}

	// A grant the holder had a turn with stays with it.
	d.leaseMu.Lock()
	secondGrant := d.unused[second]["build"]
	secondLease := e.Leases[0]
	d.leaseMu.Unlock()
	if secondGrant == nil {
		t.Fatal("the second grant must be unused before admission")
	}
	d.leasesAdmitted(second, false)
	refuseTurn(d, second)
	d.leasesRefused(second, refusedWords)
	if got := holdersOf(d, "build"); len(got) != 1 || got[0] != second {
		t.Fatalf("holders %v, want the second to keep a lease it used", got)
	}

	// A failed wake for that grant can arrive after another turn used it.
	d.passOnFailedWake(secondLease, secondGrant, "wake refused")
	if got := holdersOf(d, "build"); len(got) != 1 || got[0] != second {
		t.Fatalf("holders %v, want the second to keep its used lease after the failed wake", got)
	}
}
