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
	if why, _ := userCallRoute(&state, &call, now); why != "" {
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
		if why, reason := userCallRoute(&state, &c, now); why == "" || reason == "" {
			t.Errorf("%s: the call was routed or has no reason to keep", name)
		}
	}
	// A revoked grant is gone from the record: a call that waited for it stops.
	revoked := state
	revoked.UserGrants = nil
	if _, reason := userCallRoute(&revoked, &call, now); reason != wire.UserConnectorRefusalReasonNoGrant {
		t.Errorf("a revoked grant: reason %q", reason)
	}
	// No current leader is recorded as such (#10310).
	if _, reason := userCallRoute(&state, &call, now.Add(time.Hour)); reason != wire.UserConnectorRefusalReasonNoLeader {
		t.Errorf("an ended lease: reason %q", reason)
	}
	if _, reason := userCallRoute(&state, &wire.UserConnectorCall{Scope: call.Scope, Connector: "mail", Grant: grant.ID, Generation: 3, Leader: "h-leader"}, now); reason != wire.UserConnectorRefusalReasonWrongLeader {
		t.Errorf("another generation: reason %q", reason)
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

// #10628: a platform read is routed by the project's lease alone, with no grant.
func TestTheRelayRoutesAPlatformReadByTheLeaseAlone(t *testing.T) {
	t.Parallel()
	s, project, grant := userGrantFixture()
	state := *project.Events
	call := wire.UserConnectorCall{Scope: grant.Scope, Connector: "whatsapp", Request: "r1", Generation: 4, Caller: "h-caller", Leader: "h-leader"}
	now := s.now()
	if why, _ := userLeaseRefusal(&state, &call, now); why != "" {
		t.Fatal(why)
	}
	c := call
	c.Generation = 3
	if _, reason := userLeaseRefusal(&state, &c, now); reason != wire.UserConnectorRefusalReasonWrongLeader {
		t.Errorf("another generation: %q", reason)
	}
	c = call
	c.Leader = "h-other"
	if _, reason := userLeaseRefusal(&state, &c, now); reason != wire.UserConnectorRefusalReasonWrongLeader {
		t.Errorf("another leader: %q", reason)
	}
	if _, reason := userLeaseRefusal(&state, &call, now.Add(time.Hour)); reason != wire.UserConnectorRefusalReasonNoLeader {
		t.Errorf("an ended lease: %q", reason)
	}
}

func TestTheRelayRefusesAPlatformReadThatIsNotSignedForTheReadMethod(t *testing.T) {
	t.Parallel()
	s, _, _ := userGrantFixture()
	relay := wire.PlatformReadRelay{Deliver: wire.LockDelivery{Method: wire.CallProjectsLeaderUserCall.Name, Params: "{}"}}
	if _, err := s.leaderRead(t.Context(), "h-caller", &relay); err == nil {
		t.Fatal("a user connector call was relayed as a read")
	}
	relay.Deliver.Method = wire.CallProjectsLeaderPlatformRead.Name
	relay.Deliver.Params = `{"request":"r1","caller":"h-other"}`
	reply, err := s.leaderRead(t.Context(), "h-caller", &relay)
	if err != nil || reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("a read naming another caller: %+v, %v", reply, err)
	}
}
