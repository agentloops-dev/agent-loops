package controlplane

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestScheduleReservationSurvivesPartialOutageAndLostClaimReply(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	p := startPlane(t, st, controllink.NewPrivateKey())
	a := p.host("Lease holder").member.Host
	b := p.host("Other machine").member.Host
	ctx := t.Context()
	due := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	next := due.Add(time.Hour)
	claim := wire.WorkflowClaim{
		Workflow: "~/nightly", Trigger: wire.ScheduleTriggerID(due),
		Schedule: &wire.ScheduleClaim{NextDue: new(wire.DateOf(next))},
	}
	got, err := p.s.claimRun(ctx, a, claim, due.Add(time.Second))
	must(t, err)
	if !got.Won || got.Reserved == nil || !*got.Reserved {
		t.Fatalf("the first winner has no reservation: %+v", got)
	}
	// Pressure on the claims store must not evict a reservation before its due time.
	_, err = sweepRunsTo(ctx, st, next, 100, 0)
	must(t, err)
	claim.Trigger = wire.ScheduleTriggerID(next)
	claim.Schedule = nil
	got, err = p.s.claimRun(ctx, b, claim, next)
	must(t, err)
	if got.Won {
		t.Fatal("a connected peer took the disconnected host's reserved occurrence")
	}
	claim.Schedule = &wire.ScheduleClaim{UsingLease: new(true)}
	got, err = p.s.claimRun(ctx, a, claim, next)
	must(t, err)
	if !got.Won {
		t.Fatal("the reservation holder could not claim")
	}
	// Drop the winner's reply, as if its uplink went down while the plane stored the claim.
	got, err = p.s.claimRun(ctx, b, claim, next.Add(time.Minute))
	must(t, err)
	if got.Won {
		t.Fatal("another host took the occurrence after the winner's reply was lost")
	}
	got, err = p.s.claimRun(ctx, a, claim, next.Add(time.Minute))
	must(t, err)
	if got.Won {
		t.Fatal("the control plane accepted the same lease twice")
	}
}
