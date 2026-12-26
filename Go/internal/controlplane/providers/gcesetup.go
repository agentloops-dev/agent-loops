package providers

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A Compute Engine VM's set-up after the insert (#9934, specs/7796-gce-guided-setup §4 W-G4,
// §8): the machine set-up's steps as for any made machine (Create machine is the insert's
// operation, Join machine its start and the host's first heartbeat), and, once the VM runs,
// the port 22 check from its carrier (gcp_setup, providers.carry/14). A closed port does not
// stop the set-up: the host joins outward. It is a warning on Create machine, with the admin's
// firewall command, because Dragon Rider starts a VM whose host did not connect over ssh.
// Re-run is providers/create with the same name: the carrier sets that VM up again. Delete
// the VM is providers/deleteWorkspace, on a set-up that failed after the insert.

// gceSetupPatience is how long one gcp_setup is waited for: a VM read and a 5 s connect.
const gceSetupPatience = 45 * time.Second

// gceSetupResult is gcp_setup's answer.
type gceSetupResult struct {
	Stage   string `json:"stage"`
	Port    string `json:"port"`
	IP      string `json:"ip"`
	Reason  string `json:"reason"`
	Action  string `json:"action"`
	Command string `json:"command"`
}

// gcePortSaid asks a made Compute Engine VM's carrier for its port 22 check, once it runs,
// and says the answer on its set-up. It is true when there is nothing more to ask: the port
// is open or closed, the VM is gone, the provider is not Compute Engine's, or its carrier
// cannot check (it says why in the log).
func (p *Providers) gcePortSaid(name string, j *joining) bool {
	r, ok := p.record(j.provider)
	if !ok || r.preset() != GooglePreset {
		return true
	}
	var out gceSetupResult
	err := p.askCarrier(&r, wire.CapProvidersCarry14, "check Compute Engine VMs", "gcp_setup",
		map[string]string{"name": j.workspace}, &out, gceSetupPatience)
	if err != nil {
		p.log(fmt.Sprintf("workspace: %s: the port 22 check did not run: %s", name, errorWords(err)))
		return true
	}
	carrier := p.hostName(deref(r.Machine))
	switch out.Port {
	case "open":
		p.setupStep(j.host, wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning,
			"Started "+name+"; port 22 is open from "+carrier+"; installing Dragon Rider on it, then it joins", "")
		return true
	case "closed", "no_address":
		warning := strings.TrimSpace("⚠ " + out.Reason + " " + out.Action)
		if out.Command != "" {
			warning += " " + out.Command
		}
		p.log(fmt.Sprintf("workspace: %s: port 22 check from %s: %s", name, carrier, out.Port))
		p.warnMade(j.host, warning)
		p.setupStep(j.host, wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning,
			"Started "+name+"; installing Dragon Rider on it, then it joins. "+warning, "")
		return true
	}
	return out.Stage == "gone"
}

// warnMade puts a warning on a made machine's Create machine step, after the words it has.
func (p *Providers) warnMade(host, warning string) {
	made := ""
	if setup := p.hooks.Setup(host); setup != nil {
		for i := range setup.Steps {
			if setup.Steps[i].ID == wire.MachineSetupStepIDCreate {
				made = deref(setup.Steps[i].Detail)
			}
		}
	}
	detail := warning
	if made != "" {
		detail = made + " " + warning
	}
	p.saySetupStep(host, &wire.MachineSetupReport{Step: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone,
		Detail: &detail, Warning: new(true)})
}
