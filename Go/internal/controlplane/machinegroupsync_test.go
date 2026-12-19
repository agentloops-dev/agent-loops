package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeGroupPools is a provider's pools as its carrying machine lists them.
type fakeGroupPools struct {
	mu      sync.Mutex
	pools   []wire.ProviderMachineGroup
	members map[string][]wire.MachineInfo
	// fail: the next member list of the pool fails this way.
	fail map[string]error
	// pageFails: the member list's second page fails, after a first page that said more.
	pageFails bool
	revoked   map[string]bool
}

func (f *fakeGroupPools) ListGroups(_ context.Context, person string, _ wire.ProviderID, _ string) (wire.ProviderGroupsPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revoked[person] {
		return wire.ProviderGroupsPage{}, errors.New("You can no longer use the provider DigitalOcean.")
	}
	return wire.ProviderGroupsPage{Groups: append([]wire.ProviderMachineGroup{}, f.pools...)}, nil
}

func (f *fakeGroupPools) ListGroupMembers(_ context.Context, _ string, _ wire.ProviderID, pool, cursor string) (wire.ProviderGroupMembersPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[pool]; err != nil {
		delete(f.fail, pool)
		return wire.ProviderGroupMembersPage{}, err
	}
	members := f.members[pool]
	if f.pageFails {
		if cursor == "" {
			return wire.ProviderGroupMembersPage{Members: members[:1], Next: new("2")}, nil
		}
		return wire.ProviderGroupMembersPage{}, errors.New("The provider returned an incomplete members page.")
	}
	return wire.ProviderGroupMembersPage{Members: append([]wire.MachineInfo{}, members...)}, nil
}

func (f *fakeGroupPools) set(pool string, ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	members := make([]wire.MachineInfo, 0, len(ids))
	for _, id := range ids {
		members = append(members, wire.MachineInfo{ID: id, Name: "droplet-" + id, State: "running", Addresses: []string{"203.0.113." + id}})
	}
	f.members[pool] = members
}

type groupPoolsBeforeMembers struct {
	*fakeGroupPools
	before func()
}

func (f groupPoolsBeforeMembers) ListGroupMembers(ctx context.Context, person string, provider wire.ProviderID, pool, cursor string) (wire.ProviderGroupMembersPage, error) {
	f.before()
	return f.fakeGroupPools.ListGroupMembers(ctx, person, provider, pool, cursor)
}

func newFakePools() *fakeGroupPools {
	return &fakeGroupPools{members: map[string][]wire.MachineInfo{}, fail: map[string]error{}, revoked: map[string]bool{},
		pools: []wire.ProviderMachineGroup{
			{ID: "pool-a", Name: "web", State: "active", Desired: new(int64(2))},
			{ID: "pool-b", Name: "workers", State: "active"},
		}}
}

func groupPlane(t *testing.T) (*plane, *fakeGroupPools) {
	t.Helper()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	pools := newFakePools()
	p.s.groupSource = pools
	return p, pools
}

// onWorkspace links a machine to the provider's workspace, as an add from a provider does.
func onWorkspace(t *testing.T, p *plane, host, workspace string) {
	t.Helper()
	link := json.RawMessage(fmt.Sprintf(`{"provider":"do","workspace":%q}`, workspace))
	must(t, p.s.records.ChangeHost(t.Context(), host, func(h *records.MachineRecord) bool {
		h.Workspace = link
		return true
	}))
}

func memberOf(group *wire.MachineGroup, id string) *wire.MachineGroupMember {
	for i := range group.Members {
		if group.Members[i].ProviderId == id {
			return &group.Members[i]
		}
	}
	return nil
}

