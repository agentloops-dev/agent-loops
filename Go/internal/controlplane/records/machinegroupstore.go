package records

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	// store-bounds: kind=document; count=50 per organisation; size=160KiB a record; age=until-deleted; applied=on write, and tombstones are swept after a week
	machineGroupsPrefix = "v1/machine-groups/"
	// store-bounds: kind=document; count=1 per organisation; size=64KiB a record; age=until-deleted; applied=on reservation and the tombstone sweep
	machineGroupIndexKey    = "v1/machine-group-index.json"
	machineGroupsMost       = 50
	machineGroupMembersMost = 500
	machineGroupMostBytes   = 160 << 10
)

var (
	ErrMachineGroupChanged = errors.New("machine group revision changed")
	ErrMachineGroupMissing = errors.New("machine group not found")
	ErrMachineGroupExists  = errors.New("provider group already registered")
)

// MachineGroupRefusal is a validation or storage limit message for the caller.
type MachineGroupRefusal string

func (e MachineGroupRefusal) Error() string { return string(e) }

// MachineGroups is the record interface over an organisation's own store.
// Put generates an ID at revision zero and otherwise requires the revision last read.
type MachineGroups interface {
	Get(context.Context, string) (*MachineGroupRecord, error)
	List(context.Context) ([]MachineGroupRecord, error)
	Put(context.Context, MachineGroupRecord, int64) (*MachineGroupRecord, error)
	Remove(context.Context, string, int64, time.Time) (*MachineGroupRecord, error)
}

// MachineGroupStore keeps one object per group in an organisation-scoped store.
type MachineGroupStore struct {
	store store.Store
}

// NewMachineGroups opens the groups in st. The caller supplies the organisation scope.
func NewMachineGroups(st store.Store) *MachineGroupStore {
	return &MachineGroupStore{store: st}
}

func machineGroupKey(id string) string { return machineGroupsPrefix + id + ".json" }

func idFromMachineGroupKey(key string) string {
	return strings.TrimSuffix(strings.TrimPrefix(key, machineGroupsPrefix), ".json")
}

func (g *MachineGroupStore) read(ctx context.Context, id string) (*MachineGroupRecord, string, error) {
	if len(id) != 36 || strings.Count(id, "-") != 4 {
		return nil, "", nil
	}
	if _, err := hex.DecodeString(strings.ReplaceAll(id, "-", "")); err != nil {
		return nil, "", nil
	}
	object, err := g.store.Get(ctx, machineGroupKey(id))
	if err != nil || object == nil {
		return nil, "", err
	}
	var group MachineGroupRecord
	if err := json.Unmarshal(object.Data, &group); err != nil {
		return nil, "", fmt.Errorf("read machine group %s: %w", id, err)
	}
	if group.ID != id {
		return nil, "", fmt.Errorf("machine group %s has a different ID in its record", id)
	}
	return &group, object.ETag, nil
}

func (g *MachineGroupStore) Get(ctx context.Context, id string) (*MachineGroupRecord, error) {
	group, _, err := g.read(ctx, id)
	if err != nil || group == nil || group.Removed() {
		return nil, err
	}
	slots, _, err := g.index(ctx)
	if _, kept := slots[id]; !kept || err != nil {
		return nil, err
	}
	return group, nil
}

func (g *MachineGroupStore) registered(ctx context.Context, id string) (*MachineGroupRecord, error) {
	group, _, err := g.read(ctx, id)
	if group != nil && group.Removed() {
		return nil, nil
	}
	return group, err
}

func (g *MachineGroupStore) List(ctx context.Context) ([]MachineGroupRecord, error) {
	slots, _, err := g.index(ctx)
	if err != nil {
		return nil, err
	}
	groups := make([]MachineGroupRecord, 0, len(slots))
	for _, id := range slices.Sorted(maps.Keys(slots)) {
		group, err := g.registered(ctx, id)
		if err != nil {
			return nil, err
		}
		if group != nil {
			groups = append(groups, *group)
		}
	}
	return groups, nil
}

