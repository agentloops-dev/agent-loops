package controlplane

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestTryAgainWaitsForTheHostAndRunsTheStepsInOrder(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	host := p.host("MACHINE-2").member.Host
	for _, id := range setupSteps[:4] {
		must(t, p.s.setupStep(ctx, host, rep(id, wire.MachineSetupStateDone)))
	}
	root, runtimes := wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes
	say := func(step wire.MachineSetupStepID, state wire.MachineSetupState, attempt int64) {
		t.Helper()
		must(t, p.s.setupStep(ctx, host, wire.MachineSetupReport{Step: step, State: state, Attempt: &attempt}))
	}
	say(root, wire.MachineSetupStateFailed, 1)
	must(t, p.s.retrySetup(ctx, host))

	checkRetry := func(step wire.MachineSetupStepID) {
		t.Helper()
		work, err := p.s.setupWork(ctx, host)
		must(t, err)
		if work.Done || work.Retry == nil || *work.Retry != step {
			t.Fatalf("want retry %s: %+v", step, work)
		}
	}
	// The button returns before the host takes the request, and reading it does not take it.
	checkRetry(root)
	say(root, wire.MachineSetupStateFailed, 1) // An old report can still be in flight.
	say(wire.MachineSetupStepIDSignIn, wire.MachineSetupStateRunning, 1)
	checkRetry(root)
	say(root, wire.MachineSetupStateRunning, 2)
	checkRetry(root)
	say(root, wire.MachineSetupStateDone, 2)
	checkRetry(runtimes)
	say(runtimes, wire.MachineSetupStateFailed, 1)
	work, err := p.s.setupWork(ctx, host)
	must(t, err)
	if work.Done || work.Retry != nil {
		t.Fatalf("a new failure must wait for Try Again: %+v", work)
	}
	must(t, p.s.retrySetup(ctx, host))
	checkRetry(runtimes)
}
