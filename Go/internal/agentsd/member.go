package agentsd

import (
	"slices"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

// memberState is the membership this machine joined with, once it has one.
type memberState struct {
	machineMemberMu sync.Mutex
	machineMember   *controllink.Membership
}

// SetMember is the membership this machine uses, once it has one.
func (d *Daemon) SetMember(m *controllink.Membership) {
	if m != nil {
		// A copy: the uplink changes its own as the control plane moves or rotates.
		c := *m
		c.ControlKey = slices.Clone(m.ControlKey)
		c.Addresses = slices.Clone(m.Addresses)
		c.Endpoints = slices.Clone(m.Endpoints)
		m = &c
	}
	d.machineMemberMu.Lock()
	d.machineMember = m
	d.machineMemberMu.Unlock()
	d.tellPolicyState()
}