func TestMachineGroupDiscoverAndRegister(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	pools.set("pool-a", "1", "2")

	found, err := m.discoverMachineGroups(ctx, wire.MachineGroupDiscover{Provider: "do"}, owner)
	must(t, err)
	if len(found.Groups) != 2 || found.Groups[0].Registered || found.More != nil {
		t.Fatalf("discovered %+v", found)
	}
	if _, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a"}, owner); err == nil {
		t.Fatal("registered a group with no environment")
	}
	if _, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "gone",
		Environment: wire.MachineEnvironmentTest}, owner); err == nil {
		t.Fatal("registered a pool the provider does not list")
	}
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentStaging}, owner)
	must(t, err)
	if group.Name != "web" || group.Owner != owner || len(group.Members) != 2 || group.ListedAt == nil || deref(group.Desired) != 2 {
		t.Fatalf("registered %+v", group)
	}
	if member := memberOf(&group, "1"); member == nil || deref(member.Address) != "203.0.113.1" || member.Machine != nil {
		t.Fatalf("member 1 = %+v", member)
	}
	if _, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("registered the same pool twice: %v", err)
	}
	found, err = m.discoverMachineGroups(ctx, wire.MachineGroupDiscover{Provider: "do"}, owner)
	must(t, err)
	if !found.Groups[0].Registered || found.Groups[1].Registered {
		t.Fatalf("registered marks = %+v", found.Groups)
	}
	if _, err := m.machineGroupHistory(ctx, wire.MachineGroupHistoryQuery{ID: group.ID}, owner); err == nil {
		t.Fatal("history answered with no provider history")
	}
}

func TestMachineGroupDiscoverShowsFiftyAndCountsTheRest(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	pools.pools = nil
	for i := range 53 {
		pools.pools = append(pools.pools, wire.ProviderMachineGroup{ID: strconv.Itoa(i), Name: fmt.Sprint("pool ", i), State: "active"})
	}
	found, err := p.s.methods.discoverMachineGroups(t.Context(), wire.MachineGroupDiscover{Provider: "do"}, p.s.localOwner())
	must(t, err)
	if len(found.Groups) != 50 || deref(found.More) != 3 {
		t.Fatalf("shown %d, more %v", len(found.Groups), found.More)
	}
}

// A member that is already a machine of the owner's, by its workspace, joins the group
// with the group's environment. A repeated list changes nothing.
func TestMachineGroupLinksAnExistingMachineAndRepeats(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	host := p.host("droplet-1").member.Host
	onWorkspace(t, p, host, "1")
	pools.set("pool-a", "1", "2")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentProduction}, owner)
	must(t, err)
	if member := memberOf(&group, "1"); member == nil || deref(member.Machine) != wire.MachineRef(host) {
		t.Fatalf("member 1 = %+v", member)
	}
	record := p.s.records.Host(host)
	if deref(record.Group) != group.ID || record.EffectiveEnvironment() != wire.MachineEnvironmentProduction {
		t.Fatalf("machine group %v, environment %v", record.Group, record.Environment)
	}
	for range 2 {
		again, err := m.refreshMachineGroup(ctx, group.ID, owner)
		must(t, err)
		if len(again.Members) != 2 || deref(memberOf(&again, "1").Machine) != wire.MachineRef(host) || again.ListProblem != nil {
			t.Fatalf("repeated list = %+v", again)
		}
	}
}

// A failed or partial list keeps every member and says why.
func TestMachineGroupPartialListsKeepMembers(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	pools.set("pool-a", "1", "2")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	listedAt := deref(group.ListedAt)
	pools.set("pool-a", "1")
	pools.pageFails = true
	after, err := m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if len(after.Members) != 2 || memberOf(&after, "2").MissingSince != nil || !strings.Contains(deref(after.ListProblem), "incomplete") ||
		deref(after.ListedAt) != listedAt {
		t.Fatalf("after a partial list: %+v", after)
	}
	pools.pageFails = false
	pools.fail["pool-a"] = errors.New("It answered with HTTP 500.")
	after, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if len(after.Members) != 2 || deref(after.ListProblem) != "It answered with HTTP 500." {
		t.Fatalf("after a failed list: %+v", after)
	}
	pools.mu.Lock()
	pools.members["pool-a"] = make([]wire.MachineInfo, 501)
	for i := range pools.members["pool-a"] {
		pools.members["pool-a"][i] = wire.MachineInfo{ID: strconv.Itoa(i), Name: "d", State: "running"}
	}
	pools.mu.Unlock()
	after, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if len(after.Members) != 2 || !strings.Contains(deref(after.ListProblem), "more than 500") {
		t.Fatalf("after a list over the limit: %d members, %v", len(after.Members), after.ListProblem)
	}
	// Revoked: the owner can no longer use the provider. Nothing is removed.
	pools.revoked[owner] = true
	after, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if len(after.Members) != 2 || !strings.Contains(deref(after.ListProblem), "no longer use") {
		t.Fatalf("after revocation: %+v", after)
	}
}

