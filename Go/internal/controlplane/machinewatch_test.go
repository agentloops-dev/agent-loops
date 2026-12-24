package controlplane

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func watchOf(t *testing.T, p *plane, host string, w wire.MachineWatch) wire.MachineWatching {
	t.Helper()
	return busSay[wire.MachineWatching](t, p, host, wire.CallMachinesWatch.Name, w)
}

// #10451: one machine of a person watches. A holder that lets go (its Mac sleeps) gives the
// next machine the watch and the note it kept; a machine that is not the holder writes
// nothing; a watch not renewed for 5 minutes goes to the next that asks; a day after it
// ended, the sweep deletes it.
func TestMachineWatchHandsOverWithTheLastLook(t *testing.T) {
	t.Parallel()
	mem := store.NewMemory()
	p := startPlane(t, mem, controllink.NewPrivateKey())
	a, b, c := p.host("MAC-A").member.Host, p.host("LINUX-B").member.Host, p.host("MAC-C").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) && p.s.router.Holds(b) && p.s.router.Holds(c) }, "the machines held")

	if w := watchOf(t, p, a, wire.MachineWatch{}); !w.Mine || w.Holder != a || w.Kept != nil {
		t.Fatalf("A asked first: %+v", w)
	}
	if w := watchOf(t, p, a, wire.MachineWatch{Keep: str(`{"p/1":7}`)}); !w.Mine || w.Kept == nil || *w.Kept != `{"p/1":7}` {
		t.Fatalf("A kept: %+v", w)
	}
	// B stands by: what it sends is not written, and it is told what A kept.
	if w := watchOf(t, p, b, wire.MachineWatch{Keep: str(`{"p/1":1}`)}); w.Mine || w.Holder != a || w.Kept == nil || *w.Kept != `{"p/1":7}` {
		t.Fatalf("B stands by: %+v", w)
	}
	// A letting go with B holding nothing yet: B takes over and goes on from A's note.
	if w := watchOf(t, p, a, wire.MachineWatch{Release: new(true)}); w.Mine {
		t.Fatalf("A let go and still holds: %+v", w)
	}
	if w := watchOf(t, p, b, wire.MachineWatch{}); !w.Mine || w.Kept == nil || *w.Kept != `{"p/1":7}` {
		t.Fatalf("B took over: %+v", w)
	}
	// Letting go of a watch another holds leaves it.
	watchOf(t, p, a, wire.MachineWatch{Release: new(true)})
	if w := watchOf(t, p, c, wire.MachineWatch{}); w.Mine || w.Holder != b {
		t.Fatalf("A let go of B's watch: %+v", w)
	}

	// B goes offline and stops renewing: after 5 minutes, the next to ask takes it.
	later := time.Now().Add(busLeaseFor + time.Second)
	out, err := p.s.machineWatchCall(context.Background(), c, wire.MachineWatch{}, later)
	if err != nil || !out.Mine || out.Kept == nil || *out.Kept != `{"p/1":7}` {
		t.Fatalf("C after the watch ended: %+v %v", out, err)
	}
	// A day after it ended, the sweep deletes it.
	if n, err := sweepMachineWatches(context.Background(), mem, later.Add(busLeaseFor+busLeaseKept+time.Minute), 10); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
}

// #10451: a note over 16 KiB is refused, and nothing is written.
func TestMachineWatchRefusesANoteOverTheBound(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	a := p.host("MAC-A").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) }, "the machine held")
	big := strings.Repeat("x", machineWatchMost+1)
	if _, err := p.s.machineWatchCall(context.Background(), a, wire.MachineWatch{Keep: &big}, time.Now()); err == nil {
		t.Fatal("a note over the bound was kept")
	}
	ok := strings.Repeat("x", machineWatchMost)
	if w, err := p.s.machineWatchCall(context.Background(), a, wire.MachineWatch{Keep: &ok}, time.Now()); err != nil || w.Kept == nil || len(*w.Kept) != machineWatchMost {
		t.Fatalf("a note at the bound: %+v %v", w, err)
	}
}

// #10451: the first take, with no watch written yet, reads the note of the old producer
// lease "machines-lifecycle" once; a watch that exists is never overwritten from it.
func TestMachineWatchReadsAnOldLeaseNoteOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := store.NewMemory()
	p := startPlane(t, mem, controllink.NewPrivateKey())
	a, b := p.host("MAC-A").member.Host, p.host("LINUX-B").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) && p.s.router.Holds(b) }, "the machines held")
	old := `{"holder":"` + a + `","until":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `","kept":"{\"old\":1}"}`
	if _, err := mem.Put(ctx, busLeaseKey(busOf(p.s.ownerOf(a)), machineWatchOldPoll), []byte(old), store.Always); err != nil {
		t.Fatal(err)
	}
	if w := watchOf(t, p, a, wire.MachineWatch{}); !w.Mine || w.Kept == nil || *w.Kept != `{"old":1}` {
		t.Fatalf("the old note was lost: %+v", w)
	}
	// A new note replaces it; the old file is not read again.
	watchOf(t, p, a, wire.MachineWatch{Keep: str(`{"new":1}`)})
	watchOf(t, p, a, wire.MachineWatch{Release: new(true)})
	if w := watchOf(t, p, b, wire.MachineWatch{}); !w.Mine || w.Kept == nil || *w.Kept != `{"new":1}` {
		t.Fatalf("B read %+v", w)
	}
	// The old file is still there, readable, for the sweep to age out.
	if obj, err := mem.Get(ctx, busLeaseKey(busOf(p.s.ownerOf(a)), machineWatchOldPoll)); err != nil || obj == nil {
		t.Fatalf("the old lease was dropped: %v", err)
	}
}