func validateMachineGroup(group *MachineGroupRecord) error {
	switch {
	case strings.TrimSpace(group.Name) == "" || utf8.RuneCountInString(group.Name) > 64:
		return MachineGroupRefusal("Give the machine group a name of 1 to 64 characters.")
	case group.Owner == "" || group.Provider == "" || group.ProviderGroup == "":
		return MachineGroupRefusal("A machine group needs an owner, a provider and a provider group ID.")
	case len(group.Provider) > 128 || len(group.ProviderGroup) > 512:
		return MachineGroupRefusal("The provider or group ID is too long.")
	case !ValidMachineEnvironment(group.Environment):
		return MachineGroupRefusal("Choose development, test, staging or production for the machine group.")
	case len(group.Members) > machineGroupMembersMost:
		return MachineGroupRefusal("A machine group can keep at most 500 members.")
	case group.ListProblem != nil && len(*group.ListProblem) > 1024:
		return MachineGroupRefusal("A machine group's list problem can be at most 1 KiB.")
	}
	members := make(map[string]bool, len(group.Members))
	machines := make(map[wire.MachineRef]bool)
	for _, member := range group.Members {
		if member.ProviderId == "" || members[member.ProviderId] {
			return MachineGroupRefusal("Each member needs a distinct provider machine ID.")
		}
		members[member.ProviderId] = true
		if member.Machine != nil {
			if *member.Machine == "" || machines[*member.Machine] {
				return MachineGroupRefusal("Each linked machine must belong to one member.")
			}
			machines[*member.Machine] = true
		}
	}
	return nil
}

func (g *MachineGroupStore) Put(ctx context.Context, group MachineGroupRecord, rev int64) (*MachineGroupRecord, error) { //nolint:gocritic // hugeParam: it sets its own copy's revision and ID
	if err := validateMachineGroup(&group); err != nil {
		return nil, err
	}
	group.Rev, group.Forgotten, group.ForgottenAt, group.Next = rev+1, nil, nil, nil
	if rev == 0 {
		group.ID = NewPersonID()
		data, err := machineGroupJSON(group)
		if err != nil {
			return nil, err
		}
		if len(data) > machineGroupMostBytes {
			return nil, MachineGroupRefusal("The machine group's record is over 160 KiB.")
		}
		return g.create(ctx, &group)
	}
	current, tag, err := g.read(ctx, group.ID)
	if err != nil {
		return nil, err
	}
	if current == nil || current.Removed() {
		return nil, ErrMachineGroupMissing
	}
	if current.Rev != rev {
		return nil, ErrMachineGroupChanged
	}
	if current.Owner != group.Owner || current.Provider != group.Provider || current.ProviderGroup != group.ProviderGroup {
		return nil, MachineGroupRefusal("The owner and provider identity of a machine group are fixed.")
	}
	return g.write(ctx, group, store.Matching(tag))
}

func (g *MachineGroupStore) write(ctx context.Context, group MachineGroupRecord, when store.Condition) (*MachineGroupRecord, error) { //nolint:gocritic // hugeParam: it returns its own copy, not the caller's record
	if group.Members == nil {
		group.Members = []wire.MachineGroupMember{}
	}
	data, err := machineGroupJSON(group)
	if err != nil {
		return nil, err
	}
	if len(data) > machineGroupMostBytes {
		return nil, MachineGroupRefusal("The machine group's record is over 160 KiB.")
	}
	_, err = g.store.Put(ctx, machineGroupKey(group.ID), data, when)
	if store.IsConflict(err) {
		return nil, ErrMachineGroupChanged
	}
	if err != nil {
		return nil, err
	}
	return &group, nil
}

func (g *MachineGroupStore) Remove(ctx context.Context, id string, rev int64, now time.Time) (*MachineGroupRecord, error) {
	group, tag, err := g.read(ctx, id)
	if err != nil {
		return nil, err
	}
	if group == nil || group.Removed() {
		return nil, ErrMachineGroupMissing
	}
	if group.Rev != rev {
		return nil, ErrMachineGroupChanged
	}
	group.Rev++
	group.Forgotten, group.ForgottenAt = new(true), new(wire.DateOf(now))
	group.Members, group.Install, group.Extra = nil, nil, nil
	return g.write(ctx, *group, store.Matching(tag))
}
