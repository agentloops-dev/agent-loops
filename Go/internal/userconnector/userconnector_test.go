package userconnector

import (
	"bytes"
	"crypto/ecdsa"
	"errors"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type fixture struct {
	state          *machinelock.State
	owner, caller  *ecdsa.PrivateKey
	leader, other  *ecdsa.PrivateKey
	grant          wire.UserConnectorGrant
	call           wire.UserConnectorCall
	body           Body
	now            time.Time
	leaderMachine  string
	callerMachine  string
	revision, tool string
}

func raw(k *ecdsa.PrivateKey) []byte { b, _ := k.Bytes(); return b }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key := func() *ecdsa.PrivateKey {
		k, err := machinelock.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	f := &fixture{owner: key(), caller: key(), leader: key(), other: key(), now: time.Now(),
		leaderMachine: "h-leader", callerMachine: "h-caller", revision: "digest-1", tool: "send"}
	entries := []wire.LockEntry{}
	sign := func(body wire.LockBody) {
		if len(entries) > 0 {
			h := machinelock.HashOf(entries[len(entries)-1])
			body.Previous = h[:]
		}
		body.Person, body.At = "sam", wire.DateOf(time.Now())
		e, err := machinelock.Sign(f.owner, body)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	sign(wire.LockBody{Kind: wire.LockEntryKindRoot, Key: machinelock.PublicKey(f.owner)})
	for id, k := range map[string]*ecdsa.PrivateKey{f.callerMachine: f.caller, f.leaderMachine: f.leader, "h-other": f.other} {
		sign(wire.LockBody{Kind: wire.LockEntryKindAddMachine, Key: machinelock.PublicKey(k), SealingKey: machinelock.PublicKey(k), ID: new(id)})
	}
	state, err := machinelock.Check(entries)
	if err != nil {
		t.Fatal(err)
	}
	f.state = state
	scope := wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "p1"}
	f.grant = wire.UserConnectorGrant{ID: "g1", Scope: scope, Connector: "mail", Revision: f.revision, Owner: "sam",
		Callers: []string{"sam"}, Operations: []string{f.tool},
		Leader: wire.UserConnectorLeader{Machine: f.leaderMachine, Key: machinelock.PublicKey(f.leader)}}
	if err := SignGrant(f.owner, &f.grant); err != nil {
		t.Fatal(err)
	}
	f.call = wire.UserConnectorCall{Scope: scope, Connector: "mail", Grant: "g1", Request: "r1", Generation: 7,
		Caller: f.callerMachine, Leader: f.leaderMachine}
	f.body = Body{Tool: f.tool, Arguments: []byte(`{"to":"x"}`), Person: "sam", Kind: SessionKind, Session: "s1", At: f.now.Unix()}
	return f
}

func (f *fixture) check() *LeaderCheck {
	return &LeaderCheck{State: f.state, Grants: []wire.UserConnectorGrant{f.grant}, Machine: f.leaderMachine,
		Key: machinelock.PublicKey(f.leader), Caller: machinelock.PublicKey(f.caller), Generation: 7, Now: f.now}
}

func TestACallOpensAtTheLeaderAndItsResultAtTheCaller(t *testing.T) {
	f := newFixture(t)
	if err := SealCall(f.caller, machinelock.PublicKey(f.leader), &f.call, &f.body); err != nil {
		t.Fatal(err)
	}
	body, _, err := OpenCall(f.state, raw(f.leader), &f.call)
	if err != nil || body.Tool != f.tool || string(body.Arguments) != `{"to":"x"}` {
		t.Fatalf("%+v %v", body, err)
	}
	if _, err := f.check().Admit(&f.call, body, f.revision); err != nil {
		t.Fatal(err)
	}
	sealed, err := SealResult(f.leader, machinelock.PublicKey(f.caller), &f.call, &Result{Content: []byte(`"sent"`)})
	if err != nil {
		t.Fatal(err)
	}
	reply := wire.UserConnectorReply{Request: "r1", Status: wire.UserConnectorStatusOk, Sealed: &sealed}
	got, err := OpenResult(f.state, raw(f.caller), &f.call, &f.grant, &reply)
	if err != nil || string(got.Content) != `"sent"` {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestARelayCannotChangeARoutingMemberOrOpenACall(t *testing.T) {
	f := newFixture(t)
	if err := SealCall(f.caller, machinelock.PublicKey(f.leader), &f.call, &f.body); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(c *wire.UserConnectorCall){
		"request":    func(c *wire.UserConnectorCall) { c.Request = "r2" },
		"generation": func(c *wire.UserConnectorCall) { c.Generation = 8 },
		"project":    func(c *wire.UserConnectorCall) { c.Scope.ProjectId = "p2" },
		"connector":  func(c *wire.UserConnectorCall) { c.Connector = "other" },
		"grant":      func(c *wire.UserConnectorCall) { c.Grant = "g2" },
		"caller":     func(c *wire.UserConnectorCall) { c.Caller = "h-other" },
	} {
		moved := f.call
		change(&moved)
		if _, _, err := OpenCall(f.state, raw(f.leader), &moved); err == nil {
			t.Fatalf("a changed %s opened", name)
		}
	}
	if _, _, err := OpenCall(f.state, raw(f.other), &f.call); err == nil {
		t.Fatal("another machine opened the call")
	}
}

func TestACallNoMachineOfTheLockSignedIsRefused(t *testing.T) {
	f := newFixture(t)
	stranger, _ := machinelock.NewKey()
	if err := SealCall(stranger, machinelock.PublicKey(f.leader), &f.call, &f.body); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenCall(f.state, raw(f.leader), &f.call); err == nil {
		t.Fatal("a call from a stranger opened")
	}
	// A machine of the lock cannot sign for another calling machine.
	if err := SealCall(f.other, machinelock.PublicKey(f.leader), &f.call, &f.body); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenCall(f.state, raw(f.leader), &f.call); err == nil {
		t.Fatal("h-other signed as h-caller")
	}
}

func TestTheLeaderRefusesWhatNoCurrentGrantCovers(t *testing.T) {
	f := newFixture(t)
	admit := func(mutate func(*LeaderCheck, *wire.UserConnectorCall, *Body), revision string) error {
		check, call, body := f.check(), f.call, f.body
		mutate(check, &call, &body)
		_, err := check.Admit(&call, &body, revision)
		return err
	}
	none := func(*LeaderCheck, *wire.UserConnectorCall, *Body) {}
	if err := admit(none, f.revision); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mutate   func(*LeaderCheck, *wire.UserConnectorCall, *Body)
		revision string
		want     error
	}{
		"old generation":  {func(c *LeaderCheck, _ *wire.UserConnectorCall, _ *Body) { c.Generation = 8 }, f.revision, ErrGeneration},
		"another leader":  {func(c *LeaderCheck, _ *wire.UserConnectorCall, _ *Body) { c.Machine = "h-other" }, f.revision, ErrGeneration},
		"a workflow":      {func(_ *LeaderCheck, _ *wire.UserConnectorCall, b *Body) { b.Kind = "workflow" }, f.revision, ErrNotSession},
		"a stale call":    {func(_ *LeaderCheck, _ *wire.UserConnectorCall, b *Body) { b.At = f.now.Add(-time.Hour).Unix() }, f.revision, ErrExpired},
		"another tool":    {func(_ *LeaderCheck, _ *wire.UserConnectorCall, b *Body) { b.Tool = "delete" }, f.revision, ErrGrant},
		"another person":  {func(_ *LeaderCheck, _ *wire.UserConnectorCall, b *Body) { b.Person = "kim" }, f.revision, ErrGrant},
		"another project": {func(_ *LeaderCheck, c *wire.UserConnectorCall, _ *Body) { c.Scope.ProjectId = "p2" }, f.revision, ErrGrant},
		"changed entry":   {none, "digest-2", ErrGrant},
		"revoked":         {func(c *LeaderCheck, _ *wire.UserConnectorCall, _ *Body) { c.Grants = nil }, f.revision, ErrGrant},
		"another grant":   {func(_ *LeaderCheck, c *wire.UserConnectorCall, _ *Body) { c.Grant = "g2" }, f.revision, ErrGrant},
		"another key": {func(c *LeaderCheck, _ *wire.UserConnectorCall, _ *Body) {
			c.Key = machinelock.PublicKey(f.other)
		}, f.revision, ErrGrant},
		"expired": {func(c *LeaderCheck, _ *wire.UserConnectorCall, _ *Body) {
			past := wire.DateOf(f.now.Add(-time.Minute))
			g := c.Grants[0]
			g.Expires = &past
			_ = SignGrant(f.owner, &g)
			c.Grants = []wire.UserConnectorGrant{g}
		}, f.revision, ErrGrant},
	}
	for name, c := range cases {
		if err := admit(c.mutate, c.revision); err == nil || !isErr(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func isErr(err, want error) bool { return errors.Is(err, want) }

func TestAGrantTheOwnersLockDidNotSignOrThatWasChangedIsRefused(t *testing.T) {
	f := newFixture(t)
	if err := CheckGrant(f.state, &f.grant, f.now); err != nil {
		t.Fatal(err)
	}
	moved := f.grant
	moved.Operations = []string{f.tool, "delete"}
	if CheckGrant(f.state, &moved, f.now) == nil {
		t.Fatal("a grant with an added tool checked")
	}
	moved = f.grant
	moved.Leader.Key = machinelock.PublicKey(f.other)
	if CheckGrant(f.state, &moved, f.now) == nil {
		t.Fatal("a grant with another leader key checked")
	}
	stranger, _ := machinelock.NewKey()
	forged := f.grant
	if err := SignGrant(stranger, &forged); err != nil {
		t.Fatal(err)
	}
	if CheckGrant(f.state, &forged, f.now) == nil {
		t.Fatal("a grant a stranger signed checked")
	}
}

func TestAResultFromAnotherKeyThanTheGrantsLeaderIsRefused(t *testing.T) {
	f := newFixture(t)
	sealed, err := SealResult(f.other, machinelock.PublicKey(f.caller), &f.call, &Result{Content: []byte(`"made up"`)})
	if err != nil {
		t.Fatal(err)
	}
	reply := wire.UserConnectorReply{Request: "r1", Status: wire.UserConnectorStatusOk, Sealed: &sealed}
	if _, err := OpenResult(f.state, raw(f.caller), &f.call, &f.grant, &reply); err == nil {
		t.Fatal("a result from h-other was taken")
	}
	other := f.call
	other.Request = "r2"
	if _, err := OpenResult(f.state, raw(f.caller), &other, &f.grant, &reply); err == nil {
		t.Fatal("a result for another call was taken")
	}
}

func TestACallIDIsTakenOnceAndNoneBeforeTheStart(t *testing.T) {
	now := time.Now()
	s := Seen{Since: now, Most: 2}
	if !s.Take("a", now) || s.Take("a", now) {
		t.Fatal("an ID was taken twice")
	}
	if s.Take("b", now.Add(-time.Second)) {
		t.Fatal("a call from before the start was taken")
	}
	s.Take("c", now)
	s.Take("d", now)
	if len(s.ids) != 2 {
		t.Fatalf("held %d IDs", len(s.ids))
	}
}

func TestAnUnfinishedCallIsUnknownNotUnavailable(t *testing.T) {
	if Outcome(true, errTimeout{}) != wire.UserConnectorStatusUnknown || Outcome(false, errTimeout{}) != wire.UserConnectorStatusUnavailable ||
		Outcome(true, nil) != wire.UserConnectorStatusOk {
		t.Fatal("wrong outcome")
	}
}

type errTimeout struct{}

func (errTimeout) Error() string { return "timeout" }

// memberFixture is the fixture with a second person, kim, whose machine is in no lock of sam's.
// The owner's grant names it.
func memberFixture(t *testing.T) (f *fixture, kim *ecdsa.PrivateKey) {
	t.Helper()
	f = newFixture(t)
	kim, err := machinelock.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	f.grant.Callers = []string{"sam", "kim"}
	f.grant.Members = []wire.UserConnectorMember{{Person: "kim", Machine: "k-1", Key: machinelock.PublicKey(kim), SealingKey: machinelock.PublicKey(kim)}}
	if err := SignGrant(f.owner, &f.grant); err != nil {
		t.Fatal(err)
	}
	f.call.Caller = "k-1"
	f.body.Person = "kim"
	return f, kim
}

func TestAnotherMembersCallOpensWhenTheOwnersGrantNamesItsMachine(t *testing.T) {
	f, kim := memberFixture(t)
	if err := SealCall(kim, machinelock.PublicKey(f.leader), &f.call, &f.body); err != nil {
		t.Fatal(err)
	}
	body, key, err := OpenCallFrom(f.state, raw(f.leader), &f.call, f.grant.Members)
	if err != nil {
		t.Fatal(err)
	}
	check := f.check()
	check.Caller = key
	if _, err := check.Admit(&f.call, body, f.revision); err != nil {
		t.Fatal(err)
	}
	if got := CallerSealingKey(f.state, &f.grant, &f.call, key); !bytes.Equal(got, machinelock.PublicKey(kim)) {
		t.Fatal("the result does not go to the machine the grant names")
	}
	// A grant that names no machine opens nothing.
	if _, _, err := OpenCall(f.state, raw(f.leader), &f.call); err == nil {
		t.Fatal("a machine no grant names opened")
	}
}

func TestAMemberCannotCallAsAnotherPersonOrFromAnotherMachine(t *testing.T) {
	f, kim := memberFixture(t)
	check := func(call wire.UserConnectorCall, body Body, key *ecdsa.PrivateKey) error {
		if err := SealCall(key, machinelock.PublicKey(f.leader), &call, &body); err != nil {
			t.Fatal(err)
		}
		got, k, err := OpenCallFrom(f.state, raw(f.leader), &call, f.grant.Members)
		if err != nil {
			return err
		}
		c := f.check()
		c.Caller = k
		_, err = c.Admit(&call, got, f.revision)
		return err
	}
	// Kim's machine says it is the owner's session.
	as := f.body
	as.Person = "sam"
	if err := check(f.call, as, kim); !errors.Is(err, ErrForged) {
		t.Fatalf("kim's machine spoke as sam: %v", err)
	}
	// A person the grant does not list.
	other := f.body
	other.Person = "lee"
	if err := check(f.call, other, kim); !errors.Is(err, ErrGrant) {
		t.Fatalf("lee: %v", err)
	}
	// A tool the grant does not allow.
	tool := f.body
	tool.Tool = "delete"
	if err := check(f.call, tool, kim); !errors.Is(err, ErrGrant) {
		t.Fatalf("tool: %v", err)
	}
	// A key the relay names for kim's machine, that the grant does not.
	stranger, _ := machinelock.NewKey()
	if err := check(f.call, f.body, stranger); err == nil {
		t.Fatal("a key the grant does not name signed a call")
	}
	// The grant's person, on a machine of the grant that names another person.
	f.grant.Members[0].Person = "lee"
	f.grant.Callers = []string{"sam", "kim", "lee"}
	if err := SignGrant(f.owner, &f.grant); err != nil {
		t.Fatal(err)
	}
	if err := check(f.call, f.body, kim); !errors.Is(err, ErrGrant) {
		t.Fatalf("a machine of lee's called as kim: %v", err)
	}
	// A grant the owner did not sign names no one.
	f.grant.Members[0].Person = "kim"
	if err := check(f.call, f.body, kim); !errors.Is(err, ErrGrant) {
		t.Fatalf("a changed grant: %v", err)
	}
}
