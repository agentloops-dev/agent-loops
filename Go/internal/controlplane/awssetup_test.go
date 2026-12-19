package controlplane

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAWSSetupCancelInvalidatesTheJoinCode(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	const host, owner = "abc12345", "alex"
	update := func(report *providers.AWSSetupUpdate) {
		t.Helper()
		if _, err := p.s.changeAWSSetup(host, owner, report); err != nil {
			t.Fatal(err)
		}
	}
	update(&providers.AWSSetupUpdate{Setup: &wire.MachineAWSSetup{OperationId: host,
		Provider: "test-aws", Partition: "aws", Account: "123456789012",
		Region: "us-east-1", InstanceId: "i-00000000000000001", Generation: 1}})
	update(&providers.AWSSetupUpdate{Step: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateRunning})
	update(&providers.AWSSetupUpdate{JoinCode: true})
	ctx := context.Background()
	before, _, err := p.s.readMachineSetup(ctx, host)
	if err != nil || before == nil || before.PendingJoin == nil {
		t.Fatalf("Before cancel: %+v, %v", before, err)
	}
	update(&providers.AWSSetupUpdate{Cancel: true})
	after, _, err := p.s.readMachineSetup(ctx, host)
	if err != nil || after == nil || after.PendingJoin != nil || !deref(after.AWS.Cancelled) {
		t.Fatalf("After cancel: %+v, %v", after, err)
	}
	create := after.step(wire.MachineSetupStepIDCreate)
	install := after.step(wire.MachineSetupStepIDInstall)
	join := after.step(wire.MachineSetupStepIDJoin)
	if !create.Skipped || install.State != wire.MachineSetupStateFailed || install.Reason != "cancelled" ||
		join.State != wire.MachineSetupStateWaiting {
		t.Fatalf("Cancelled steps: %+v", after.Steps)
	}
	if _, err := p.s.changeAWSSetup(host, owner, &providers.AWSSetupUpdate{JoinCode: true}); err == nil {
		t.Fatal("A cancelled setup issued another join code.")
	}
}
