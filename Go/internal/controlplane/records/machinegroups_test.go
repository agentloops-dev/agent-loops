package records

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func groupRecord(providerGroup string) MachineGroupRecord {
	return MachineGroupRecord{MachineGroup: wire.MachineGroup{
		Name: "Build farm", Owner: "owner", Provider: "provider", ProviderGroup: providerGroup,
		Environment: wire.MachineEnvironmentDevelopment,
	}}
}

func TestMachineGroupRevisionsAndTenants(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	shared := store.NewMemory()
	a := NewMachineGroups(store.NewPrefixed(shared, "a"))
	b := NewMachineGroups(store.NewPrefixed(shared, "b"))
	group, err := a.Put(ctx, groupRecord("pool"), 0)
	must(t, err)
	if group.Rev != 1 || group.ID == "" {
		t.Fatalf("created group: %+v", group)
	}
	other, err := b.Get(ctx, group.ID)
	must(t, err)
	if other != nil {
		t.Fatal("the other tenant read the record")
	}
	_, err = b.Put(ctx, groupRecord("pool"), 0)
	must(t, err)
	_, err = a.Put(ctx, groupRecord("pool"), 0)
	if !errors.Is(err, ErrMachineGroupExists) {
		t.Fatalf("duplicate group: %v", err)
	}

	stale := *group
	group.Name = "New name"
	group.Extra = Extra{"future": json.RawMessage(`{"keep": true}`)}
	group, err = a.Put(ctx, *group, group.Rev)
	must(t, err)
	_, err = a.Put(ctx, stale, stale.Rev)
	if !errors.Is(err, ErrMachineGroupChanged) {
		t.Fatalf("stale update: %v", err)
	}
	saved, err := a.Get(ctx, group.ID)
	must(t, err)
	if saved.Name != group.Name || len(saved.Extra["future"]) == 0 {
		t.Fatalf("saved group: %+v", saved)
	}

	now := time.Now()
	tombstone, err := a.Remove(ctx, group.ID, group.Rev, now)
	must(t, err)
	if !tombstone.Removed() || tombstone.Rev != group.Rev+1 {
		t.Fatalf("tombstone: %+v", tombstone)
	}
	saved, err = a.Get(ctx, group.ID)
	must(t, err)
	if saved != nil {
		t.Fatal("the tombstone was visible")
	}
	again, err := a.Put(ctx, groupRecord("pool"), 0)
	must(t, err)
	if again.ID == group.ID {
		t.Fatal("a removed group's ID came back")
	}
	_, err = a.Remove(ctx, again.ID, again.Rev, now)
	must(t, err)
	must(t, a.Sweep(ctx, now.Add(-time.Hour)))
	object, err := shared.Get(ctx, "a/"+machineGroupKey(group.ID))
	must(t, err)
	if object == nil {
		t.Fatal("the tombstone was removed early")
	}
	must(t, a.Sweep(ctx, now.Add(time.Hour)))
	object, err = shared.Get(ctx, "a/"+machineGroupKey(group.ID))
	must(t, err)
	if object != nil {
		t.Fatal("the tombstone was not swept")
	}
	_, err = a.Put(ctx, groupRecord("pool"), 0)
	must(t, err)
}

func TestMachineGroupBoundsAndConcurrentReservation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st := store.NewMemory()
	groups := NewMachineGroups(st)
	big := groupRecord("big")
	big.Members = make([]wire.MachineGroupMember, 501)
	if _, err := groups.Put(ctx, big, 0); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("member bound: %v", err)
	}
	big.Members = []wire.MachineGroupMember{{ProviderId: "one", Name: strings.Repeat("x", machineGroupMostBytes)}}
	if _, err := groups.Put(ctx, big, 0); err == nil || !strings.Contains(err.Error(), "160 KiB") {
		t.Fatalf("byte bound: %v", err)
	}
	for i := range 49 {
		_, err := groups.Put(ctx, groupRecord(strconv.Itoa(i)), 0)
		must(t, err)
	}

	var writers sync.WaitGroup
	results := make(chan error, 2)
	for _, providerGroup := range []string{"a", "b"} {
		writers.Go(func() {
			_, err := NewMachineGroups(st).Put(ctx, groupRecord(providerGroup), 0)
			results <- err
		})
	}
	writers.Wait()
	close(results)
	var saved int
	for err := range results {
		if err == nil {
			saved++
		}
	}
	all, err := groups.List(ctx)
	must(t, err)
	if saved != 1 || len(all) != 50 {
		t.Fatalf("saved %d, listed %d", saved, len(all))
	}
}

func TestMachineGroupMachineFieldsStayOptional(t *testing.T) {
	t.Parallel()
	const old = `{"id":"old","name":"Old machine","reach":{"dialOut":{}},"platform":"linux","version":"","installed":false,"rev":1}`
	var machine MachineRecord
	must(t, json.Unmarshal([]byte(old), &machine))
	if machine.Group != nil || machine.Environment != nil || machine.EffectiveEnvironment() != wire.MachineEnvironmentDevelopment {
		t.Fatalf("old machine: %+v", machine)
	}
	machine.Group = new("group")
	machine.Environment = new(wire.MachineEnvironmentStaging)
	data, err := json.Marshal(machine)
	must(t, err)
	var read MachineRecord
	must(t, json.Unmarshal(data, &read))
	if read.Group == nil || *read.Group != "group" || read.EffectiveEnvironment() != wire.MachineEnvironmentStaging {
		t.Fatalf("new machine: %+v", read)
	}
}
