package records

import (
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// MachineGroupRecord keeps the full snapshot. The wire can return only a page of it.
type MachineGroupRecord struct {
	wire.MachineGroup
	Extra Extra `json:"-"`
}

func (g MachineGroupRecord) MarshalJSON() ([]byte, error) {
	g.Next = nil
	return encodeKeeping(g.MachineGroup, g.Extra)
}

func (g *MachineGroupRecord) UnmarshalJSON(data []byte) error {
	var record wire.MachineGroup
	extra, err := decodeKeeping(data, &record, "id", "name", "provider", "providerGroup", "environment", "owner", "rev", "members")
	if err != nil {
		return err
	}
	record.Next = nil
	delete(extra, "next")
	*g = MachineGroupRecord{MachineGroup: record, Extra: extra}
	return nil
}

// ValidMachineEnvironment checks a stored or requested environment.
func ValidMachineEnvironment(env wire.MachineEnvironment) bool {
	switch env {
	case wire.MachineEnvironmentDevelopment, wire.MachineEnvironmentTest,
		wire.MachineEnvironmentStaging, wire.MachineEnvironmentProduction:
		return true
	}
	return false
}

// EffectiveEnvironment preserves the behavior of machines registered before environments.
func (h MachineRecord) EffectiveEnvironment() wire.MachineEnvironment {
	if h.Environment == nil {
		return wire.MachineEnvironmentDevelopment
	}
	return *h.Environment
}

func (g MachineGroupRecord) Removed() bool {
	return g.Forgotten != nil && *g.Forgotten
}

func machineGroupJSON(g MachineGroupRecord) ([]byte, error) {
	if g.Members == nil {
		g.Members = []wire.MachineGroupMember{}
	}
	return json.Marshal(g)
}