// A member missing from two lists at least 10 minutes apart is gone, with its machine. A
// stopped member stays.
func TestMachineGroupRemovesAMemberGoneTwice(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	host := p.host("droplet-2").member.Host
	onWorkspace(t, p, host, "2")
	pools.set("pool-a", "1", "2")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	pools.mu.Lock()
	pools.members["pool-a"] = []wire.MachineInfo{{ID: "1", Name: "droplet-1", State: "off"}}
	pools.mu.Unlock()
	after, err := m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if memberOf(&after, "1").State != "off" || memberOf(&after, "2") == nil || memberOf(&after, "2").MissingSince == nil {
		t.Fatalf("after the first missing list: %+v", after.Members)
	}
	// A second list soon after keeps it.
	after, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if memberOf(&after, "2") == nil || p.s.records.Host(host) == nil {
		t.Fatal("a member was removed by two lists less than 10 minutes apart")
	}
	// Ten minutes on, it is gone, and so is its machine.
	stored, err := p.s.machineGroups.Get(ctx, group.ID)
	must(t, err)
	for i := range stored.Members {
		if stored.Members[i].ProviderId == "2" {
			stored.Members[i].MissingSince = new(wire.DateOf(time.Now().Add(-11 * time.Minute)))
		}
	}
	_, err = p.s.machineGroups.Put(ctx, *stored, stored.Rev)
	must(t, err)
	after, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if memberOf(&after, "2") != nil || memberOf(&after, "1") == nil {
		t.Fatalf("after ten minutes: %+v", after.Members)
	}
	if p.s.records.Host(host) != nil {
		t.Fatal("the gone member's machine was kept")
	}
}

// A member that two pools list is shown in the first group only, and the second says so.
func TestMachineGroupOverlappingPools(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	pools.set("pool-a", "1", "2")
	pools.set("pool-b", "2", "3")
	first, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	second, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-b",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	if memberOf(&second, "2") != nil || memberOf(&second, "3") == nil ||
		!strings.Contains(deref(second.ListProblem), "1 member is in the machine group web") {
		t.Fatalf("second group: %+v, %v", second.Members, second.ListProblem)
	}
	first, err = m.refreshMachineGroup(ctx, first.ID, owner)
	must(t, err)
	if memberOf(&first, "2") == nil || first.ListProblem != nil {
		t.Fatalf("first group: %+v", first)
	}
}

// A machine found only by name is a possible match: linked only by a person, and only to
// one member.
func TestMachineGroupLinkMember(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	host := p.host("droplet-1").member.Host
	pools.set("pool-a", "1", "2")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentStaging}, owner)
	must(t, err)
	if memberOf(&group, "1").Machine != nil {
		t.Fatal("a machine with no workspace link was linked by itself")
	}
	if _, err := m.linkMachineGroupMember(ctx, wire.MachineGroupLinkMember{ID: group.ID, Member: "1", Machine: wire.MachineRef(host)}, "stranger"); err == nil {
		t.Fatal("a stranger linked a member")
	}
	linked, err := m.linkMachineGroupMember(ctx, wire.MachineGroupLinkMember{ID: group.ID, Member: "1", Machine: wire.MachineRef(host)}, owner)
	must(t, err)
	if deref(memberOf(&linked, "1").Machine) != wire.MachineRef(host) {
		t.Fatalf("linked = %+v", linked.Members)
	}
	if record := p.s.records.Host(host); deref(record.Group) != group.ID || record.EffectiveEnvironment() != wire.MachineEnvironmentStaging {
		t.Fatalf("machine = %v %v", record.Group, record.Environment)
	}
	if _, err := m.linkMachineGroupMember(ctx, wire.MachineGroupLinkMember{ID: group.ID, Member: "2", Machine: wire.MachineRef(host)}, owner); err == nil {
		t.Fatal("one machine was linked to two members")
	}
	// The next list keeps the link.
	again, err := m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if deref(memberOf(&again, "1").Machine) != wire.MachineRef(host) {
		t.Fatalf("after a list: %+v", again.Members)
	}
	// The person removes the machine: the member has none after the next list.
	_, err = m.removeHost(ctx, host, Caller{Person: owner})
	must(t, err)
	again, err = m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	if memberOf(&again, "1").Machine != nil {
		t.Fatalf("a removed machine stayed linked: %+v", memberOf(&again, "1"))
	}
}

