package controlplane

import (
	"encoding/json"
	"sync"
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
		Workflow: "~/daily-checks", Trigger: wire.ScheduleTriggerID(due),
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

func TestBotScheduleDispatchReservesForTheHostThatAccepted(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	var mu sync.Mutex
	offers := 0
	p.asked = func(host string, method string, params json.RawMessage) (any, bool) {
		if method != wire.CallWorkflowsFire.Name {
			return nil, false
		}
		mu.Lock()
		offers++
		mu.Unlock()
		var offered wire.TeamTrigger
		if json.Unmarshal(params, &offered) != nil {
			t.Error("invalid offer")
			return nil, false
		}
		next := offered.DueAt.Time().Add(time.Hour)
		claim, _ := json.Marshal(wire.WorkflowClaim{Workflow: offered.Workflow, Trigger: offered.Trigger,
			Schedule: &wire.ScheduleClaim{Dispatch: offered.Dispatch, NextDue: new(wire.DateOf(next))}})
		reply, err := p.s.methods.HostSaid(host, wire.CallWorkflowsClaimRun.Name, claim)
		if err != nil {
			t.Error(err)
			return nil, false
		}
		if got := reply.(wire.WorkflowClaimed); !got.Won || got.Reserved == nil || !*got.Reserved {
			t.Errorf("the dispatch recipient has no reservation: %+v", got)
		}
		// The host took the offer, but its reply was lost. Use an incomplete
		// response to exercise that path without waiting for the timeout.
		return map[string]any{}, true
	}
	_, admin := p.client("Admin")
	var group wire.Group
	must(t, json.Unmarshal(call(t, admin, "", "groups/set", wire.GroupSet{Name: "Team"}), &group))
	var bot wire.BotMade
	must(t, json.Unmarshal(call(t, admin, "", "bots/make", wire.BotMake{Name: "review", Group: group.ID}), &bot))
	first := p.botMachine(admin, bot.User, "One").member.Host
	second := p.botMachine(admin, bot.User, "Two").member.Host
	now := time.Now().UTC().Truncate(time.Second)
	trigger := wire.TeamTrigger{Workflow: "app/review", Trigger: wire.ScheduleTriggerID(now),
		DueAt: new(wire.DateOf(now)), Dispatch: new("offer")}
	won, err := p.s.updateScheduleDispatch(t.Context(), bot.User, "", trigger, true, now)
	must(t, err)
	if !won || p.s.sendTrigger(bot.User, trigger) {
		t.Fatal("the dispatch did not report a lost reply")
	}
	next := now.Add(time.Hour)
	run, _, err := p.s.readScheduledRun(t.Context(), scheduledRunKey(bot.User, trigger.Workflow, next))
	must(t, err)
	if !run.Reserved || run.Machine != min(first, second) {
		t.Fatalf("the next occurrence has the wrong owner: %+v", run)
	}
	mu.Lock()
	defer mu.Unlock()
	if offers != 1 {
		t.Fatalf("got %d offers after a lost reply, want one", offers)
	}
}
