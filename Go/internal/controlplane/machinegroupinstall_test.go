package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeGroupInstaller is a carrying machine that installs on members: it joins with the
// code as install.sh does, or fails, or holds the install until it is let go.
type fakeGroupInstaller struct {
	t     *testing.T
	mu    sync.Mutex
	calls []string
	// hostOnly is each install's noRuntimes (#8086).
	hostOnly []bool
	fail     error
	hold     chan struct{}
	// held is told each install that waits on hold.
	held chan string
	// joined is what each join said: the host, or the refusal.
	joined []error
}

func (f *fakeGroupInstaller) GroupCarrier(wire.ProviderID) string { return "carrier" }

func (f *fakeGroupInstaller) InstallGroupMember(ctx context.Context, _ string, _ wire.ProviderID, destination, name, code string, noRuntimes bool) error {
	f.mu.Lock()
	f.calls = append(f.calls, destination)
	f.hostOnly = append(f.hostOnly, noRuntimes)
	fail, hold, held := f.fail, f.hold, f.held
	f.mu.Unlock()
	if hold != nil {
		if held != nil {
			held <- destination
		}
		<-hold
	}
	if fail != nil {
		return fail
	}
	parsed, err := controllink.ParseCode(code)
	if err != nil {
		return err
	}
	// A folder of its own, not t.TempDir: a join's files can still be written as the test
	// ends, and TempDir's cleanup fails the test on a folder that is not empty yet.
	root, err := os.MkdirTemp("", "group-join-")
	if err != nil {
		return err
	}
	f.t.Cleanup(func() { _ = os.RemoveAll(root) })
	_, err = controllink.Enroll(ctx, root, parsed, controllink.NewPrivateKey(), fakeHello(name))
	f.mu.Lock()
	f.joined = append(f.joined, err)
	f.mu.Unlock()
	return err
}

func (f *fakeGroupInstaller) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func installPlane(t *testing.T) (*plane, *fakeGroupPools, *fakeGroupInstaller) {
	t.Helper()
	p, pools := groupPlane(t)
	installer := &fakeGroupInstaller{t: t}
	p.s.groupInstaller = installer
	// The steps are written in batches (#8126), here short ones.
	p.s.groupInstallBatch = 10 * time.Millisecond
	return p, pools, installer
}

// eventually waits for the group to be as ok says.
func eventually(t *testing.T, p *plane, id string, ok func(wire.MachineGroup) bool) wire.MachineGroup {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		group, err := p.s.machineGroups.Get(t.Context(), id)
		must(t, err)
		if ok(group.MachineGroup) {
			return group.MachineGroup
		}
		if time.Now().After(deadline) {
			t.Fatalf("the group never got there: %+v", group.Members)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func stateOf(group *wire.MachineGroup, id string) string {
	if member := memberOf(group, id); member != nil {
		return installState(member)
	}
	return "gone"
}

func registerPool(t *testing.T, p *plane, owner string) wire.MachineGroup {
	t.Helper()
	group, err := p.s.methods.registerMachineGroup(t.Context(), wire.MachineGroupRegister{Provider: "do", ProviderGroup: "pool-a",
		Environment: wire.MachineEnvironmentStaging}, owner)
	must(t, err)
	return group
}

func TestMachineGroupInstallJoinsTheApprovedMembers(t *testing.T) {
	t.Parallel()
	p, pools, installer := installPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	if !wire.Has(capabilities(), wire.CapMachineGroups1) {
		t.Fatal("machineGroups/1 is not advertised with all its methods ready")
	}
	pools.set("pool-a", "1", "2", "3")
	pools.mu.Lock()
	pools.members["pool-a"][2].State = "stopped"
	pools.mu.Unlock()
	group := registerPool(t, p, owner)

	for _, bad := range []wire.MachineGroupSSH{{User: ""}, {User: "root; rm"}, {User: "root", Port: new(int64(0))}} {
		if _, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, SSH: bad, Rev: group.Rev}, owner); err == nil {
			t.Fatalf("approved with ssh %+v", bad)
		}
	}
	if _, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, SSH: wire.MachineGroupSSH{User: "root"},
		Rev: group.Rev - 1}, owner); err == nil {
		t.Fatal("approved a stale revision")
	}
	if _, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, SSH: wire.MachineGroupSSH{User: "root"},
		Rev: group.Rev}, "stranger"); err == nil {
		t.Fatal("a stranger approved the install")
	}
	approved, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID,
		SSH: wire.MachineGroupSSH{User: "root", Port: new(int64(2222))}, Rev: group.Rev}, owner)
	must(t, err)
	if approved.Install == nil || approved.Install.ApprovedBy != owner || approved.Install.NewMembers {
		t.Fatalf("approval = %+v", approved.Install)
	}
	// The member is kept first, then its machine joins the group.
	inGroup := func(g wire.MachineGroup, id string) bool {
		member := memberOf(&g, id)
		if installState(member) != memberInstallInstalled || member.Machine == nil {
			return false
		}
		host := p.s.records.Host(string(*member.Machine))
		return host != nil && deref(host.Group) == g.ID
	}
	group = eventually(t, p, group.ID, func(g wire.MachineGroup) bool { return inGroup(g, "1") && inGroup(g, "2") })
	if stateOf(&group, "3") != memberInstallWaiting {
		t.Fatalf("the stopped member: %q", stateOf(&group, "3"))
	}
	for _, id := range []string{"1", "2"} {
		host := p.s.records.Host(string(*memberOf(&group, id).Machine))
		if host == nil || deref(host.Group) != group.ID || host.Environment == nil || *host.Environment != wire.MachineEnvironmentStaging ||
			p.s.ownerOf(host.ID) != owner {
			t.Fatalf("member %s's machine = %+v", id, host)
		}
	}
	if got := installer.count(); got != 2 {
		t.Fatalf("%d installs, want 2", got)
	}
	if installer.calls[0] != "ssh://root@203.0.113.1:2222" && installer.calls[1] != "ssh://root@203.0.113.1:2222" {
		t.Fatalf("destinations %v", installer.calls)
	}
	// Sessions do not run in staging by default, so each member gets the host only (#8086).
	if installer.hostOnly[0] != true || installer.hostOnly[1] != true {
		t.Fatalf("noRuntimes %v, want the host only in staging", installer.hostOnly)
	}

	// A list later: the installed members are not installed again, and a new member is
	// not installed without newMembers. Member 3 stays stopped, so the list must not
	// install it (pools.set marks every member running).
	pools.mu.Lock()
	pools.members["pool-a"] = []wire.MachineInfo{
		{ID: "1", Name: "droplet-1", State: "running", Addresses: []string{"203.0.113.1"}},
		{ID: "2", Name: "droplet-2", State: "running", Addresses: []string{"203.0.113.2"}},
		{ID: "3", Name: "droplet-3", State: "stopped", Addresses: []string{"203.0.113.3"}},
		{ID: "4", Name: "droplet-4", State: "running", Addresses: []string{"203.0.113.4"}},
	}
	pools.mu.Unlock()
	p.s.syncAllMachineGroups(ctx)
	group = eventually(t, p, group.ID, func(g wire.MachineGroup) bool { return memberOf(&g, "4") != nil })
	if stateOf(&group, "4") != "" || installer.count() != 2 {
		t.Fatalf("new member: %q, %d installs", stateOf(&group, "4"), installer.count())
	}
}

