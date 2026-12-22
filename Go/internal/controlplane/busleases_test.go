package controlplane

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func leaseOf(t *testing.T, p *plane, host string, polls []string, release ...string) []wire.BusProducerLease {
	t.Helper()
	got := busSay[wire.BusLeased](t, p, host, wire.CallBusLease.Name, wire.BusLease{Polls: polls, Release: release})
	if len(got.Leases) != len(polls) {
		t.Fatalf("%d leases for %d polls", len(got.Leases), len(polls))
	}
	return got.Leases
}

// #4731: one machine holds a poll's lease and polls; another stands by and is delivered
// what the holder's poll made, once. The holder sleeps (lets it go): the other takes it at
// its next ask, and the first then stands by. A lease not renewed for 5 minutes goes too.
func TestProducerLeaseHolderSleepsAndAnotherTakesOver(t *testing.T) {
	t.Parallel()
	mem := store.NewMemory()
	p := startPlane(t, mem, controllink.NewPrivateKey())
	var told busDeliveries
	p.told = told.told
	a, b, c := p.host("MAC-A").member.Host, p.host("LINUX-B").member.Host, p.host("MAC-C").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) && p.s.router.Holds(b) && p.s.router.Holds(c) }, "the machines held")
	const poll = "0123456789abcdef0123456789abcdef"

	if l := leaseOf(t, p, a, []string{poll}); !l[0].Mine || l[0].Holder != a {
		t.Fatalf("A asked first and got %+v", l[0])
	}
	if l := leaseOf(t, p, a, []string{poll}); !l[0].Mine {
		t.Fatalf("A renews and got %+v", l[0])
	}
	if l := leaseOf(t, p, b, []string{poll}); l[0].Mine || l[0].Holder != a {
		t.Fatalf("B should stand by on A, got %+v", l[0])
	}

	// A's poll makes an event: B, standing by, is told it once; C, which is not, is not.
	e := prMerged(4702)
	e.Poll = str(poll)
	busSay[wire.BusPublished](t, p, a, wire.CallBusPublish.Name, wire.BusPublish{Events: []wire.BusEvent{e}})
	p.waitFor(func() bool { return len(told.of(b)) >= 1 }, "B told")
	// The same event from another poll that is a copy goes to that poll's standbys only.
	busSay[wire.BusPublished](t, p, c, wire.CallBusPublish.Name, wire.BusPublish{Events: []wire.BusEvent{e}})
	time.Sleep(200 * time.Millisecond)
	got := told.of(b)
	if len(got) < 1 || got[0].Event.ID != e.ID || got[0].Event.Poll == nil || *got[0].Event.Poll != poll || len(got[0].Subscriptions) != 0 {
		t.Fatalf("B was told %+v", got)
	}
	if len(told.of(c)) != 0 || len(told.of(a)) != 0 {
		t.Fatalf("A %+v, C %+v", told.of(a), told.of(c))
	}

	// A sleeps: it lets the lease go. B takes it at its next ask; A then stands by.
	leaseOf(t, p, a, []string{}, poll)
	if l := leaseOf(t, p, b, []string{poll}); !l[0].Mine {
		t.Fatalf("B should take over, got %+v", l[0])
	}
	if l := leaseOf(t, p, a, []string{poll}); l[0].Mine || l[0].Holder != b {
		t.Fatalf("A woke and should stand by on B, got %+v", l[0])
	}
	// Letting go of a lease another holds leaves it.
	leaseOf(t, p, a, []string{}, poll)
	if l := leaseOf(t, p, c, []string{poll}); l[0].Mine || l[0].Holder != b {
		t.Fatalf("A let go of B's lease: %+v", l[0])
	}

	// B goes offline and stops renewing: after 5 minutes, the next to ask takes it.
	later := time.Now().Add(busLeaseFor + time.Second)
	out, err := p.s.busLeaseCall(context.Background(), c, wire.BusLease{Polls: []string{poll}}, later)
	if err != nil || len(out.Leases) != 1 || !out.Leases[0].Mine {
		t.Fatalf("C after the lease ended: %+v %v", out, err)
	}

	// A day after it ended, the sweep deletes it.
	if n, err := sweepBusLeases(context.Background(), mem, later.Add(busLeaseFor+busLeaseKept+time.Minute), 10); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
}

func TestProducerLeaseRefusesABadPoll(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	a := p.host("MAC-A").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) }, "the machine held")
	for _, bad := range []string{"", "a/b", string(make([]byte, busPollMost+1))} {
		if _, err := p.s.busLeaseCall(context.Background(), a, wire.BusLease{Polls: []string{bad}}, time.Now()); err == nil {
			t.Fatalf("%q was taken", bad)
		}
	}
}

