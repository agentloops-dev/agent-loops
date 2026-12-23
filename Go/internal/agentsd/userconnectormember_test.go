package agentsd

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10307: another project member's machine (the rig's daemon, person sam) calls a tool of an
// owner's connector (person ola). It holds only sam's lock, so it trusts the owner's lock only
// by the root fingerprint sam pinned. A relay that swaps the owner's lock, the grant or the
// leader's key is refused.
type memberRig struct {
	r      *userCallRig
	owner  *ecdsa.PrivateKey // the owner's client, which signs grants
	leader *ecdsa.PrivateKey // the leader machine o-1
	lock   wire.Lock
	grant  wire.UserConnectorGrant
}

func ownerLock(t *testing.T, client, leader *ecdsa.PrivateKey) wire.Lock {
	t.Helper()
	var entries []wire.LockEntry
	add := func(body wire.LockBody) {
		body.Person, body.At = "ola", wire.DateOf(time.Now())
		if len(entries) > 0 {
			h := machinelock.HashOf(entries[len(entries)-1])
			body.Previous = h[:]
		}
		e, err := machinelock.Sign(client, body)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	add(wire.LockBody{Kind: wire.LockEntryKindRoot, Key: machinelock.PublicKey(client)})
	add(wire.LockBody{Kind: wire.LockEntryKindAddMachine, Key: machinelock.PublicKey(leader), SealingKey: machinelock.PublicKey(leader), ID: new("o-1")})
	return wire.Lock{Person: "ola", Entries: entries}
}

func newMemberRig(t *testing.T) *memberRig {
	t.Helper()
	r := newUserCallRig(t)
	m := &memberRig{r: r, owner: newLockKey(t), leader: newLockKey(t)}
	m.lock = ownerLock(t, m.owner, m.leader)
	signer, _ := r.d.machineSigner()
	m.grant = wire.UserConnectorGrant{ID: "g9", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "ola", Callers: []string{"ola", "sam"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "o-1", Key: machinelock.PublicKey(m.leader)},
		Members: []wire.UserConnectorMember{{Person: "sam", Machine: "h-1", Key: machinelock.PublicKey(signer), SealingKey: memberOf(t, r.state, "h-1").SealingKey}}}
	if err := userconnector.SignGrant(m.owner, &m.grant); err != nil {
		t.Fatal(err)
	}
	m.serve(func() wire.Lock { return m.lock }, func() wire.UserConnectorGrant { return m.grant })
	return m
}

func (m *memberRig) serve(lock func() wire.Lock, grant func() wire.UserConnectorGrant) {
	m.r.d.SetControlAsk(askControl(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsUserGrants.Name:
			return json.Marshal(wire.UserConnectorGrants{Revision: 1, Grants: []wire.UserConnectorGrant{grant()}, Scope: &m.r.scope,
				Leader: &wire.UserConnectorLease{Machine: "o-1", Generation: 4}})
		case wire.CallProjectsOwnerLock.Name:
			return json.Marshal(lock())
		}
		return nil, context.Canceled
	}))
}

func (m *memberRig) root(t *testing.T) string {
	t.Helper()
	state, err := machinelock.Check(m.lock.Entries)
	if err != nil {
		t.Fatal(err)
	}
	return state.Root.String()
}

// leaderReply is the leader's answer, sealed by key to the member machine.
func (m *memberRig) leaderReply(t *testing.T, key *ecdsa.PrivateKey) func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
	return func(_ context.Context, call *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		if call.Leader != "o-1" || call.Generation != 4 || call.Caller != "h-1" {
			t.Errorf("the call is %+v", call)
		}
		sealed, err := userconnector.SealResult(key, memberOf(t, m.r.state, "h-1").SealingKey, call, &userconnector.Result{Content: json.RawMessage(`"done"`)})
		if err != nil {
			t.Fatal(err)
		}
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}, nil
	}
}

