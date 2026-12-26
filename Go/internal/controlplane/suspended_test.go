package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// D13: a suspended person's machine stays connected to stop their work, but nothing of
// theirs runs: it cannot start a team workflow, check a channel link, take a git
// credential, open a tunnel or write a backup.
func TestASuspendedPersonsMachineStartsNothing(t *testing.T) {
	t.Parallel()
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), withKeeper(newKeeperKey()))
	_, admin := p.client("Alex's Mac")
	sam := p.invite(admin, "Sam", wire.UserRoleMember)
	box := p.machineSaying(sam, fakeHello("MACHINE-S"))
	host := box.member.Host

	ctx := context.Background()
	p.s.suspend(ctx, sam.id, records.Suspension{By: "scim", Provider: "acme-okta", At: records.Now(), Why: "made inactive"},
		wire.AuditActor{User: "scim:acme-okta"})

	said := map[string]any{
		"workflows/trigger":  wire.TeamTrigger{Workflow: "app/review", Trigger: "schedule:x", RunsOn: []string{"linux"}},
		"links/check":        wire.ChannelSender{},
		"backups/upload":     map[string]any{},
		"backups/commit":     map[string]any{},
		"workflows/claimRun": wire.WorkflowClaim{},
	}
	for method, params := range said {
		raw, _ := json.Marshal(params)
		_, err := p.s.methods.HostSaid(host, method, raw)
		var refused *RPCError
		if !errors.As(err, &refused) || refused.Code != personSuspended {
			t.Errorf("%s from a suspended person's machine: %v", method, err)
		}
	}
	// What it needs to stop their work still works.
	if _, err := p.s.methods.HostSaid(host, "control/ping", nil); err != nil {
		t.Fatal(err)
	}

	// The suspension ends: its workflows start again.
	p.s.unsuspend(ctx, sam.id, "acme-okta", wire.AuditActor{User: "scim:acme-okta"})
	raw, _ := json.Marshal(wire.TeamTrigger{Workflow: "app/lint", Trigger: "schedule:y", RunsOn: []string{"linux"}})
	if _, err := p.s.methods.HostSaid(host, "workflows/trigger", raw); err != nil {
		t.Fatal(err)
	}
}
