package controlplane

import (
	"encoding/json"
	"fmt"
	"strconv"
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
		members[i].ProviderId = strconv.Itoa(i)
	}
	group, err := plane.s.machineGroups.Put(ctx, records.MachineGroupRecord{MachineGroup: wire.MachineGroup{
		Owner: "owner", Provider: "provider", ProviderGroup: "pool", Name: "Pool",
		Environment: wire.MachineEnvironmentTest, Members: members,
	}}, 0)
	must(t, err)
	if !wire.Has(capabilities(), wire.CapMachineGroups1) {
		t.Fatal("machineGroups/1 is not advertised with all its methods ready")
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
	page, err := machineGroupPage(detail.MachineGroup, nil, nil, machineGroupFilter{})
	must(t, err)
	if len(page.Members) != 100 || page.Next == nil {
		t.Fatalf("first page: %d, next %v", len(page.Members), page.Next)
	}
	page, err = machineGroupPage(detail.MachineGroup, page.Next, nil, machineGroupFilter{})
	must(t, err)
	if len(page.Members) != 1 || page.Members[0].ProviderId != "100" || page.Next != nil {
		t.Fatalf("last page: %+v", page)
	}
	if _, err = machineGroupPage(detail.MachineGroup, new("invalid"), nil, machineGroupFilter{}); err == nil {
		t.Fatal("invalid page cursor was accepted")
	}
}

// A pool of hundreds (#8128): the page counts every member's install state and filters by
// install state and name before it pages, so a filtered page reads past the first hundred.
func TestMachineGroupPageCountsAndFilters(t *testing.T) {
	t.Parallel()
	running, address := "running", new("10.0.0.1")
	install := func(state string) *wire.MachineGroupMemberInstall {
		return &wire.MachineGroupMemberInstall{State: state}
	}
	var members []wire.MachineGroupMember
	add := func(n int, prefix string, member wire.MachineGroupMember) {
		for i := range n {
			member.ProviderId = fmt.Sprintf("%s-%d", prefix, i)
			member.Name = fmt.Sprintf("%s-%03d", prefix, i)
			members = append(members, member)
		}
	}
	add(150, "web", wire.MachineGroupMember{State: running, Address: address})                        // approved, no install yet: queued
	add(120, "api", wire.MachineGroupMember{State: running, Machine: new(wire.MachineRef("m"))})      // installed
	add(3, "db", wire.MachineGroupMember{State: running, Install: install(memberInstallInstalling)})  // installing
	add(105, "batch", wire.MachineGroupMember{State: running, Install: install(memberInstallFailed)}) // failed
	add(2, "cold", wire.MachineGroupMember{State: "stopped", Install: install(memberInstallWaiting)}) // waiting
	add(1, "noaddr", wire.MachineGroupMember{State: running})                                         // waiting
	group := wire.MachineGroup{Install: &wire.MachineGroupInstallApproval{}, Members: members}

	page, err := machineGroupPage(group, nil, nil, machineGroupFilter{})
	must(t, err)
	want := wire.MachineGroupInstallCounts{Installed: 120, Installing: 3, Queued: 150, Failed: 105, Waiting: 3}
	if page.InstallCounts == nil || *page.InstallCounts != want || page.Matched == nil || *page.Matched != 381 {
		t.Fatalf("counts %+v matched %v", page.InstallCounts, page.Matched)
	}

	failed, err := newMachineGroupFilter(wire.MachineGroupGet{Install: new(wire.MachineGroupInstallStateFailed)})
	must(t, err)
	page, err = machineGroupPage(group, nil, nil, failed)
	must(t, err)
	if len(page.Members) != 100 || page.Next == nil || *page.Matched != 105 || *page.InstallCounts != want {
		t.Fatalf("failed, first page: %d members, matched %d", len(page.Members), *page.Matched)
	}
	page, err = machineGroupPage(group, page.Next, nil, failed)
	must(t, err)
	if len(page.Members) != 5 || page.Next != nil || page.Members[4].Name != "batch-104" {
		t.Fatalf("failed, last page: %+v", page.Members)
	}

	search, err := newMachineGroupFilter(wire.MachineGroupGet{Search: new("  WEB-14 "), Install: new(wire.MachineGroupInstallStateQueued)})
	must(t, err)
	page, err = machineGroupPage(group, nil, nil, search)
	must(t, err)
	if *page.Matched != 10 || page.Members[0].Name != "web-140" {
		t.Fatalf("search: matched %d, first %+v", *page.Matched, page.Members)
	}

	unapproved := group
	unapproved.Install = nil
	page, err = machineGroupPage(unapproved, nil, nil, machineGroupFilter{})
	must(t, err)
	if page.InstallCounts.Queued != 0 || page.InstallCounts.Waiting != 153 {
		t.Fatalf("with no approval nothing is queued: %+v", page.InstallCounts)
	}

	if _, err := newMachineGroupFilter(wire.MachineGroupGet{Install: new(wire.MachineGroupInstallState("lost"))}); err == nil {
		t.Fatal("an unknown install state was accepted")
	}
}

func TestMachineGroupMachineFiltersAndLabels(t *testing.T) {
	t.Parallel()
	filter := newMachineFilter(&wire.MachineListQuery{Environment: new(wire.MachineEnvironmentDevelopment)})
	if !filter.matches(&machineFacts{}, "") {
		t.Fatal("development filter omitted an older machine")
	}
	filter = newMachineFilter(&wire.MachineListQuery{Group: new("group"), Environment: new(wire.MachineEnvironmentTest)})
	host := records.MachineRecord{Group: new("group"), Environment: new(wire.MachineEnvironmentTest)}
	if !filter.matches(&machineFacts{record: host}, "") || filter.matches(&machineFacts{}, "") {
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
