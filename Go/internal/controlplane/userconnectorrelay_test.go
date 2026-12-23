package controlplane

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestTheRelayRoutesACallOnlyToTheCurrentLeaderWithALiveGrant(t *testing.T) {
	t.Parallel()
	s, project, grant := userGrantFixture()
	state := *project.Events
	state.UserGrants = append(state.UserGrants, grant)
	call := wire.UserConnectorCall{Scope: grant.Scope, Connector: "mail", Grant: grant.ID, Request: "r1", Generation: 4, Caller: "h-caller", Leader: "h-leader"}
	now := s.now()
	if why := userCallRoute(&state, &call, now); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*wire.UserConnectorCall){
		"another generation": func(c *wire.UserConnectorCall) { c.Generation = 3 },
		"another leader":     func(c *wire.UserConnectorCall) { c.Leader = "h-other" },
		"another grant":      func(c *wire.UserConnectorCall) { c.Grant = "nope" },
		"another connector":  func(c *wire.UserConnectorCall) { c.Connector = "slack" },
		"another project":    func(c *wire.UserConnectorCall) { c.Scope.ProjectId = "other" },
	} {
		c := call
		change(&c)
		if userCallRoute(&state, &c, now) == "" {
			t.Errorf("%s: the call was routed", name)
		}
	}
	// A revoked grant is gone from the record: a call that waited for it stops.
	revoked := state
	revoked.UserGrants = nil
	if userCallRoute(&revoked, &call, now) == "" {
		t.Error("a revoked grant routed a call")
	}
	if userCallRoute(&state, &call, now.Add(time.Hour)) == "" {
		t.Error("an ended lease routed a call")
	}
}

func TestTheRelayRefusesACallThatIsNotSignedForTheLeaderMethod(t *testing.T) {
	t.Parallel()
	s, _, _ := userGrantFixture()
	relay := wire.UserConnectorRelay{Deliver: wire.LockDelivery{Method: "agents/start", Params: "{}"}}
	if _, err := s.leaderCall(t.Context(), "h-caller", &relay); err == nil {
		t.Fatal("another method was relayed")
	}
	relay.Deliver.Method = wire.CallProjectsLeaderUserCall.Name
	relay.Deliver.Params = "not json"
	if _, err := s.leaderCall(t.Context(), "h-caller", &relay); err == nil {
		t.Fatal("an unreadable call was relayed")
	}
	relay.Deliver.Params = `{"request":"r1","caller":"h-other"}`
	reply, err := s.leaderCall(t.Context(), "h-caller", &relay)
	if err != nil || reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("a call naming another caller: %+v, %v", reply, err)
	}
}