func TestMachineGroupInstallTakesNewMembers(t *testing.T) {
	t.Parallel()
	p, pools, installer := installPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	group := registerPool(t, p, owner)
	_, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, NewMembers: true,
		SSH: wire.MachineGroupSSH{User: "ubuntu"}, Rev: group.Rev}, owner)
	must(t, err)
	pools.set("pool-a", "7")
	p.s.syncAllMachineGroups(ctx)
	eventually(t, p, group.ID, func(g wire.MachineGroup) bool {
		return stateOf(&g, "7") == memberInstallInstalled && memberOf(&g, "7").Machine != nil
	})
	if installer.calls[0] != "ubuntu@203.0.113.7" {
		t.Fatalf("destination %v", installer.calls)
	}
}

func TestMachineGroupInstallTriesThreeTimesThenWaitsForTryAgain(t *testing.T) {
	t.Parallel()
	p, pools, installer := installPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	lines := make([]string, 0, 30)
	for i := range 30 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	installer.fail = errors.New(strings.Join(lines, "\n"))
	pools.set("pool-a", "1")
	group := registerPool(t, p, owner)
	if _, err := m.installMachineGroupMemberAgain(ctx, wire.MachineGroupInstallAgain{ID: group.ID, Member: "1"}, owner); err == nil {
		t.Fatal("Try Again before the approval")
	}
	_, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, SSH: wire.MachineGroupSSH{User: "root"},
		Rev: group.Rev}, owner)
	must(t, err)
	failed := func(tries int) wire.MachineGroup {
		t.Helper()
		return eventually(t, p, group.ID, func(g wire.MachineGroup) bool {
			return stateOf(&g, "1") == memberInstallFailed && installer.count() == tries && !p.s.memberRunning(g.ID, "1")
		})
	}
	group = failed(1)
	failure := deref(memberOf(&group, "1").Install.Failure)
	if !strings.HasPrefix(failure, "line 10\n") || !strings.HasSuffix(failure, "line 29") {
		t.Fatalf("failure kept: %q", failure)
	}
	for tries := 2; tries <= groupInstallTries; tries++ {
		p.s.syncAllMachineGroups(ctx)
		failed(tries)
	}
	p.s.syncAllMachineGroups(ctx)
	p.s.syncAllMachineGroups(ctx)
	if got := installer.count(); got != groupInstallTries {
		t.Fatalf("%d tries, want %d", got, groupInstallTries)
	}
	if _, err := m.installMachineGroupMemberAgain(ctx, wire.MachineGroupInstallAgain{ID: group.ID, Member: "9"}, owner); err == nil {
		t.Fatal("Try Again on a member the group does not have")
	}
	if _, err := m.installMachineGroupMemberAgain(ctx, wire.MachineGroupInstallAgain{ID: group.ID, Member: "1"}, "stranger"); err == nil {
		t.Fatal("a stranger tried again")
	}
	installer.mu.Lock()
	installer.fail = nil
	installer.mu.Unlock()
	_, err = m.installMachineGroupMemberAgain(ctx, wire.MachineGroupInstallAgain{ID: group.ID, Member: "1"}, owner)
	must(t, err)
	eventually(t, p, group.ID, func(g wire.MachineGroup) bool { return memberOf(&g, "1").Machine != nil })
	if _, err := m.installMachineGroupMemberAgain(ctx, wire.MachineGroupInstallAgain{ID: group.ID, Member: "1"}, owner); err == nil {
		t.Fatal("Try Again on a member that is a machine")
	}
}