func TestAMemberCallsAnOwnersToolOnlyUnderTheOwnersPinnedLock(t *testing.T) {
	m := newMemberRig(t)
	d, scope := m.r.d, m.r.scope
	call := func(send func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error)) (*UserCallOutcome, error) {
		return d.callUserConnector(t.Context(), scope, "mail", "s1", "send", json.RawMessage(`{}`), send)
	}
	// No lock root pinned for the owner: the relay's lock and grant are nothing.
	if _, err := call(m.leaderReply(t, m.leader)); err == nil {
		t.Fatal("the call went with no pinned owner lock")
	}
	// The refusal is kept with its reason, for Connector Tools (#10345).
	if got := d.pinRefusals(); len(got) != 1 || got[0].Reason != "no-pin" || got[0].Person != "ola" || got[0].Connector != "mail" {
		t.Fatalf("no-pin refusal not kept: %+v", got)
	}
	if err := d.PinOwnerLock("ola", m.root(t)); err != nil {
		t.Fatal(err)
	}
	out, err := call(m.leaderReply(t, m.leader))
	if err != nil || out.Status != wire.UserConnectorStatusOk || out.Result == nil || string(out.Result.Content) != `"done"` {
		t.Fatalf("%+v %v", out, err)
	}
	// A relay that answers with a result signed by a key the owner's lock does not name.
	if out, err := call(m.leaderReply(t, newLockKey(t))); err != nil || out.Result != nil || out.Status != wire.UserConnectorStatusUnknown {
		t.Fatalf("a result of a swapped leader key was taken: %+v %v", out, err)
	}
	// A relay that swaps the owner's whole lock (its own root) is refused by the pinned root.
	fakeClient, fakeLeader := newLockKey(t), newLockKey(t)
	fake := ownerLock(t, fakeClient, fakeLeader)
	forged := m.grant
	forged.Leader.Key = machinelock.PublicKey(fakeLeader)
	if err := userconnector.SignGrant(fakeClient, &forged); err != nil {
		t.Fatal(err)
	}
	m.serve(func() wire.Lock { return fake }, func() wire.UserConnectorGrant { return forged })
	if _, err := call(m.leaderReply(t, fakeLeader)); err == nil {
		t.Fatal("a lock with another root was trusted")
	}
	// A relay that keeps the real lock and swaps the leader's key in the grant breaks its signature.
	swapped := m.grant
	swapped.Leader.Key = machinelock.PublicKey(fakeLeader)
	m.serve(func() wire.Lock { return m.lock }, func() wire.UserConnectorGrant { return swapped })
	if _, err := call(m.leaderReply(t, fakeLeader)); err == nil {
		t.Fatal("a grant with a swapped leader key was trusted")
	}
	// A grant that does not name this machine is not used, whoever signed it.
	other := m.grant
	other.Members = nil
	if err := userconnector.SignGrant(m.owner, &other); err != nil {
		t.Fatal(err)
	}
	m.serve(func() wire.Lock { return m.lock }, func() wire.UserConnectorGrant { return other })
	if _, err := call(m.leaderReply(t, m.leader)); err == nil {
		t.Fatal("a grant that does not name this machine was used")
	}
	// A pin for another root refuses the real lock.
	if err := d.PinOwnerLock("ola", machinelock.HashOf(m.lock.Entries[1]).String()); err != nil {
		t.Fatal(err)
	}
	m.serve(func() wire.Lock { return m.lock }, func() wire.UserConnectorGrant { return m.grant })
	if _, err := call(m.leaderReply(t, m.leader)); err == nil {
		t.Fatal("the lock was trusted against another pinned root")
	}
	// Another root is a wrong pin; the repeats within a minute are one line.
	if got := d.pinRefusals(); len(got) != 2 || got[0].Reason != "wrong-pin" || got[1].Reason != "no-pin" {
		t.Fatalf("wrong-pin refusal not kept: %+v", got)
	}
}

func TestPinRefusalsKeepTheNewest64AndNothingOld(t *testing.T) {
	d := newMemberRig(t).r.d
	old := wire.OwnerLockPinRefusal{At: wire.DateOf(time.Now().Add(-ownerLockRefusalLife - time.Hour)), Person: "ola", Connector: "mail", Reason: "no-pin"}
	b, _ := json.Marshal([]wire.OwnerLockPinRefusal{old})
	if err := os.WriteFile(d.ownerLockRefusalPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := d.pinRefusals(); len(got) != 0 {
		t.Fatalf("an old refusal was returned: %+v", got)
	}
	for i := range ownerLockRefusalMost + 5 {
		d.recordPinRefusal("ola", "mail"+strconv.Itoa(i), errNoOwnerPin)
	}
	got := d.pinRefusals()
	if len(got) != ownerLockRefusalMost || got[0].Connector != "mail68" {
		t.Fatalf("%d kept, newest %q", len(got), got[0].Connector)
	}
}