// #9032: what the holder keeps with a lease stays when the lease moves, so the lifecycle
// watcher on the next holder goes on from the last one's look. A machine that does not hold
// the lease writes nothing to it.
func TestProducerLeaseKeepsTheHoldersNoteAcrossAMove(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	a, b := p.host("MAC-A").member.Host, p.host("LINUX-B").member.Host
	p.waitFor(func() bool { return p.s.router.Holds(a) && p.s.router.Holds(b) }, "the machines held")
	const poll = "machines-lifecycle"
	ask := func(host string, keep map[string]string, release ...string) wire.BusProducerLease {
		t.Helper()
		got := busSay[wire.BusLeased](t, p, host, wire.CallBusLease.Name, wire.BusLease{Polls: []string{poll}, Release: release, Keep: keep})
		return got.Leases[0]
	}
	if l := ask(a, nil); !l.Mine || l.Kept != nil {
		t.Fatalf("A took it: %+v", l)
	}
	if l := ask(a, map[string]string{poll: `{"p/1":7}`}); !l.Mine || l.Kept == nil || *l.Kept != `{"p/1":7}` {
		t.Fatalf("A kept: %+v", l)
	}
	// B stands by: what it sends is not written, and it is told what A kept.
	if l := ask(b, map[string]string{poll: `{"p/1":1}`}); l.Mine || l.Kept == nil || *l.Kept != `{"p/1":7}` {
		t.Fatalf("B stands by: %+v", l)
	}
	// A lets it go as its Mac sleeps; B takes it over and goes on from A's note.
	busSay[wire.BusLeased](t, p, a, wire.CallBusLease.Name, wire.BusLease{Polls: []string{}, Release: []string{poll}})
	if l := ask(b, nil); !l.Mine || l.Kept == nil || *l.Kept != `{"p/1":7}` {
		t.Fatalf("B took over: %+v", l)
	}
	// Too much to keep is refused.
	big := strings.Repeat("x", busKeepMost+1)
	if _, err := p.s.busLeaseCall(context.Background(), b, wire.BusLease{Polls: []string{poll}, Keep: map[string]string{poll: big}}, time.Now()); err == nil {
		t.Fatal("a note over the bound was kept")
	}
}

func TestProjectEventLeaseFencesRenewalAndHandover(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Now = func() time.Time { return at.Add(time.Duration(elapsed.Load())) }
	})
	p.s.cfg.ProjectEventKafka = &ProjectEventKafkaConfig{}
	machineA, machineB := p.host("PROJECT-POLL-A").member.Host, p.host("PROJECT-POLL-B").member.Host
	const project = "project-poll"
	const folderA = "file:///first"
	const folderB = "file:///second"
	for machine, folder := range map[string]wire.URL{machineA: folderA, machineB: folderB} {
		busSay[wire.MachineProjects](t, p, machine, wire.CallProjectsJoined.Name,
			wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Project: project, Name: "Project", Folder: folder}}})
	}
	topic, err := p.s.registerProjectEventRoute(t.Context(), p.s.ownerOf(machineA), project, "mail", "mailbox")
	if err != nil {
		t.Fatal(err)
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: wire.VerifiedEventTopicId(topic).Organisation(), ProjectId: project}
	try := func(machine, folder string, generation *wire.ProjectEventLeaseGeneration, release bool) wire.ProjectEventLeaseResult {
		t.Helper()
		answer, err := p.s.projectEventLease(t.Context(), machine, wire.ProjectEventLeaseRequest{
			Scope: scope, FolderId: folder, Generation: generation, Release: &release,
		})
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if try(machineA, folderB, nil, false).Granted {
		t.Fatal("a machine obtained the lease using another machine's folder")
	}
	first := try(machineA, folderA, nil, false)
	if !first.Granted || first.Generation == nil || *first.Generation != 1 {
		t.Fatalf("first lease: %+v", first)
	}
	if try(machineB, folderB, nil, false).Granted {
		t.Fatal("two machines hold the lease")
	}
	renewed := try(machineA, folderA, first.Generation, false)
	if !renewed.Granted || *renewed.Generation != *first.Generation {
		t.Fatalf("renewed lease: %+v", renewed)
	}
	elapsed.Store(int64(busLeaseFor + time.Second))
	if try(machineA, folderA, first.Generation, false).Granted {
		t.Fatal("an expired generation was renewed")
	}
	again := try(machineA, folderA, nil, false)
	if !again.Granted || *again.Generation != 2 {
		t.Fatalf("reacquisition by the same folder: %+v", again)
	}
	try(machineA, folderA, first.Generation, true)
	if try(machineB, folderB, nil, false).Granted {
		t.Fatal("an expired holder released the current generation")
	}
	try(machineA, folderA, again.Generation, true)
	next := try(machineB, folderB, nil, false)
	if !next.Granted || *next.Generation != 3 {
		t.Fatalf("lease after handover: %+v", next)
	}
	try(machineB, folderB, next.Generation, true)
	replica := &Service{cfg: p.s.cfg, records: records.New(p.s.cfg.Store)}
	if err := replica.records.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	type contender struct {
		service *Service
		machine string
		folder  string
	}
	type result struct {
		grant wire.ProjectEventLeaseResult
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, candidate := range []contender{{p.s, machineA, folderA}, {replica, machineB, folderB}} {
		go func() {
			<-start
			grant, err := candidate.service.projectEventLease(t.Context(), candidate.machine, wire.ProjectEventLeaseRequest{
				Scope: scope, FolderId: candidate.folder,
			})
			results <- result{grant, err}
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		given := <-results
		if given.err != nil {
			t.Fatal(given.err)
		}
		if given.grant.Granted {
			winners++
			if given.grant.Generation == nil || *given.grant.Generation != 4 {
				t.Fatalf("election did not advance the generation once: %+v", given.grant)
			}
		}
	}
	if winners != 1 {
		t.Fatalf("two replicas elected %d polling leaders", winners)
	}
}
