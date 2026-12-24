package controlplane

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectEventLeaseFencesRenewalAndHandover(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Now = func() time.Time { return at.Add(time.Duration(elapsed.Load())) }
	})
	p.s.cfg.ProjectEvents = true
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
