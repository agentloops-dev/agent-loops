package controlplane

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachineGroupReadsAndCapability(t *testing.T) {
	t.Parallel()
	plane := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	m := plane.s.methods
	ctx := t.Context()
	members := make([]wire.MachineGroupMember, 101)
	for i := range members {
		members[i].ProviderId = fmt.Sprint(i)
	}
	group, err := plane.s.machineGroups.Put(ctx, records.MachineGroupRecord{MachineGroup: wire.MachineGroup{
		Owner: "owner", Provider: "provider", ProviderGroup: "pool", Name: "Pool",
		Environment: wire.MachineEnvironmentTest, Members: members,
	}}, 0)
	must(t, err)
	if wire.Has(capabilities(), wire.CapMachineGroups1) {
		t.Fatal("machineGroups/1 was advertised before all its methods were ready")
	}
	for _, person := range []string{"owner", plane.s.localOwner()} {
		list, err := m.listMachineGroups(ctx, wire.MachineGroupListQuery{Environment: new(wire.MachineEnvironmentTest)}, person)
		must(t, err)
		if len(list) != 1 || list[0].MemberCount != 101 || list[0].ID != group.ID {
			t.Fatalf("list for %q: %+v", person, list)
		}
	}
	list, err := m.listMachineGroups(ctx, wire.MachineGroupListQuery{}, "stranger")
	must(t, err)
	if len(list) != 0 {
		t.Fatal("a stranger can list the group")
	}
	list, err = m.listMachineGroups(ctx, wire.MachineGroupListQuery{Provider: new(wire.ProviderID("other"))}, "owner")
	must(t, err)
	if len(list) != 0 {
		t.Fatal("provider filter matched a different provider")
	}
	if _, err := m.machineGroupFor(ctx, group.ID, "stranger"); err == nil {
		t.Fatal("a stranger can read the group")
	}
	detail, err := m.machineGroupFor(ctx, group.ID, "owner")
	must(t, err)
	page, err := machineGroupPage(detail.MachineGroup, nil, nil)
	must(t, err)
	if len(page.Members) != 100 || page.Next == nil {
		t.Fatalf("first page: %d, next %v", len(page.Members), page.Next)
	}
	page, err = machineGroupPage(detail.MachineGroup, page.Next, nil)
	must(t, err)
	if len(page.Members) != 1 || page.Members[0].ProviderId != "100" || page.Next != nil {
		t.Fatalf("last page: %+v", page)
	}
	if _, err = machineGroupPage(detail.MachineGroup, new("invalid"), nil); err == nil {
		t.Fatal("invalid page cursor was accepted")
	}
}

func TestMachineGroupMachineFiltersAndLabels(t *testing.T) {
	t.Parallel()
	filter := newMachineFilter(wire.MachineListQuery{Environment: new(wire.MachineEnvironmentDevelopment)})
	if !filter.matches(machineFacts{}, "") {
		t.Fatal("development filter omitted an older machine")
	}
	filter = newMachineFilter(wire.MachineListQuery{Group: new("group"), Environment: new(wire.MachineEnvironmentTest)})
	host := records.MachineRecord{Group: new("group"), Environment: new(wire.MachineEnvironmentTest)}
	if !filter.matches(machineFacts{record: host}, "") || filter.matches(machineFacts{}, "") {
		t.Fatal("group and environment filters did not restrict the rows")
	}
	for _, label := range []string{"Group=mine", "environment=production"} {
		if _, err := cleanLabels([]string{label}); err == nil {
			t.Fatalf("accepted reserved label %q", label)
		}
	}
}

func TestMachineGroupEnvironmentUpdatesAndObservesVersion(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	host := p.host("group-host").member.Host
	ctx := t.Context()
	group, err := p.s.machineGroups.Put(ctx, records.MachineGroupRecord{MachineGroup: wire.MachineGroup{
		Owner: p.s.localOwner(), Provider: "provider", ProviderGroup: "pool", Name: "Pool",
		Environment: wire.MachineEnvironmentTest,
	}}, 0)
	must(t, err)
	must(t, p.s.records.ChangeHost(ctx, host, func(record *records.MachineRecord) bool {
		record.Group, record.Environment = &group.ID, &group.Environment
		return true
	}))

	p.s.copies.take(host, "agents/list", `{"result":[{"id":"A1","state":"running"}]}`)
	request := wire.MachineGroupSet{ID: group.ID, Rev: group.Rev, Environment: new(wire.MachineEnvironmentProduction)}
	if _, err = p.s.methods.setMachineGroup(ctx, request, group.Owner); err == nil {
		t.Fatal("changed a group with running sessions without confirmation")
	}
	request.ConfirmRunning = new(true)
	_, err = p.s.methods.setMachineGroup(ctx, request, group.Owner)
	must(t, err)
	record := p.s.records.Host(host)
	if record.EffectiveEnvironment() != wire.MachineEnvironmentProduction {
		t.Fatalf("stored environment = %s", record.EffectiveEnvironment())
	}

	hello, err := json.Marshal(wire.MachineHello{MachineID: "group-host", Version: "0.19.0"})
	must(t, err)
	answer, err := p.s.methods.HostSaid(host, "machine/hello", hello)
	must(t, err)
	if got := answer.(wire.MachineHelloAnswer).Environment; deref(got) != wire.MachineEnvironmentProduction {
		t.Fatalf("hello environment = %v", got)
	}
	versions, err := p.s.machineVersions(ctx, host)
	must(t, err)
	if len(versions.Deploys) == 0 {
		t.Fatal("missing version observation")
	}
	target := versions.Deploys[0].Target
	if target.Environment.Name != "production" || target.Labels["group"] != "Pool" || target.Labels["machine"] != host {
		t.Fatalf("observation target = %+v", target)
	}
}