func TestMachineGroupStopInstallVoidsTheRunningTry(t *testing.T) {
	t.Parallel()
	p, pools, installer := installPlane(t)
	m, ctx, owner := p.s.methods, t.Context(), p.s.localOwner()
	installer.hold, installer.held = make(chan struct{}), make(chan string, 4)
	pools.set("pool-a", "1")
	group := registerPool(t, p, owner)
	approved, err := m.approveMachineGroupInstall(ctx, wire.MachineGroupApproveInstall{ID: group.ID, SSH: wire.MachineGroupSSH{User: "root"},
		Rev: group.Rev}, owner)
	must(t, err)
	<-installer.held
	// The same member is not installed twice while its try runs.
	p.s.queueGroupInstalls(ctx, group.ID)
	p.s.syncAllMachineGroups(ctx)
	group = eventually(t, p, group.ID, func(g wire.MachineGroup) bool { return stateOf(&g, "1") == memberInstallInstalling })
	if got := installer.count(); got != 1 {
		t.Fatalf("%d installs while one runs", got)
	}
	if _, err := m.stopMachineGroupInstall(ctx, wire.MachineGroupRevision{ID: group.ID, Rev: approved.Rev}, owner); err == nil {
		t.Fatal("stopped a stale revision")
	}
	stopped, err := m.stopMachineGroupInstall(ctx, wire.MachineGroupRevision{ID: group.ID, Rev: group.Rev}, owner)
	must(t, err)
	if stopped.Install != nil || memberOf(&stopped, "1").Install != nil {
		t.Fatalf("after the stop: %+v, %+v", stopped.Install, memberOf(&stopped, "1").Install)
	}
	close(installer.hold)
	deadline := time.Now().Add(10 * time.Second)
	for {
		installer.mu.Lock()
		joined := append([]error{}, installer.joined...)
		installer.mu.Unlock()
		if len(joined) == 1 {
			if joined[0] == nil {
				t.Fatal("a try that was stopped joined")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stopped try never ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for p.s.memberRunning(group.ID, "1") {
		time.Sleep(10 * time.Millisecond)
	}
	after, err := p.s.machineGroups.Get(ctx, group.ID)
	must(t, err)
	if member := memberOf(&after.MachineGroup, "1"); member.Install != nil || member.Machine != nil {
		t.Fatalf("the stopped try kept %+v", member)
	}
	p.s.syncAllMachineGroups(ctx)
	if got := installer.count(); got != 1 {
		t.Fatalf("%d installs after the stop", got)
	}
}

// A member gets runtimes only when the organisation's sessionEnvironments lets sessions run
// in its group's environment (#8086): with no policy, development and test.
func TestMachineGroupInstallHasRuntimesOnlyWhereSessionsRun(t *testing.T) {
	t.Parallel()
	p, _, _ := installPlane(t)
	ctx := t.Context()
	check := func(when string, want map[wire.MachineEnvironment]bool) {
		t.Helper()
		for environment, runs := range want {
			if got := p.s.sessionsRunIn(ctx, environment); got != runs {
				t.Errorf("%s: sessions run in %s = %v, want %v", when, environment, got, runs)
			}
		}
	}
	check("no policy", map[wire.MachineEnvironment]bool{wire.MachineEnvironmentDevelopment: true, wire.MachineEnvironmentTest: true,
		wire.MachineEnvironmentStaging: false, wire.MachineEnvironmentProduction: false})
	when := store.Absent
	keep := func(policy wire.OrgPolicy) {
		t.Helper()
		raw, err := json.Marshal(policy)
		must(t, err)
		tag, err := p.s.cfg.Store.Put(ctx, policyKey, raw, when)
		must(t, err)
		when = store.Matching(tag)
	}
	keep(wire.OrgPolicy{Version: 1, SessionEnvironments: []wire.MachineEnvironment{wire.MachineEnvironmentStaging}})
	check("staging only", map[wire.MachineEnvironment]bool{wire.MachineEnvironmentDevelopment: false,
		wire.MachineEnvironmentStaging: true, wire.MachineEnvironmentProduction: false})
	keep(wire.OrgPolicy{Version: 2, SessionEnvironments: []wire.MachineEnvironment{}})
	check("none", map[wire.MachineEnvironment]bool{wire.MachineEnvironmentDevelopment: false, wire.MachineEnvironmentTest: false})
}
