package controlplane

import (
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// sendRelease is machine/release, at each join of a machine that says host.update/1 (#2178):
// it names the same host release as /v1/releases/VERSION.
func (s *Service) sendRelease(host string) {
	version := s.releases.version
	if version == "" {
		return
	}
	h := s.records.Host(host)
	if h == nil || !slices.Contains(hostCapabilities(*h), wire.CapHostUpdate1) {
		return
	}
	s.router.Tell(host, wire.NotifyMachineRelease.Name, wire.MachineRelease{Version: version})
}
