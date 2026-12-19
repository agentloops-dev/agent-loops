package agentsd

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A lease that comes to a waiting session runs from the start of the turn it wakes, not from
// the grant (#9745).
func TestAWokenHoldersLeaseRunsFromItsTurn(t *testing.T) {
	at := time.Date(2026, 12, 17, 7, 42, 0, 0, time.UTC)
	setClock := func(m int) { setNowFunc(func() time.Time { return at.Add(time.Duration(m) * time.Minute) }) }
	setClock(0)
	t.Cleanup(func() { setNowFunc(time.Now) })

	d, folder := leaseAdmissionDaemon(t)
	first := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	e := buildLine(d, first)
	fifteen := int64(15)
	e.Line[0].Minutes = &fifteen

	d.leaseMu.Lock()
	events := d.handOn("build", e)
	d.leaseMu.Unlock()
	if len(events) != 1 || events[0].lease.Holder != first {
		t.Fatalf("granted %+v, want the first", events)
	}

	// The woken turn starts 10 minutes later: it holds the lease for its 15 minutes from then.
	setClock(10)
	d.leasesAdmitted(first, false)
	d.leaseMu.Lock()
	l := d.book.Entries["build"].Leases[0]
	_, unused := d.unused[first]
	d.leaseMu.Unlock()
	if want := wire.DateOf(at.Add(25 * time.Minute)); l.ExpiresAt != want || l.GrantedAt != wire.DateOf(at.Add(10*time.Minute)) {
		t.Fatalf("lease %+v, want it to run from 07:52 to %s", l, clock(want))
	}
	if unused {
		t.Fatal("the grant is used once its turn starts")
	}

	// A later turn does not start it again.
	setClock(20)
	d.leasesAdmitted(first, false)
	d.leaseMu.Lock()
	again := d.book.Entries["build"].Leases[0]
	d.leaseMu.Unlock()
	if again.ExpiresAt != l.ExpiresAt {
		t.Fatalf("lease %+v, want it to end at %s still", again, clock(l.ExpiresAt))
	}
}

// A lease that runs out before its woken holder has a turn keeps the holder's first place in
// the line, for the lease's length, not the end of the line (#9745).
func TestAnUnusedLeaseThatRunsOutKeepsItsPlace(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 43, 0, 0, time.UTC)
	setNowFunc(func() time.Time { return at })
	t.Cleanup(func() { setNowFunc(time.Now) })

	d, folder := leaseAdmissionDaemon(t)
	first := savePrioritised(t, d, folder, wire.AgentStateRunning, 1, nil)
	second := savePrioritised(t, d, folder, wire.AgentStateRunning, 2, nil)
	e := buildLine(d, first, second)
	fifteen := int64(15)
	e.Line[0].Minutes = &fifteen
	asked := e.Line[0].AskedAt

	d.leaseMu.Lock()
	d.handOn("build", e)
	ranOut := at.Add(15 * time.Minute)
	d.lapse(ranOut)
	kept := d.book.Kept[string(first)]
	notice := d.book.Notices[string(first)]
	d.leaseMu.Unlock()
	if got := holdersOf(d, "build"); len(got) != 1 || got[0] != second {
		t.Fatalf("holders %v, want the second once the first's ran out", got)
	}
	if len(kept) != 1 || kept[0].AskedAt != asked || kept[0].Until != wire.DateOf(ranOut.Add(15*time.Minute)) {
		t.Fatalf("kept %+v, want its first askedAt for 15 minutes", kept)
	}
	if len(notice) == 0 || noticeWords(notice[len(notice)-1]) !=
		"You no longer hold build: your lease ran out at "+clock(wire.DateOf(ranOut))+". Ask for it again by "+
			clock(wire.DateOf(ranOut.Add(15*time.Minute)))+" to keep your place in its line." {
		t.Fatalf("notices %+v", notice)
	}
}
