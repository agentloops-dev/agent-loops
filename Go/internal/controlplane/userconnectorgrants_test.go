package controlplane

import (
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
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
