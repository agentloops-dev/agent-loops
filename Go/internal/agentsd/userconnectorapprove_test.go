package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestApprovingAGrantSignsWithThisMachinesKeyAndNamesItLeader(t *testing.T) {
	r := newUserCallRig(t)
	set, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send", " send", "read", ""}})
	if err != nil || set.Grant == nil {
		t.Fatalf("%+v %v", set, err)
	}
	g := set.Grant
	if set.Revision != r.grants.Revision || set.ID != g.ID || g.Leader.Machine != "h-1" || g.Revision != "d1" ||
		len(g.Operations) != 2 || len(g.Callers) != 1 || g.Callers[0] != g.Owner || g.Scope != r.scope {
		t.Fatalf("%+v", set)
	}
	if err := userconnector.CheckGrant(r.state, g, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestApprovingAGrantRefusesWhatThisMachineDoesNotRun(t *testing.T) {
	r := newUserCallRig(t)
	r.d.userCalls.revision = func(string) string { return "" }
	if _, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send"}}); err == nil {
		t.Fatal("approved a connector that is not here")
	}
	if _, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail"}); err == nil {
		t.Fatal("approved no tools")
	}
}

func TestApprovingAGrantKeepsItsEndDateAndRefusesOneThatHasPassed(t *testing.T) {
	r := newUserCallRig(t)
	soon := wire.Date(time.Now().Add(48 * time.Hour).Sub(time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)).Seconds())
	set, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send"}, Expires: &soon})
	if err != nil || set.Grant == nil || set.Grant.Expires == nil || *set.Grant.Expires != soon {
		t.Fatalf("%+v %v", set, err)
	}
	if err := userconnector.CheckGrant(r.state, set.Grant, time.Now()); err != nil {
		t.Fatal(err)
	}
	past := wire.Date(1)
	if _, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send"}, Expires: &past}); err == nil {
		t.Fatal("signed a grant that had already ended")
	}
}

// #10308: the owner (the rig's person) approves a machine of another member. The machine reads the
// member's lock, shows each key's fingerprint and names the machine in the grant only when the key
// still has the fingerprint the owner saw.
func memberApprovalRig(t *testing.T, member func() wire.Lock) *userCallRig {
	t.Helper()
	r := newUserCallRig(t)
	r.d.SetControlAsk(askControl(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsUserGrants.Name:
			r.mu.Lock()
			defer r.mu.Unlock()
			return json.Marshal(r.grants)
		case wire.CallProjectsMemberLock.Name:
			return json.Marshal(member())
		}
		return nil, errors.New("not here")
	}))
	return r
}

func TestTheOwnerSeesAMembersMachinesAndNamesOneInTheGrant(t *testing.T) {
	lock := ownerLock(t, newLockKey(t), newLockKey(t)) // a lock of person ola with machine o-1
	r := memberApprovalRig(t, func() wire.Lock { return lock })
	var list wire.UserConnectorMemberMachines
	state, err := r.d.memberLock(t.Context(), &wire.UserConnectorMemberMachinesRequest{Project: "p1", Person: "ola"})
	if err != nil {
		t.Fatal(err)
	}
	m := state.Members(wire.LockEntryKindAddMachine)
	if len(m) != 1 || m[0].ID != "o-1" {
		t.Fatalf("%+v", m)
	}
	list.Machines = append(list.Machines, wire.UserConnectorMemberMachine{ID: m[0].ID, Fingerprint: MachineKeyFingerprint(m[0].Key, m[0].SealingKey)})
	if len(list.Machines[0].Fingerprint) != 32 {
		t.Fatal(list.Machines[0].Fingerprint)
	}
	approve := func(fingerprint, machine string) (wire.UserConnectorGrantSet, error) {
		return r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send"},
			Members: []wire.UserConnectorMemberApprove{{Person: "ola", Machine: machine, Fingerprint: fingerprint}}})
	}
	set, err := approve(list.Machines[0].Fingerprint, "o-1")
	if err != nil || set.Grant == nil {
		t.Fatalf("%+v %v", set, err)
	}
	g := set.Grant
	if len(g.Callers) != 2 || g.Callers[1] != "ola" || len(g.Members) != 1 || g.Members[0].Machine != "o-1" || !bytes.Equal(g.Members[0].Key, m[0].Key) {
		t.Fatalf("%+v", g)
	}
	if err := userconnector.CheckGrant(r.state, g, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := approve("00000000000000000000000000000000", "o-1"); err == nil {
		t.Fatal("approved a key that is not the one the owner saw")
	}
	if _, err := approve(list.Machines[0].Fingerprint, "o-9"); err == nil {
		t.Fatal("approved a machine the member does not have")
	}
}

func TestTheOwnerCannotReadOwnLockAsAMembersOrTakeAnotherPersonsLock(t *testing.T) {
	lock := ownerLock(t, newLockKey(t), newLockKey(t))
	r := memberApprovalRig(t, func() wire.Lock { return lock })
	if _, err := r.d.memberLock(t.Context(), &wire.UserConnectorMemberMachinesRequest{Project: "p1", Person: "sam"}); err == nil {
		t.Fatal("took the owner's own person as a member")
	}
	if _, err := r.d.memberLock(t.Context(), &wire.UserConnectorMemberMachinesRequest{Project: "p1", Person: "kim"}); err == nil {
		t.Fatal("took ola's lock for kim")
	}
}
