package controlplane

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// busWantedTold keeps what each machine was told on bus/wanted, and the deliveries.
type busWantedTold struct {
	busDeliveries
	mu     sync.Mutex
	wanted map[string][]wire.BusWanted
}

func (b *busWantedTold) told(host, method string, params json.RawMessage) {
	if method == wire.NotifyBusDeliver.Name {
		b.busDeliveries.told(host, method, params)
		return
	}
	if method != wire.NotifyBusWanted.Name {
		return
	}
	var w wire.BusWanted
	if json.Unmarshal(params, &w) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.wanted == nil {
		b.wanted = map[string][]wire.BusWanted{}
	}
	b.wanted[host] = append(b.wanted[host], w)
}

// last is what host was last told it is wanted to poll, and whether it was told at all.
func (b *busWantedTold) last(host string) ([]wire.BusWantedPoll, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.wanted[host]
	if len(l) == 0 {
		return nil, false
	}
	return l[len(l)-1].Wants, true
}

// #8311: a machine that cannot poll (its server wants a sign-in there) wants the poll; the
// person's other machines are told, and one takes the lease and polls. The wanting machine
// never takes the lease, is told who holds it, and is delivered what the holder's poll
// makes. Letting the want go tells the others it is gone.
func TestAWantedPollIsPassedOnAndItsEventsComeBack(t *testing.T) {
	flaky.UnderLoad(t, "#8367")
	t.Parallel()
	mem := store.NewMemory()
	p := startPlane(t, mem, controllink.NewPrivateKey())
	var told busWantedTold
	p.told = told.told
	a, b := p.host("LINUX-A").member.Host, p.host("MAC-B").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) && p.s.router.Holds(b) }, "the machines held")
	const poll = "0123456789abcdef0123456789abcdef"
	want := wire.BusWantedPoll{Poll: poll, Project: "proj", Server: "github", Event: "pr.merged",
		Arguments: map[string]wire.JSONValue{"pr": json.RawMessage(`5`)}}

	got := busSay[wire.BusWantAnswer](t, p, a, wire.CallBusWant.Name, wire.BusWant{Wants: []wire.BusWantedPoll{want}})
	if len(got.Polls) != 1 || got.Polls[0].Poll != poll || got.Polls[0].Holder != nil {
		t.Fatalf("A's want: %+v", got)
	}
	p.waitFor(func() bool { w, _ := told.last(b); return len(w) == 1 }, "B told of A's want")
	if w, _ := told.last(b); w[0].Poll != poll || w[0].Server != "github" || string(w[0].Arguments["pr"]) != "5" {
		t.Fatalf("B was told %+v", w)
	}
	if w, _ := told.last(a); len(w) != 0 {
		t.Fatalf("A was told its own want: %+v", w)
	}

	// B takes the lease and polls: A, asking again, is told B holds it.
	if l := leaseOf(t, p, b, []string{poll}); !l[0].Mine {
		t.Fatalf("B should take the lease, got %+v", l[0])
	}
	got = busSay[wire.BusWantAnswer](t, p, a, wire.CallBusWant.Name, wire.BusWant{Wants: []wire.BusWantedPoll{want}})
	if got.Polls[0].Holder == nil || *got.Polls[0].Holder != b {
		t.Fatalf("A should be told B holds it: %+v", got)
	}

	// B's poll makes pr.merged: A, which wants it, is delivered it.
	e := prMerged(5)
	e.Poll = str(poll)
	busSay[wire.BusPublished](t, p, b, wire.CallBusPublish.Name, wire.BusPublish{Events: []wire.BusEvent{e}})
	p.waitFor(func() bool { return len(told.of(a)) >= 1 }, "A delivered B's event")
	if d := told.of(a)[0]; d.Event.ID != e.ID || d.Event.Poll == nil || *d.Event.Poll != poll {
		t.Fatalf("A was delivered %+v", d)
	}

	// A lets the want go: B is told nothing is wanted.
	busSay[wire.BusWantAnswer](t, p, a, wire.CallBusWant.Name, wire.BusWant{Wants: []wire.BusWantedPoll{}, Release: []string{poll}})
	p.waitFor(func() bool { w, ok := told.last(b); return ok && len(w) == 0 }, "B told the want is gone")

	// A want not asked again for 10 minutes ends. Tells reach B in order but not at once
	// (#8367): wait for the renewed want, then for the empty list that ends it.
	if _, err := p.s.busWantCall(context.Background(), a, wire.BusWant{Wants: []wire.BusWantedPoll{want}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	p.waitFor(func() bool { w, _ := told.last(b); return len(w) == 1 }, "B told of A's renewed want")
	p.s.busTellWanted(p.s.ownerOf(a), time.Now().Add(busStandbyFor+time.Minute))
	p.waitFor(func() bool { w, ok := told.last(b); return ok && len(w) == 0 }, "B told an old want is gone")
}

// #8311: a want with a bad poll, or no server, is refused.
func TestABadWantIsRefused(t *testing.T) {
	t.Parallel()
	for _, w := range []wire.BusWantedPoll{
		{Poll: "a b", Project: "p", Server: "s", Event: "e"},
		{Poll: "ok", Project: "p", Event: "e"},
		{Poll: "ok", Server: "s", Event: "e"},
	} {
		if checkBusWant(w) == nil {
			t.Fatalf("%+v was taken", w)
		}
	}
	if err := checkBusWant(wire.BusWantedPoll{Poll: "ok", Project: "p", Server: "s", Event: "e"}); err != nil {
		t.Fatal(err)
	}
}
