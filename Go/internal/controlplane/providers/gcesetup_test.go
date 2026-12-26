package providers

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A made Compute Engine VM's port 22 check from its carrier (#9934). The carrier is a fake:
// the preset's own tests check the connect against the fake Google server.

// gceSetupCarrier answers gcp_setup with answer, and keeps the arguments it was asked with.
func gceSetupCarrier(h *harness, answer *gceSetupResult, asked *[]string) {
	var mu sync.Mutex
	h.router.asking = func(_, method string, params json.RawMessage) json.RawMessage {
		var carry wire.ProviderCarry
		_ = json.Unmarshal(params, &carry)
		if method != wire.CallProvidersCarry.Name || carry.Call != "gcp_setup" {
			return rawOf(wire.ProviderCarried{})
		}
		mu.Lock()
		*asked = append(*asked, string(carry.Options))
		mu.Unlock()
		return rawOf(wire.ProviderCarried{Result: rawOf(answer)})
	}
}

func addGoogle(h *harness) string {
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Google", "kind": "commands", "commands": gcpCommands("p"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}})
	return string(out.(ProviderSummary).ID)
}

func TestAClosedPortIsAWarningOnCreateMachineWithTheFirewallCommand(t *testing.T) {
	h := newHarness(t)
	id := addGoogle(h)
	h.providers.setupStep("h-made", wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone, "Asked Google for VM agents-1.", "")
	var asked []string
	command := "gcloud compute firewall-rules create agents-ssh --project p --network default --allow tcp:22 --target-tags agents-ssh"
	gceSetupCarrier(h, &gceSetupResult{Stage: "running", Port: "closed", Reason: "Port 22 is closed on network ‘default’.",
		Action: "An admin opens port 22.", Command: command}, &asked)
	j := &joining{provider: id, workspace: "agents-1", host: "h-made"}
	if !h.providers.gcePortSaid("agents-1", j) {
		t.Fatal("a closed port is said once")
	}
	if len(asked) != 1 || asked[0] != `{"name":"agents-1"}` {
		t.Errorf("%q", asked)
	}
	made := h.detail("h-made", wire.MachineSetupStepIDCreate)
	if !strings.HasPrefix(made, "Asked Google for VM agents-1. ⚠ Port 22 is closed on network ‘default’.") || !strings.HasSuffix(made, command) {
		t.Errorf("%s", made)
	}
	h.setupMu.Lock()
	last := h.setupSteps[len(h.setupSteps)-2].report
	h.setupMu.Unlock()
	if last.Step != wire.MachineSetupStepIDCreate || last.State != wire.MachineSetupStateDone || !deref(last.Warning) {
		t.Errorf("Create machine stays done, with a warning: %+v", last)
	}
	if join := h.detail("h-made", wire.MachineSetupStepIDJoin); !strings.Contains(join, "then it joins") || !strings.Contains(join, command) {
		t.Errorf("the set-up goes on: the host joins outward: %s", join)
	}
}

func TestAnOpenPortIsSaidAndABootingOneIsAskedAgain(t *testing.T) {
	h := newHarness(t)
	id := addGoogle(h)
	var asked []string
	j := &joining{provider: id, workspace: "agents-1", host: "h-made"}
	gceSetupCarrier(h, &gceSetupResult{Stage: "running", Port: "checking"}, &asked)
	if h.providers.gcePortSaid("agents-1", j) {
		t.Error("a VM still booting is asked again")
	}
	gceSetupCarrier(h, &gceSetupResult{Stage: "running", Port: "open", IP: "203.0.113.20"}, &asked)
	if !h.providers.gcePortSaid("agents-1", j) || !strings.Contains(h.detail("h-made", wire.MachineSetupStepIDJoin), "port 22 is open from") {
		t.Errorf("%s", h.detail("h-made", wire.MachineSetupStepIDJoin))
	}
	// A carrier too old to check is not asked again, and the set-up goes on.
	h.router.mu.Lock()
	if h.router.lacks == nil {
		h.router.lacks = map[string]bool{}
	}
	h.router.lacks[carrier+" "+wire.CapProvidersCarry14] = true
	h.router.mu.Unlock()
	if !h.providers.gcePortSaid("agents-1", j) || len(asked) != 2 {
		t.Errorf("%q", asked)
	}
}
