package controlplane

import (
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func callApprovalFixture(status string) wire.UserConnectorCallApproval {
	return wire.UserConnectorCallApproval{ID: "r1", Connector: "mail", Caller: "sam", Operation: "send", Status: status}
}

func TestTheLeaderWritesAPendingApprovalThenSpendsOrExpiresIt(t *testing.T) {
	t.Parallel()
	_, project, grant := userGrantFixture()
	state := *project.Events
	state.UserGrants = []wire.UserConnectorGrant{grant}
	put := func(status string) (*wire.UserConnectorCallApproval, bool, error) {
		a := callApprovalFixture(status)
		return changeCallApproval(&state, "sam", &a)
	}
	// Used before it was approved, or approved by the leader, is no change and no approval.
	if _, _, err := put(callApprovalApproved); err == nil {
		t.Fatal("the leader made an approved approval")
	}
	got, change, err := put(callApprovalPending)
	if err != nil || !change || got.Status != callApprovalPending || len(state.UserCallApprovals) != 1 {
		t.Fatalf("%+v %v %v", got, change, err)
	}
	// The leader cannot spend a pending approval. The record answers as it is.
	if got, change, err = put(callApprovalUsed); err != nil || change || got.Status != callApprovalPending {
		t.Fatalf("a pending approval was spent: %+v %v %v", got, change, err)
	}
	// The owner approves (#10285); the leader may then spend it, once.
	state.UserCallApprovals[0].Status = callApprovalApproved
	if got, change, err = put(callApprovalUsed); err != nil || !change || got.Status != callApprovalUsed {
		t.Fatalf("%+v %v %v", got, change, err)
	}
	if got, change, _ = put(callApprovalApproved); change || got.Status != callApprovalUsed {
		t.Fatalf("a used approval changed: %+v", got)
	}
}

func TestACallApprovalNeedsAGrantTheOwnerAndAnotherCallsIDIsRefused(t *testing.T) {
	t.Parallel()
	_, project, grant := userGrantFixture()
	state := *project.Events
	a := callApprovalFixture(callApprovalPending)
	if _, _, err := changeCallApproval(&state, "sam", &a); err == nil {
		t.Fatal("an approval with no grant was recorded")
	}
	state.UserGrants = []wire.UserConnectorGrant{grant}
	for name, change := range map[string]func(*wire.UserConnectorCallApproval){
		"another tool":      func(a *wire.UserConnectorCallApproval) { a.Operation = "delete" },
		"another connector": func(a *wire.UserConnectorCallApproval) { a.Connector = "chat" },
		"another caller":    func(a *wire.UserConnectorCallApproval) { a.Caller = "kim" },
	} {
		b := callApprovalFixture(callApprovalPending)
		change(&b)
		if _, _, err := changeCallApproval(&state, "sam", &b); err == nil {
			t.Errorf("%s: recorded", name)
		}
	}
	if _, _, err := changeCallApproval(&state, "sam", &a); err != nil {
		t.Fatal(err)
	}
	other := a
	other.Operation = "delete"
	if _, _, err := changeCallApproval(&state, "sam", &other); err == nil {
		t.Fatal("an ID was reused for another call")
	}
	if userCallApprovalShape(&wire.UserConnectorCallApproval{ID: "r\n", Connector: "m", Caller: "c", Operation: "o"}) ||
		userCallApprovalShape(&wire.UserConnectorCallApproval{ID: strings.Repeat("x", 300), Connector: "m", Caller: "c", Operation: "o"}) {
		t.Fatal("a malformed approval has a shape")
	}
}

func TestTheOwnerDecidesAPendingApprovalOnceAndOnlyThatOne(t *testing.T) {
	t.Parallel()
	_, project, grant := userGrantFixture()
	state := *project.Events
	state.UserGrants = []wire.UserConnectorGrant{grant}
	a := callApprovalFixture(callApprovalPending)
	if _, _, err := changeCallApproval(&state, "sam", &a); err != nil {
		t.Fatal(err)
	}
	decide := func(id, decision string) error {
		return decideCallApproval(&state, &wire.UserConnectorCallDecision{Project: "project", ID: id, Decision: decision}, time.Now())
	}
	if err := decide("other", callApprovalApproved); err == nil {
		t.Fatal("an unknown call was decided")
	}
	if err := decide("r1", callApprovalDenied); err != nil || state.UserCallApprovals[0].Status != callApprovalDenied || state.UserCallApprovals[0].Decided == nil {
		t.Fatalf("%+v %v", state.UserCallApprovals, err)
	}
	// A decided approval is final: it cannot be turned into an approval afterwards.
	if err := decide("r1", callApprovalApproved); err == nil || state.UserCallApprovals[0].Status != callApprovalDenied {
		t.Fatalf("a denied approval was changed: %+v %v", state.UserCallApprovals, err)
	}
	// The leader's own writes cannot approve: a new approval is pending and the leader cannot decide.
	b := callApprovalFixture(callApprovalApproved)
	b.ID = "r2"
	if _, _, err := changeCallApproval(&state, "sam", &b); err == nil {
		t.Fatal("the leader approved its own call")
	}
}
