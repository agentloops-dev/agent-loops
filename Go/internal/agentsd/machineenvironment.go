package agentsd

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const machineEnvironmentFile = "machine-environment.json"

// The last environment from the authenticated control plane still applies offline.
func (d *Daemon) environmentHere() wire.MachineEnvironment {
	if held := d.machineEnvironment.Load(); held != nil {
		return *held
	}
	environment := wire.MachineEnvironmentDevelopment
	path := filepath.Join(d.Store.Loc.Root, machineEnvironmentFile)
	if raw, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(raw, &environment) != nil || environment == "" {
			environment = wire.MachineEnvironment("unknown")
		}
	} else if !os.IsNotExist(err) {
		environment = wire.MachineEnvironment("unknown")
	} else if member, err := controllink.LoadMembership(d.Store.Loc.Root); err == nil && member.Environment != nil {
		environment = *member.Environment
	}
	if d.machineEnvironment.CompareAndSwap(nil, &environment) {
		return environment
	}
	return *d.machineEnvironment.Load()
}

func (d *Daemon) setMachineEnvironment(environment wire.MachineEnvironment) {
	if policylayers.ValidateSessionEnvironments([]wire.MachineEnvironment{environment}) != nil {
		environment = "unknown"
	}
	before := d.environmentHere()
	d.machineEnvironment.Store(&environment)
	if before == environment {
		return
	}
	raw, _ := json.Marshal(environment)
	// store-bounds: kind=key-value; count=1; size=16B; age=until-deleted; applied=on write
	if err := store.WriteAtomically(filepath.Join(d.Store.Loc.Root, machineEnvironmentFile), raw, 0o600); err != nil {
		log.Printf("machine environment: could not keep %s: %v", environment, err)
	}
	d.stopEnvironmentTurns()
}

func (d *Daemon) stopEnvironmentTurns() {
	d.stopMatchingTurns(func(id wire.UUID) string {
		if agent := d.Store.Agent(id); agent != nil {
			if err := d.sessionEnvironmentRefusal(folderPath(agent)); err != nil {
				return "Stopped. " + err.Error()
			}
		}
		return ""
	})
}

func (d *Daemon) sessionEnvironmentRefusal(folder string) error {
	rule := policylayers.SessionEnvironments(d.policyLayers(d.orgPolicy(), folder))
	var allowed []wire.MachineEnvironment
	_ = json.Unmarshal(rule.Value, &allowed)
	environment := d.environmentHere()
	if slices.Contains(allowed, environment) {
		return nil
	}
	words := fmt.Sprintf("Sessions cannot run in %s. The effective policy allows %s.", environment, rule.Words)
	if rule.Decides != nil {
		return policyRefusal("policy", string(rule.Rule), words, nil, *rule.Decides)
	}
	return policyRefusal("sessionEnvironment", string(rule.Rule), words, nil)
}
