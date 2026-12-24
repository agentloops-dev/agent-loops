package agentsd

import (
	"context"
	"encoding/json"
	"log"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The machine lifecycle watcher's lease (#4731, #9032). Of the old producer leases, only
// this one is left: the poll standby, the wanted polls and the bus's events are gone
// (#10420), and a project's polls take their lease on bus/project/lease
// (projectmcppoll.go). Moving this watcher off bus/lease is the last step before the
// method goes.

func (d *Daemon) leasesOn() bool {
	return d.askControl.Load() != nil && d.controlHas(wire.CapEventsLeases1)
}

// askLease is one bus/lease; nil when it could not be asked.
func (d *Daemon) askLease(ctx context.Context, polls, release []string) *wire.BusLeased {
	return d.askKeepingLease(ctx, polls, release, nil)
}

// askKeepingLease is askLease that keeps keep with the leases this machine holds (#9032).
func (d *Daemon) askKeepingLease(ctx context.Context, polls, release []string, keep map[string]string) *wire.BusLeased {
	ask := d.askControl.Load()
	if ask == nil {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	raw, err := (*ask)(c, wire.CallBusLease.Name, wire.BusLease{Polls: polls, Release: release, Keep: keep})
	if err != nil {
		log.Printf("bus/lease: %v", err)
		return nil
	}
	var got wire.BusLeased
	if json.Unmarshal(raw, &got) != nil {
		return nil
	}
	return &got
}
