package controlplane

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (s *Service) machineEnvironment(machine records.MachineRecord) wire.MachineEnvironment {
	if machine.Group != nil {
		group, err := s.machineGroups.Get(context.Background(), *machine.Group)
		if err == nil && group != nil && group.Owner == s.ownerOf(machine.ID) {
			return group.Environment
		}
	}
	return machine.EffectiveEnvironment()
}

func (s *Service) sendMachineEnvironment(host string) {
	machine := s.records.Host(host)
	if machine == nil {
		return
	}
	s.router.Tell(host, wire.NotifyMachineEnvironment.Name, wire.MachineHelloAnswer{
		Environment: new(s.machineEnvironment(*machine)),
	})
}

// A change can stop work under local policy. Use the last session list for the approval
// count, as the running-agent limit does.
func (s *Service) confirmGroupEnvironment(ctx context.Context, group string, confirmed bool) error {
	if confirmed {
		return nil
	}
	var running int64
	hosts := s.records.Hosts()
	for i := range hosts {
		machine := &hosts[i]
		if deref(machine.Group) == group {
			if copy := s.copies.current(ctx, machine.ID); copy != nil && copy.Agents != nil {
				running += runningInList(copy.Agents)
			}
		}
	}
	if running == 0 {
		return nil
	}
	refusal := fail(invalidParams, "Change the environment? Policy can stop running sessions. Running sessions in this group: %d.", running)
	refusal.Data, _ = json.Marshal(map[string]int64{"running": running})
	return refusal
}

func (s *Service) updateMachineGroupEnvironment(ctx context.Context, group string) {
	// The group is read once, not once for each of its machines (#8120).
	record, err := s.machineGroups.Get(ctx, group)
	if err != nil {
		record = nil
	}
	hosts := s.records.Hosts()
	for i := range hosts {
		machine := &hosts[i]
		if deref(machine.Group) != group {
			continue
		}
		environment := machine.EffectiveEnvironment()
		if record != nil && record.Owner == s.ownerOf(machine.ID) {
			environment = record.Environment
		}
		if err := s.records.ChangeHost(ctx, machine.ID, func(h *records.MachineRecord) bool {
			if deref(h.Group) != group || h.EffectiveEnvironment() == environment {
				return false
			}
			h.Environment = &environment
			return true
		}); err != nil {
			s.log("could not update the environment on " + machine.ID + ": " + err.Error())
		}
		s.router.Tell(machine.ID, wire.NotifyMachineEnvironment.Name, wire.MachineHelloAnswer{Environment: &environment})
		s.router.HostChanged(machine.ID, nil)
	}
}