func TestMachineGroupListKeepsLinkMadeDuringProviderCall(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	host := p.host("droplet-1").member.Host
	pools.set("pool-a", "1")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentStaging}, owner)
	must(t, err)
	p.s.groupSource = groupPoolsBeforeMembers{fakeGroupPools: pools, before: func() {
		if !p.s.groupSync.TryLock() {
			t.Fatal("the provider call holds the group update lock")
		}
		p.s.groupSync.Unlock()
		_, err := m.linkMachineGroupMember(ctx, wire.MachineGroupLinkMember{ID: group.ID, Member: "1", Machine: wire.MachineRef(host)}, owner)
		must(t, err)
	}}
	pools.set("pool-a", "1", "2")
	listed, err := m.refreshMachineGroup(ctx, group.ID, owner)
	must(t, err)
	member := memberOf(&listed, "1")
	if member == nil || deref(member.Machine) != wire.MachineRef(host) || memberOf(&listed, "2") == nil {
		t.Fatalf("the refresh must keep the link and add the new member: %+v", listed.Members)
	}
}

// A removed group keeps its machines and their environment, unless the person removes them.
func TestMachineGroupRemoveKeepsTheEnvironment(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	host := p.host("droplet-1").member.Host
	onWorkspace(t, p, host, "1")
	pools.set("pool-a", "1")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentProduction}, owner)
	must(t, err)
	if _, err := m.removeMachineGroup(ctx, wire.MachineGroupRemove{ID: group.ID, Rev: group.Rev - 1}, owner, Caller{Person: owner}); err == nil {
		t.Fatal("removed with an old revision")
	}
	_, err = m.removeMachineGroup(ctx, wire.MachineGroupRemove{ID: group.ID, Rev: group.Rev}, owner, Caller{Person: owner})
	must(t, err)
	record := p.s.records.Host(host)
	if record == nil || record.Group != nil || record.EffectiveEnvironment() != wire.MachineEnvironmentProduction {
		t.Fatalf("machine after removal: %+v", record)
	}
	if got, _ := p.s.machineGroups.Get(ctx, group.ID); got != nil {
		t.Fatal("the group is still listed")
	}
	// Registered again and removed with its machines.
	group, err = m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	if deref(memberOf(&group, "1").Machine) != wire.MachineRef(host) {
		t.Fatalf("not linked again: %+v", group.Members)
	}
	_, err = m.removeMachineGroup(ctx, wire.MachineGroupRemove{ID: group.ID, Rev: group.Rev, RemoveMachines: true}, owner, Caller{Person: owner})
	must(t, err)
	if p.s.records.Host(host) != nil {
		t.Fatal("the group's machine was kept")
	}
}

// The list loop lists the pools once for each provider and owner, and every group.
func TestMachineGroupSyncAll(t *testing.T) {
	t.Parallel()
	p, pools := groupPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	pools.set("pool-a", "1")
	group, err := m.registerMachineGroup(ctx, wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentTest}, owner)
	must(t, err)
	pools.set("pool-a", "1", "2")
	p.s.syncAllMachineGroups(ctx)
	stored, err := p.s.machineGroups.Get(ctx, group.ID)
	must(t, err)
	if len(stored.Members) != 2 {
		t.Fatalf("after the loop: %+v", stored.Members)
	}
	// The pool is gone from the provider: nothing is removed.
	pools.mu.Lock()
	pools.pools = pools.pools[1:]
	pools.mu.Unlock()
	p.s.syncAllMachineGroups(ctx)
	stored, err = p.s.machineGroups.Get(ctx, group.ID)
	must(t, err)
	if len(stored.Members) != 2 || !strings.Contains(deref(stored.ListProblem), "no longer lists") {
		t.Fatalf("after the pool went: %+v", stored)
	}
}
