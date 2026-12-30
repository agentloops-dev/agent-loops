package agentsd

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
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
	switch environment {
	case wire.MachineEnvironmentDevelopment, wire.MachineEnvironmentTest,
		wire.MachineEnvironmentStaging, wire.MachineEnvironmentProduction:
	default:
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

// sessionsRunIn says whether sessions run on a machine in environment (#7968, #8086): in
// development and test only. It was the default of the policy's sessionEnvironments, and
// stays as a fixed rule with no setting (#10659).
func sessionsRunIn(environment wire.MachineEnvironment) bool {
	return environment == wire.MachineEnvironmentDevelopment || environment == wire.MachineEnvironmentTest
}

// sessionEnvironmentRefusal refuses work on a machine whose environment runs no sessions.
func (d *Daemon) sessionEnvironmentRefusal() error {
	environment := d.environmentHere()
	if sessionsRunIn(environment) {
		return nil
	}
	return &Error{Code: wire.FailureNotAllowed, Message: "Sessions cannot run on a machine in " + string(environment) +
		". They run only on machines in development or test."}
}

// stopEnvironmentTurns stops the turns that run here when the machine moves to an
// environment that runs no sessions.
func (d *Daemon) stopEnvironmentTurns() {
	err := d.sessionEnvironmentRefusal()
	if err == nil {
		return
	}
	d.stopMatchingTurns(func(wire.UUID) string { return "Stopped. " + err.Error() })
}
