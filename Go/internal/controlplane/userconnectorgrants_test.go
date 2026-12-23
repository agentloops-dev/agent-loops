package controlplane

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func userGrantFixture() (*Service, *records.Project, wire.UserConnectorGrant) {
	now := time.Now()
	s := &Service{cfg: Config{Now: func() time.Time { return now }}}
	project := &records.Project{ID: "project", Owner: "sam", Events: &records.ProjectEventState{Organisation: "org",
		Lease: &records.ProjectEventLease{Machine: "h-leader", Folder: "f", Generation: 4, ExpiresAt: now.Add(time.Minute)}}}
	grant := wire.UserConnectorGrant{ID: records.NewUUID(), Scope: wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "project"},
		Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"}, Operations: []string{"send"},
		Leader:   wire.UserConnectorLeader{Machine: "h-leader", Key: make([]byte, 65)},
		Approval: wire.UserConnectorApproval{Key: make([]byte, 65), Sig: make([]byte, 64)}}
	return s, project, grant
}

func TestAUserConnectorGrantBindsTheProjectAndTheOwnerAlone(t *testing.T) {
	t.Parallel()
	s, project, grant := userGrantFixture()
	check := func(g wire.UserConnectorGrant) error {
		return s.userConnectorGrantShape(project, &wire.UserConnectorGrantSet{Project: "project", ID: g.ID, Grant: &g})
	}
	if err := check(grant); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*wire.UserConnectorGrant){
		"another project":      func(g *wire.UserConnectorGrant) { g.Scope.ProjectId = "other" },
		"another organisation": func(g *wire.UserConnectorGrant) { g.Scope.OrganisationId = "other" },
		"another owner":        func(g *wire.UserConnectorGrant) { g.Owner = "kim" },
		"a project member":     func(g *wire.UserConnectorGrant) { g.Callers = []string{"sam", "kim"} },
		"no callers":           func(g *wire.UserConnectorGrant) { g.Callers = nil },
		"no tools":             func(g *wire.UserConnectorGrant) { g.Operations = nil },
		"no revision":          func(g *wire.UserConnectorGrant) { g.Revision = "" },
		"no leader key":        func(g *wire.UserConnectorGrant) { g.Leader.Key = nil },
		"no approval":          func(g *wire.UserConnectorGrant) { g.Approval = wire.UserConnectorApproval{} },
		"expired":              func(g *wire.UserConnectorGrant) { g.Expires = new(wire.DateOf(time.Now().Add(-time.Hour))) },
	} {
		g := grant
		change(&g)
		if check(g) == nil {
			t.Errorf("%s: the grant was taken", name)
		}
	}
}

func TestAUserConnectorGrantIsRevokedAndTheRevisionMovesOnEveryChange(t *testing.T) {
	t.Parallel()
	s, project, grant := userGrantFixture()
	// The leader check needs the stores: this test changes the record only.
	state := *project.Events
	state.UserGrants = []wire.UserConnectorGrant{grant}
	state.GrantRevision = 1
	project.Events = &state
	if got := s.userConnectorGrants(project); got.Revision != 1 || len(got.Grants) != 1 || got.Leader == nil || got.Leader.Generation != 4 {
		t.Fatalf("%+v", got)
	}
	revoked, err := s.changeUserConnectorGrant(t.Context(), project, &wire.UserConnectorGrantSet{Project: "project", ID: grant.ID, Revision: 1})
	if err != nil || revoked == nil || revoked.Events.GrantRevision != 2 || len(revoked.Events.UserGrants) != 0 {
		t.Fatalf("%+v, %v", revoked, err)
	}
	if _, err := s.changeUserConnectorGrant(t.Context(), project, &wire.UserConnectorGrantSet{Project: "project", ID: grant.ID, Revision: 0}); err == nil {
		t.Fatal("a stale revision changed the grants")
	}
	// An ended lease names no leader.
	state.Lease = &records.ProjectEventLease{Machine: "h-leader", Generation: 4, ExpiresAt: time.Now().Add(-time.Hour)}
	project.Events = &state
	if got := s.userConnectorGrants(project); got.Leader != nil {
		t.Fatalf("an ended lease has a leader: %+v", got.Leader)
	}
}

