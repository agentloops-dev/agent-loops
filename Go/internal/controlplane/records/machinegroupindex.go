package records

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// The index reserves both the provider identity and a slot in one conditional write.
// Copies can write different group records without racing past the organisation limit.
type machineGroupSlot struct {
	Provider   string `json:"provider"`
	Group      string `json:"group"`
	Owner      string `json:"owner"`
	ReservedAt Stamp  `json:"reservedAt"`
}

func (g *MachineGroupStore) index(ctx context.Context) (map[string]machineGroupSlot, store.Condition, error) {
	slots := map[string]machineGroupSlot{}
	object, err := g.store.Get(ctx, machineGroupIndexKey)
	if err != nil || object == nil {
		return slots, store.Absent, err
	}
	err = json.Unmarshal(object.Data, &slots)
	return slots, store.Matching(object.ETag), err
}

func (g *MachineGroupStore) saveIndex(ctx context.Context, slots map[string]machineGroupSlot, when store.Condition) error {
	data, err := json.Marshal(slots)
	if err != nil {
		return err
	}
	if len(data) > 64<<10 {
		return MachineGroupRefusal("The machine group index is over 64 KiB.")
	}
	_, err = g.store.Put(ctx, machineGroupIndexKey, data, when)
	return err
}

func (g *MachineGroupStore) reserve(ctx context.Context, group *MachineGroupRecord) (string, error) {
	for range 8 {
		slots, when, err := g.index(ctx)
		if err != nil {
			return "", err
		}
		id, err := g.reserveSlot(ctx, slots, group)
		if err != nil {
			return "", err
		}
		if err = g.saveIndex(ctx, slots, when); !store.IsConflict(err) {
			return id, err
		}
	}
	return "", ErrMachineGroupChanged
}

func (g *MachineGroupStore) reserveSlot(ctx context.Context, slots map[string]machineGroupSlot, group *MachineGroupRecord) (string, error) {
	for id, slot := range slots {
		if slot.Provider != string(group.Provider) || slot.Group != group.ProviderGroup {
			continue
		}
		current, _, err := g.read(ctx, id)
		if err != nil {
			return "", err
		}
		// A removed group keeps its slot until the sweep, and the pool can be registered
		// again at once, in a slot of its own.
		if current != nil && current.Removed() {
			continue
		}
		if slot.Owner != group.Owner || current != nil {
			return "", ErrMachineGroupExists
		}
		// The same owner can retry after a partial create. A concurrent sweep
		// must see the renewed reservation or lose its conditional write.
		slot.ReservedAt = Now()
		slots[id] = slot
		return id, nil
	}
	if len(slots) >= machineGroupsMost {
		return "", MachineGroupRefusal("This organisation can keep at most 50 machine groups, including groups removed in the last week.")
	}
	slots[group.ID] = machineGroupSlot{Provider: string(group.Provider), Group: group.ProviderGroup, Owner: group.Owner, ReservedAt: Now()}
	return group.ID, nil
}

func (g *MachineGroupStore) create(ctx context.Context, group *MachineGroupRecord) (*MachineGroupRecord, error) {
	id, err := g.reserve(ctx, group)
	if err != nil {
		return nil, err
	}
	group.ID = id
	saved, err := g.write(ctx, *group, store.Absent)
	if errors.Is(err, ErrMachineGroupChanged) {
		return nil, ErrMachineGroupExists
	}
	if err != nil {
		return nil, err
	}
	// An expired reservation can be swept while a paused writer is resuming.
	slots, _, err := g.index(ctx)
	if err != nil {
		return nil, err
	}
	if _, kept := slots[id]; !kept {
		return nil, ErrMachineGroupChanged
	}
	return saved, nil
}

// Sweep frees expired reservations and tombstones. Remove never revives an ID.
func (g *MachineGroupStore) Sweep(ctx context.Context, before time.Time) error {
	for range 8 {
		slots, when, err := g.index(ctx)
		if err != nil {
			return err
		}
		changed := false
		for id, slot := range slots {
			if !slot.ReservedAt.Before(before) {
				continue
			}
			record, _, err := g.read(ctx, id)
			if err != nil {
				return err
			}
			if record == nil || (record.Removed() && record.ForgottenAt != nil && record.ForgottenAt.Time().Before(before)) {
				delete(slots, id)
				changed = true
			}
		}
		if changed {
			err = g.saveIndex(ctx, slots, when)
			if store.IsConflict(err) {
				continue
			}
			if err != nil {
				return err
			}
		}
		return g.sweepUnreserved(ctx, slots)
	}
	return ErrMachineGroupChanged
}

func (g *MachineGroupStore) sweepUnreserved(ctx context.Context, slots map[string]machineGroupSlot) error {
	keys, err := g.store.List(ctx, machineGroupsPrefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		id := idFromMachineGroupKey(key.Key)
		if _, kept := slots[id]; kept {
			continue
		}
		// A reservation may have been created after the index snapshot.
		current, _, err := g.index(ctx)
		if err != nil {
			return err
		}
		if _, kept := current[id]; !kept {
			if err := g.store.Delete(ctx, key.Key); err != nil {
				return err
			}
		}
	}
	return nil
}
