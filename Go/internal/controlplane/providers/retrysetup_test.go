package providers

import (
	"context"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// An agent runs a failed set-up step again on its own person's machine, by the machine's name
// or id, as Try Again does (#8711). Another person's machine is not there for it, and a
// control plane with no hook refuses it as it refuses any method it does not answer.
func TestAnAgentTriesItsOwnMachinesSetUpAgain(t *testing.T) {
	h := newHarness(t)
	h.providers.hooks.OwnerOf = func(host string) string {
		if host == "theirs01" {
			return "lee"
		}
		return "kim"
	}
	must(t, h.records.SaveHost(context.Background(), records.MachineRecord{ID: devbox, Name: "machine-3"}))
	must(t, h.records.SaveHost(context.Background(), records.MachineRecord{ID: "theirs01", Name: "machine-9"}))
	if _, err := h.agentCall(MethodHostsRetrySetup, map[string]any{"host": "machine-3"}); failureOf(err) == nil || failureOf(err).Code != CodeNotPermitted {
		t.Fatalf("with no hook: %v", err)
	}
	type retried struct {
		host string
		step wire.MachineSetupStepID
	}
	var got []retried
	h.providers.hooks.RetrySetup = func(host string, step wire.MachineSetupStepID) error {
		got = append(got, retried{host, step})
		return nil
	}
	if _, err := h.agentCall(MethodHostsRetrySetup, map[string]any{"host": "machine-3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.agentCall(MethodHostsRetrySetup, map[string]any{"host": devbox, "step": "runtimes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.agentCall(MethodHostsRetrySetup, map[string]any{"host": "machine-9"}); failureOf(err) == nil || failureOf(err).Code != CodeNoSuchHost {
		t.Fatalf("another person's machine: %v", err)
	}
	if _, err := h.agentCall(MethodHostsRetrySetup, map[string]any{}); failureOf(err) == nil || failureOf(err).Code != CodeInvalidParams {
		t.Fatalf("no machine: %v", err)
	}
	if len(got) != 2 || got[0] != (retried{devbox, ""}) || got[1] != (retried{devbox, wire.MachineSetupStepIDRuntimes}) {
		t.Fatalf("retried %+v", got)
	}
}