func TestRefusedUserCallsKeepTheNewestAndNothingOlderThanNinetyDays(t *testing.T) {
	t.Parallel()
	s, project, _ := userGrantFixture()
	now := s.now()
	old := wire.UserConnectorRefusal{At: wire.DateOf(now.Add(-91 * 24 * time.Hour)), Connector: "mail", Reason: wire.UserConnectorRefusalReasonEnded}
	state := *project.Events
	state.UserRefusals = []wire.UserConnectorRefusal{old}
	project.Events = &state
	for range userRefusalsMost + 10 {
		project = withUserRefusal(project, now, &wire.UserConnectorRefusalSet{Project: "project", Connector: "mail", Tool: new("send"),
			Reason: wire.UserConnectorRefusalReasonNotAllowed})
	}
	if got := len(project.Events.UserRefusals); got != userRefusalsMost {
		t.Fatalf("%d refusals kept, want %d", got, userRefusalsMost)
	}
	answer := s.userConnectorGrants(project)
	if len(answer.Refusals) != userRefusalsMost || answer.Refusals[0].Reason != wire.UserConnectorRefusalReasonNotAllowed {
		t.Fatalf("%+v", answer.Refusals)
	}
	// A later read drops what has aged out, even when no new refusal came.
	state = *project.Events
	state.UserRefusals = append(slices.Clone(state.UserRefusals), old)
	project.Events = &state
	if got := len(s.userConnectorGrants(project).Refusals); got != userRefusalsMost {
		t.Fatalf("a 91-day-old refusal was shown: %d", got)
	}
}

func TestUserConnectorGrantsListTheNewestCallApprovals(t *testing.T) {
	t.Parallel()
	s, project, _ := userGrantFixture()
	state := *project.Events
	for i := range userCallApprovalsMost + 5 {
		state.UserCallApprovals = append(state.UserCallApprovals, wire.UserConnectorCallApproval{
			ID: records.NewUUID(), Connector: "mail", Caller: "sam", Operation: "send", Status: "pending",
			Requested: wire.DateOf(time.Unix(int64(i), 0))})
	}
	project.Events = &state
	got := s.userConnectorGrants(project).Approvals
	if len(got) != userCallApprovalsMost || got[len(got)-1].ID != state.UserCallApprovals[len(state.UserCallApprovals)-1].ID {
		t.Fatalf("approvals = %d, want the newest %d", len(got), userCallApprovalsMost)
	}
}

func TestTheRelayReasonsAreKeptInTheRefusalList(t *testing.T) {
	t.Parallel()
	s, project, _ := userGrantFixture()
	for _, reason := range []wire.UserConnectorRefusalReason{wire.UserConnectorRefusalReasonNoLeader, wire.UserConnectorRefusalReasonLeaderOffline} {
		project = withUserRefusal(project, s.now(), &wire.UserConnectorRefusalSet{Project: "project", Connector: "mail", Reason: reason})
		if got := s.userConnectorGrants(project).Refusals[0]; got.Reason != reason || got.Tool != nil {
			t.Fatalf("%+v", got)
		}
	}
}

func TestAGrantNamesAMachineAndKeysForEachCallerOtherThanTheOwner(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	s := p.s
	_, project, grant := userGrantFixture()
	kim, lee := "kim", "lee"
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "k-1", Name: "K", Platform: "macOS arm64", Owner: &kim}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "l-1", Name: "L", Platform: "macOS arm64", Owner: &lee}))
	member := wire.UserConnectorMember{Person: "kim", Machine: "k-1", Key: make([]byte, 65), SealingKey: make([]byte, 65)}
	with := func(change func(g *wire.UserConnectorGrant)) error {
		g := grant
		g.Callers = []string{"sam", "kim"}
		g.Members = []wire.UserConnectorMember{member}
		change(&g)
		return s.userConnectorGrantShape(project, &wire.UserConnectorGrantSet{Project: "project", ID: g.ID, Grant: &g})
	}
	if err := with(func(*wire.UserConnectorGrant) {}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*wire.UserConnectorGrant){
		"no machine for the caller":   func(g *wire.UserConnectorGrant) { g.Members = nil },
		"a machine of another person": func(g *wire.UserConnectorGrant) { g.Members[0].Machine = "l-1" },
		"an unknown machine":          func(g *wire.UserConnectorGrant) { g.Members[0].Machine = "nobody" },
		"the owner as a member":       func(g *wire.UserConnectorGrant) { g.Members[0].Person = "sam" },
		"a person who is not a caller": func(g *wire.UserConnectorGrant) {
			g.Members = append(g.Members, wire.UserConnectorMember{Person: "lee", Machine: "l-1", Key: make([]byte, 65), SealingKey: make([]byte, 65)})
		},
		"a short key":       func(g *wire.UserConnectorGrant) { g.Members[0].Key = make([]byte, 3) },
		"no sealing key":    func(g *wire.UserConnectorGrant) { g.Members[0].SealingKey = nil },
		"too many machines": func(g *wire.UserConnectorGrant) { g.Members = slices.Repeat(g.Members, userGrantMembersMost+1) },
	} {
		if with(change) == nil {
			t.Errorf("%s: the grant was taken", name)
		}
	}
}

func TestAMachineThatAGrantNamesMayRelayACallButAnotherMayNot(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	s := p.s
	_, project, grant := userGrantFixture()
	kim, lee := "kim", "lee"
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "k-1", Name: "K", Platform: "macOS arm64", Owner: &kim}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "l-1", Name: "L", Platform: "macOS arm64", Owner: &lee}))
	grant.Callers = []string{"sam", "kim"}
	grant.Members = []wire.UserConnectorMember{{Person: "kim", Machine: "k-1", Key: make([]byte, 65), SealingKey: make([]byte, 65)}}
	state := *project.Events
	state.UserGrants = []wire.UserConnectorGrant{grant}
	project.Events = &state
	call := wire.UserConnectorCall{Scope: grant.Scope, Connector: "mail", Grant: grant.ID, Caller: "k-1", Leader: "h-leader"}
	if !s.canCallProjectConnectors("k-1", project, &call) {
		t.Error("the machine the grant names was refused")
	}
	if s.canCallProjectConnectors("l-1", project, &call) {
		t.Error("a machine the grant does not name was taken")
	}
	other := call
	other.Grant = "another"
	if s.canCallProjectConnectors("k-1", project, &other) {
		t.Error("a call under another grant was taken")
	}
}

// #10307: a machine of another member reads the owner's lock and the grants only when a grant
// names that very machine for its own person.
func TestOnlyAMachineAGrantNamesMayReadTheOwnersLockAndItsGrants(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	s := p.s
	_, project, grant := userGrantFixture()
	kim, lee, sam := "kim", "lee", "sam"
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "k-1", Name: "K", Platform: "macOS arm64", Owner: &kim}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "k-2", Name: "K2", Platform: "macOS arm64", Owner: &kim}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "l-1", Name: "L", Platform: "macOS arm64", Owner: &lee}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "s-1", Name: "S", Platform: "macOS arm64", Owner: &sam}))
	grant.Callers = []string{"sam", "kim"}
	grant.Members = []wire.UserConnectorMember{{Person: "kim", Machine: "k-1", Key: make([]byte, 65), SealingKey: make([]byte, 65)}}
	state := *project.Events
	state.UserGrants = []wire.UserConnectorGrant{grant}
	project.Events = &state
	for host, want := range map[string]bool{"k-1": true, "k-2": false, "l-1": false, "s-1": false, "nobody": false} {
		if got := s.namedMember(host, project); got != want {
			t.Errorf("%s: namedMember is %v, want %v", host, got, want)
		}
	}
	if grantNamesMachine(&grant, "k-1", "lee") || !grantNamesMachine(&grant, "k-1", "kim") {
		t.Error("a grant names a machine for the wrong person")
	}
}

func TestAGrantNamesOnlyWellFormedDestinations(t *testing.T) {
	t.Parallel()
	s, project, grant := userGrantFixture()
	with := func(destinations ...string) error {
		g := grant
		g.Destinations = destinations
		return s.userConnectorGrantShape(project, &wire.UserConnectorGrantSet{Project: "project", ID: g.ID, Grant: &g})
	}
	for _, ok := range [][]string{nil, {"sentry:acme"}, {"sentry:acme/web", "betterstack:42"}} {
		if err := with(ok...); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{""}, {"sentry:"}, {"sentry:a/b/c"}, {"betterstack:abc"}, {"github:acme"}, slices.Repeat([]string{"sentry:acme"}, userGrantDestinationsMost+1)} {
		if with(bad...) == nil {
			t.Errorf("%v: the grant was taken", bad)
		}
	}
}

// #10308: only a machine of the project owner reads another member's lock, never the owner's own.
func TestOnlyTheOwnersMachineReadsAMembersLock(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	s := p.s
	_, project, _ := userGrantFixture()
	sam, kim := "sam", "kim"
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "s-1", Name: "S", Platform: "macOS arm64", Owner: &sam}))
	must(t, s.records.SaveHost(t.Context(), records.MachineRecord{ID: "k-1", Name: "K", Platform: "macOS arm64", Owner: &kim}))
	must(t, s.records.SavePerson(t.Context(), records.Person{ID: "kim", Name: "Kim"}))
	data, err := json.Marshal(project)
	must(t, err)
	_, err = s.cfg.Store.Put(t.Context(), records.ProjectKey(project.ID), data, store.Always)
	must(t, err)
	read := func(host, person string) error {
		_, err := s.hostMemberLock(t.Context(), host, &wire.UserConnectorMemberMachinesRequest{Project: project.ID, Person: person})
		return err
	}
	if err := read("s-1", "kim"); err != nil {
		t.Errorf("the owner's machine could not read a member's lock: %v", err)
	}
	if read("k-1", "kim") == nil || read("s-1", "sam") == nil || read("s-1", "nobody") == nil {
		t.Error("a machine of a member, the owner's own lock or a stranger's lock was served")
	}
}
