package agentsd

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10232: the leader (h-1) runs a sealed call of the owner's session on h-2 only under a current
// grant, and the result goes back sealed to the caller.
type userCallRig struct {
	d      *Daemon
	phone  *ecdsa.PrivateKey
	peer   *ecdsa.PrivateKey
	state  *machinelock.State
	mu     sync.Mutex
	grants wire.UserConnectorGrants
	ran    atomic.Int32
	scope  wire.ProjectDeliveryScope
}

func newUserCallRig(t *testing.T) *userCallRig {
	t.Helper()
	d, phone, peer, state := lockedMachine(t)
	t.Cleanup(d.Shutdown)
	r := &userCallRig{d: d, phone: phone, peer: peer, state: state, scope: wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "p1"}}
	signer, err := d.machineSigner()
	if err != nil {
		t.Fatal(err)
	}
	grant := wire.UserConnectorGrant{ID: "g1", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "h-1", Key: machinelock.PublicKey(signer)}}
	if err := userconnector.SignGrant(phone, &grant); err != nil {
		t.Fatal(err)
	}
	r.grants = wire.UserConnectorGrants{Revision: 1, Grants: []wire.UserConnectorGrant{grant}, Scope: &r.scope,
		Leader: &wire.UserConnectorLease{Machine: "h-1", Generation: 7}}
	d.SetControlAsk(askControl(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method != wire.CallProjectsUserGrants.Name {
			return nil, errors.New("not here")
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return json.Marshal(r.grants)
	}))
	d.userCalls.revision = func(string) string { return "d1" }
	d.userCalls.level = func(string, string) wire.ConnectorToolLevel { return wire.ConnectorToolLevelAllow }
	d.userCalls.run = func(_ context.Context, _, tool string, _ json.RawMessage) (json.RawMessage, bool, error) {
		r.ran.Add(1)
		return json.RawMessage(`{"content":[{"type":"text","text":"sent via ` + tool + `"}]}`), true, nil
	}
	return r
}

func (r *userCallRig) call(t *testing.T, request string, mutate func(*wire.UserConnectorCall, *userconnector.Body)) (wire.UserConnectorCall, wire.UserConnectorReply) {
	t.Helper()
	call := wire.UserConnectorCall{Scope: r.scope, Connector: "mail", Grant: "g1", Request: request, Generation: 7, Caller: "h-2", Leader: "h-1"}
	body := userconnector.Body{Tool: "send", Arguments: json.RawMessage(`{"to":"x"}`), Person: "sam", Kind: userconnector.SessionKind, Session: "s1", At: time.Now().Unix()}
	if mutate != nil {
		mutate(&call, &body)
	}
	leader := memberOf(t, r.state, "h-1")
	if err := userconnector.SealCall(r.peer, leader.SealingKey, &call, &body); err != nil {
		t.Fatal(err)
	}
	reply := r.d.leaderUserCall(t.Context(), &call)
	return call, reply
}

func TestTheLeaderRunsAnOwnersCallAndSealsTheResultToTheCaller(t *testing.T) {
	r := newUserCallRig(t)
	call, reply := r.call(t, "r1", nil)
	if reply.Status != wire.UserConnectorStatusOk || reply.Sealed == nil || r.ran.Load() != 1 {
		t.Fatalf("%+v, ran %d", reply, r.ran.Load())
	}
	grant := r.grants.Grants[0]
	result, err := userconnector.OpenResult(r.state, rawKey(r.peer), &call, &grant, &reply)
	if err != nil || string(result.Content) == "" {
		t.Fatalf("%+v %v", result, err)
	}
	// The same call ID is taken once.
	if _, again := r.call(t, "r1", nil); again.Status != wire.UserConnectorStatusUnavailable || r.ran.Load() != 1 {
		t.Fatalf("a repeated call ID ran: %+v", again)
	}
}

func TestTheLeaderRunsNothingNoCurrentGrantCovers(t *testing.T) {
	r := newUserCallRig(t)
	cases := map[string]func(*wire.UserConnectorCall, *userconnector.Body){
		"another tool":      func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Tool = "delete" },
		"a workflow":        func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Kind = "workflow" },
		"another person":    func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Person = "kim" },
		"an old generation": func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Generation = 6 },
		"another project":   func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Scope.ProjectId = "p2" },
		"another connector": func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Connector = "chat" },
		"a stale call":      func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.At = time.Now().Add(-time.Hour).Unix() },
		"another leader":    func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Leader = "h-2" },
	}
	n := 0
	for name, mutate := range cases {
		n++
		if _, reply := r.call(t, "x"+strconv.Itoa(n), mutate); reply.Status != wire.UserConnectorStatusUnavailable {
			t.Errorf("%s: %+v", name, reply)
		}
	}
	// A replacement leader: the control plane names another machine, or the grant names another key.
	r.mu.Lock()
	r.grants.Leader.Machine = "h-2"
	r.mu.Unlock()
	if _, reply := r.call(t, "moved", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("a leader that is not this machine ran: %+v", reply)
	}
	r.mu.Lock()
	r.grants.Leader.Machine = "h-1"
	r.grants.Grants[0].Leader.Key = machinelock.PublicKey(r.peer)
	r.mu.Unlock()
	if _, reply := r.call(t, "rekeyed", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("a grant for another leader key ran: %+v", reply)
	}
	if r.ran.Load() != 0 {
		t.Fatalf("%d refused calls ran", r.ran.Load())
	}
}

func TestARevokedGrantStopsAQueuedCall(t *testing.T) {
	r := newUserCallRig(t)
	hold := make(chan struct{})
	started := make(chan struct{}, userCallRunning)
	r.d.userCalls.run = func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, bool, error) {
		r.ran.Add(1)
		started <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return json.RawMessage(`{}`), true, nil
	}
	var wg sync.WaitGroup
	for i := range userCallRunning {
		wg.Go(func() { r.call(t, "run"+strconv.Itoa(i), nil) })
	}
	for range userCallRunning {
		<-started
	}
	queued := make(chan wire.UserConnectorReply, 1)
	go func() { _, reply := r.call(t, "queued", nil); queued <- reply }()
	// The call waits for a place; the owner revokes; a place is given up.
	waitFor(t, "the call to wait for a place", func() bool {
		r.d.userCalls.mu.Lock()
		defer r.d.userCalls.mu.Unlock()
		return r.d.userCalls.waiting == 1
	})
	r.mu.Lock()
	r.grants.Grants, r.grants.Revision = nil, 2
	r.mu.Unlock()
	close(hold)
	if reply := <-queued; reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("a call queued over a revocation ran: %+v", reply)
	}
	wg.Wait()
	if int(r.ran.Load()) != userCallRunning {
		t.Fatalf("%d calls ran, want %d", r.ran.Load(), userCallRunning)
	}
}

func TestAWriteThatStartedAndTimedOutIsUnknownNotUnavailable(t *testing.T) {
	r := newUserCallRig(t)
	r.d.userCalls.run = func(context.Context, string, string, json.RawMessage) (json.RawMessage, bool, error) {
		return nil, true, errors.New("mail did not answer in time")
	}
	_, reply := r.call(t, "slow", nil)
	if reply.Status != wire.UserConnectorStatusUnknown || reply.Sealed != nil {
		t.Fatalf("%+v", reply)
	}
	r.d.userCalls.run = func(context.Context, string, string, json.RawMessage) (json.RawMessage, bool, error) {
		return nil, false, errors.New("mail is not set up")
	}
	if _, reply := r.call(t, "never", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("%+v", reply)
	}
}

// The calling side: h-2 calls through a relay that plays the leader h-1.
func TestTheCallerChecksTheGrantTheLeaderAndTheResult(t *testing.T) {
	r := newUserCallRig(t)
	d := r.d // the daemon is h-1; it plays the caller here with h-2 the approved leader.
	peerKey := machinelock.PublicKey(r.peer)
	grant := wire.UserConnectorGrant{ID: "g2", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "h-2", Key: peerKey}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.grants.Grants = []wire.UserConnectorGrant{grant}
	r.grants.Leader = &wire.UserConnectorLease{Machine: "h-2", Generation: 3}
	r.mu.Unlock()
	leader := func(_ context.Context, call *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		body, _, err := userconnector.OpenCall(r.state, rawKey(r.peer), call)
		if err != nil || body.Tool != "send" || call.Generation != 3 || call.Leader != "h-2" {
			t.Errorf("the leader got %+v, %v", call, err)
		}
		caller := memberOf(t, r.state, call.Caller)
		sealed, err := userconnector.SealResult(r.peer, caller.SealingKey, call, &userconnector.Result{Content: json.RawMessage(`"done"`)})
		if err != nil {
			t.Fatal(err)
		}
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}, nil
	}
	out, err := d.callUserConnector(t.Context(), r.scope, "mail", "s1", "send", json.RawMessage(`{}`), leader)
	if err != nil || out.Status != wire.UserConnectorStatusOk || string(out.Result.Content) != `"done"` {
		t.Fatalf("%+v %v", out, err)
	}
	// A relay that answers with a result of its own, signed by no approved leader.
	forged := func(_ context.Context, call *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		stranger, _ := machinelock.NewKey()
		sealed, _ := userconnector.SealResult(stranger, memberOf(t, r.state, call.Caller).SealingKey, call, &userconnector.Result{Content: json.RawMessage(`"made up"`)})
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}, nil
	}
	if out, err := d.callUserConnector(t.Context(), r.scope, "mail", "s1", "send", nil, forged); err != nil || out.Result != nil || out.Status != wire.UserConnectorStatusUnknown {
		t.Fatalf("a made-up result was taken: %+v %v", out, err)
	}
	// No answer: the outcome is unknown, never a retry.
	silent := func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		return wire.UserConnectorReply{}, context.DeadlineExceeded
	}
	if out, err := d.callUserConnector(t.Context(), r.scope, "mail", "s1", "send", nil, silent); err != nil || out.Status != wire.UserConnectorStatusUnknown || out.Request == "" {
		t.Fatalf("%+v %v", out, err)
	}
	// A grant that names a leader key the lock does not bear out, a tool it does not list, or no leader.
	for name, change := range map[string]func(){
		"a key the lock does not name": func() { r.grants.Grants[0].Leader.Key = machinelock.PublicKey(r.phone) },
		"another leader machine":       func() { r.grants.Leader.Machine = "h-1" },
		"no leader":                    func() { r.grants.Leader = nil },
	} {
		r.mu.Lock()
		saved, savedLeader := r.grants.Grants[0], r.grants.Leader
		change()
		r.mu.Unlock()
		if _, err := d.callUserConnector(t.Context(), r.scope, "mail", "s1", "send", nil, leader); err == nil {
			t.Errorf("%s: the call went", name)
		}
		r.mu.Lock()
		r.grants.Grants[0], r.grants.Leader = saved, savedLeader
		r.mu.Unlock()
	}
	if _, err := d.callUserConnector(t.Context(), r.scope, "mail", "s1", "delete", nil, leader); err == nil {
		t.Error("a tool the grant does not list went")
	}
}

func TestTheLeaderRecordsWhyItRefusedACall(t *testing.T) {
	r := newUserCallRig(t)
	var mu sync.Mutex
	var got []wire.UserConnectorRefusalSet
	r.d.userCalls.record = func(_ context.Context, set *wire.UserConnectorRefusalSet) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, *set)
		return nil
	}
	r.call(t, "a", func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Tool = "delete" })
	r.call(t, "b", func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Generation = 6 })
	r.call(t, "c", func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Grant = "nope" })
	r.mu.Lock()
	past := wire.DateOf(time.Now().Add(-time.Hour))
	r.grants.Grants[0].Expires = &past
	r.mu.Unlock()
	r.call(t, "d", nil)
	r.mu.Lock()
	r.grants.Leader.Machine = "h-2"
	r.mu.Unlock()
	r.call(t, "e", nil)
	want := []wire.UserConnectorRefusalReason{wire.UserConnectorRefusalReasonNotAllowed, wire.UserConnectorRefusalReasonWrongLeader,
		wire.UserConnectorRefusalReasonNoGrant, wire.UserConnectorRefusalReasonEnded, wire.UserConnectorRefusalReasonWrongLeader}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(want) {
		t.Fatalf("%d refusals recorded, want %d: %+v", len(got), len(want), got)
	}
	for i, reason := range want {
		if got[i].Reason != reason || got[i].Project != "p1" || got[i].Connector != "mail" {
			t.Errorf("refusal %d: %+v, want %s", i, got[i], reason)
		}
	}
	if r.ran.Load() != 0 {
		t.Fatalf("%d refused calls ran", r.ran.Load())
	}
}

// #10246: the relay carries the call signed for the leader and nothing in the clear.
func TestTheCallGoesToTheControlPlaneSignedForTheLeaderAndSealed(t *testing.T) {
	flaky.UnderLoad(t, "#10332")
	r := newUserCallRig(t)
	d := r.d
	capabilities := func() []string { return []string{wire.CapProjectsUserConnectorCalls1} }
	d.SetControlCapabilities(capabilities)
	var seen wire.UserConnectorRelay
	answer := func(call *wire.UserConnectorCall) json.RawMessage {
		b, _ := json.Marshal(wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk})
		return b
	}
	var sent *wire.UserConnectorCall
	d.SetControlAsk(askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != wire.CallProjectsLeaderCall.Name {
			return nil, errors.New("not here")
		}
		seen = params.(wire.UserConnectorRelay)
		return answer(sent), nil
	}))
	call := wire.UserConnectorCall{Scope: r.scope, Connector: "mail", Grant: "g1", Request: "r9", Generation: 7, Caller: "h-2", Leader: "h-1"}
	body := userconnector.Body{Tool: "send", Arguments: json.RawMessage(`{"to":"secret-address"}`), Person: "sam", Kind: userconnector.SessionKind, Session: "s1", At: time.Now().Unix()}
	if err := userconnector.SealCall(r.peer, memberOf(t, r.state, "h-1").SealingKey, &call, &body); err != nil {
		t.Fatal(err)
	}
	sent = &call
	reply, err := d.relayUserCall(t.Context(), &call)
	if err != nil || reply.Status != wire.UserConnectorStatusOk {
		t.Fatalf("%+v, %v", reply, err)
	}
	if seen.Deliver.Method != wire.CallProjectsLeaderUserCall.Name || strings.Contains(seen.Deliver.Params, "secret-address") {
		t.Fatalf("the relay got %+v", seen.Deliver)
	}
	var routed wire.UserConnectorCall
	if err := json.Unmarshal([]byte(seen.Deliver.Params), &routed); err != nil || routed.Request != "r9" || routed.Leader != "h-1" {
		t.Fatalf("%+v, %v", routed, err)
	}
	// The control plane's refusal means nothing started; no answer means unknown, and no retry.
	d.SetControlAsk(askControl(func(context.Context, string, any) (json.RawMessage, error) {
		return nil, &controllink.AskError{Code: -32045, Message: "The owner has no grant for this call."}
	}))
	if reply, err := d.relayUserCall(t.Context(), &call); err != nil || reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("a refusal: %+v, %v", reply, err)
	}
	var tries atomic.Int32
	d.SetControlAsk(askControl(func(context.Context, string, any) (json.RawMessage, error) {
		tries.Add(1)
		return nil, context.DeadlineExceeded
	}))
	if _, err := d.relayUserCall(t.Context(), &call); err == nil || tries.Load() != 1 {
		t.Fatalf("a timeout was not an error, or was retried: %v, %d", err, tries.Load())
	}
	// A control plane that cannot relay is not asked.
	d.SetControlCapabilities(func() []string { return nil })
	if reply, _ := d.relayUserCall(t.Context(), &call); reply.Status != wire.UserConnectorStatusUnavailable || tries.Load() != 1 {
		t.Fatalf("%+v, %d", reply, tries.Load())
	}
}

func TestTheLeaderTakesARelayedCallOnlyFromTheMachineItNames(t *testing.T) {
	r := newUserCallRig(t)
	call := wire.UserConnectorCall{Scope: r.scope, Connector: "mail", Grant: "g1", Request: "r8", Generation: 7, Caller: "h-2", Leader: "h-1"}
	if reply := r.d.leaderUserCall(t.Context(), &call); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("%+v", reply)
	}
	if !machineSigned[wire.CallProjectsLeaderUserCall.Name] || clientSigned[wire.CallProjectsLeaderUserCall.Name] {
		t.Fatal("projects/leaderUserCall is not for machines alone")
	}
}

// #10284: a tool at Ask is held until the owner decides, and the approval is pending, then used.
func TestAnAskToolWaitsForTheOwnersDecisionAndSpendsTheApproval(t *testing.T) {
	r := newUserCallRig(t)
	userCallAskEvery = 5 * time.Millisecond
	t.Cleanup(func() { userCallAskEvery = 2 * time.Second })
	r.d.userCalls.level = func(string, string) wire.ConnectorToolLevel { return wire.ConnectorToolLevelAsk }
	var mu sync.Mutex
	var written []wire.UserConnectorCallApproval
	r.d.SetControlAsk(askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case wire.CallProjectsUserGrants.Name:
			return json.Marshal(r.approvalsInGrants())
		case wire.CallProjectsRecordCallApproval.Name:
			a := params.(wire.UserConnectorCallApprovalRecord).Approval
			written = append(written, a)
			r.mu.Lock()
			defer r.mu.Unlock()
			if a.Status == "pending" {
				r.grants.Approvals = append(r.grants.Approvals, a)
				return json.Marshal(a)
			}
			r.grants.Approvals[0].Status = a.Status
			return json.Marshal(r.grants.Approvals[0])
		}
		return nil, errors.New("not here")
	}))
	r.d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsUserConnectorApprovals1} })
	done := make(chan wire.UserConnectorReply, 1)
	go func() { _, reply := r.call(t, "ask1", nil); done <- reply }()
	waitFor(t, "a pending approval", func() bool { mu.Lock(); defer mu.Unlock(); return len(written) == 1 })
	if r.ran.Load() != 0 {
		t.Fatal("the call ran before it was approved")
	}
	// The owner approves (#10285).
	r.mu.Lock()
	r.grants.Approvals[0].Status = "approved"
	r.mu.Unlock()
	reply := <-done
	mu.Lock()
	defer mu.Unlock()
	if reply.Status != wire.UserConnectorStatusOk || r.ran.Load() != 1 || len(written) != 2 || written[1].Status != "used" ||
		written[0].Caller != "sam" || written[0].Operation != "send" || written[0].ID != "ask1" {
		t.Fatalf("%+v ran %d written %+v", reply, r.ran.Load(), written)
	}
}

func TestAnAskToolNobodyApprovesExpiresAndANoToolIsRefused(t *testing.T) {
	r := newUserCallRig(t)
	userCallAskEvery, userCallAskWait = 5*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { userCallAskEvery, userCallAskWait = 2*time.Second, 90*time.Second })
	r.d.userCalls.level = func(string, string) wire.ConnectorToolLevel { return wire.ConnectorToolLevelAsk }
	var statuses []string
	var mu sync.Mutex
	r.d.SetControlAsk(askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsUserGrants.Name:
			return json.Marshal(r.approvalsInGrants())
		case wire.CallProjectsRecordCallApproval.Name:
			a := params.(wire.UserConnectorCallApprovalRecord).Approval
			mu.Lock()
			statuses = append(statuses, a.Status)
			mu.Unlock()
			return json.Marshal(a)
		}
		return nil, errors.New("not here")
	}))
	r.d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsUserConnectorApprovals1} })
	if _, reply := r.call(t, "ask2", nil); reply.Status != wire.UserConnectorStatusUnavailable || r.ran.Load() != 0 {
		t.Fatalf("an undecided call ran: %+v", reply)
	}
	mu.Lock()
	if len(statuses) != 2 || statuses[0] != "pending" || statuses[1] != "expired" {
		t.Errorf("recorded %v", statuses)
	}
	mu.Unlock()
	r.d.userCalls.level = func(string, string) wire.ConnectorToolLevel { return wire.ConnectorToolLevelOff }
	if _, reply := r.call(t, "off1", nil); reply.Status != wire.UserConnectorStatusUnavailable || r.ran.Load() != 0 {
		t.Fatalf("an Off tool ran: %+v", reply)
	}
}

func (r *userCallRig) approvalsInGrants() wire.UserConnectorGrants {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.grants
}

// #10247: the owner's session sees only the tools a current grant names, and says why when none.
func TestAnOwnersSessionIsOfferedOnlyTheToolsAGrantNames(t *testing.T) {
	r := newUserCallRig(t)
	d := r.d // h-1 is this machine; h-2 is the approved leader.
	grant := wire.UserConnectorGrant{ID: "g2", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send", "search"}, Leader: wire.UserConnectorLeader{Machine: "h-2", Key: machinelock.PublicKey(r.peer)}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	set := func(g []wire.UserConnectorGrant, leader *wire.UserConnectorLease) {
		r.mu.Lock()
		r.grants.Grants, r.grants.Leader = g, leader
		r.mu.Unlock()
	}
	set([]wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-2", Generation: 3})
	if got := d.userConnectorOffered(t.Context(), "p1", "mail"); len(got.tools) != 2 || got.tools[0] != "search" || got.why != "" {
		t.Fatalf("%+v", got)
	}
	if got := d.userConnectorOffered(t.Context(), "p1", "other"); len(got.tools) != 0 || got.why == "" {
		t.Fatalf("another connector: %+v", got)
	}
	other := grant
	other.Owner, other.Callers = "kim", []string{"kim"}
	set([]wire.UserConnectorGrant{other}, &wire.UserConnectorLease{Machine: "h-2", Generation: 3})
	if got := d.userConnectorOffered(t.Context(), "p1", "mail"); len(got.tools) != 0 || got.why == "" {
		t.Fatalf("another person's grant: %+v", got)
	}
	set([]wire.UserConnectorGrant{grant}, nil)
	if got := d.userConnectorOffered(t.Context(), "p1", "mail"); len(got.tools) != 0 || !strings.Contains(got.why, "away") {
		t.Fatalf("no leader: %+v", got)
	}
	set([]wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-1", Generation: 3})
	if got := d.userConnectorOffered(t.Context(), "p1", "mail"); len(got.tools) != 0 {
		t.Fatalf("this machine leads: %+v", got)
	}
	// A leader other than the one the grant names offers nothing.
	set([]wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-3", Generation: 3})
	if got := d.userConnectorOffered(t.Context(), "p1", "mail"); len(got.tools) != 0 {
		t.Fatalf("another leader: %+v", got)
	}
}

// #10247: a call with no answer is unknown, and the same call is not sent again under a new key.
func TestAnUnknownUserConnectorCallIsNotSentAgain(t *testing.T) {
	r := newUserCallRig(t)
	d := r.d
	grant := wire.UserConnectorGrant{ID: "g2", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "h-2", Key: machinelock.PublicKey(r.peer)}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.grants.Grants, r.grants.Leader = []wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-2", Generation: 3}
	r.mu.Unlock()
	u := &userConnectorTools{daemon: d, agent: "a1", project: "p1", connector: "mail", unknown: map[string]string{}}
	list := u.list(t.Context())["tools"].([]map[string]any)
	if len(list) != 1 || list[0]["name"] != "send" {
		t.Fatalf("%v", list)
	}
	if got := u.call(t.Context(), json.RawMessage(`{"name":"delete","arguments":{}}`)); got["isError"] != true {
		t.Fatalf("a tool no grant names went: %v", got)
	}
	// With no relay to answer, the call has an unknown outcome; the second is refused at once.
	digest := sha256.Sum256([]byte("send\x00" + `{"to":"x"}`))
	u.unknown[hex.EncodeToString(digest[:])] = "req1"
	got := u.call(t.Context(), json.RawMessage(`{"name":"send","arguments":{"to":"x"}}`))
	if got["isError"] != true || !strings.Contains(fmt.Sprint(got["content"]), "req1") {
		t.Fatalf("%v", got)
	}
}

// #10306: a connector granted after the session started is listed by the hub server, and the
// event stream says tools/list_changed when a grant or the leader changes.
func TestTheHubOffersAConnectorGrantedAfterStartAndTellsTheClient(t *testing.T) {
	r := newUserCallRig(t)
	d := r.d
	grant := wire.UserConnectorGrant{ID: "g2", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "h-2", Key: machinelock.PublicKey(r.peer)}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	set := func(g []wire.UserConnectorGrant, leader *wire.UserConnectorLease) {
		r.mu.Lock()
		r.grants.Grants, r.grants.Leader = g, leader
		r.mu.Unlock()
	}
	set(nil, &wire.UserConnectorLease{Machine: "h-2", Generation: 3})
	hub := &userConnectorTools{daemon: d, agent: "a1", project: "p1", hub: true, fixed: map[string]bool{"cal": true},
		unknown: map[string]string{}, each: map[string]*userConnectorTools{}}
	if got := hub.list(t.Context())["tools"].([]map[string]any); len(got) != 0 {
		t.Fatalf("no grant: %v", got)
	}
	before := hub.offerDigest(t.Context())
	set([]wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-2", Generation: 3})
	got := hub.list(t.Context())["tools"].([]map[string]any)
	if len(got) != 1 || got[0]["name"] != "mail__send" {
		t.Fatalf("%v", got)
	}
	if hub.offerDigest(t.Context()) == before {
		t.Fatal("a grant given did not change the digest")
	}
	// A connector that has a server of its own is not listed twice.
	hub.fixed["mail"] = true
	if got := hub.list(t.Context())["tools"].([]map[string]any); len(got) != 0 {
		t.Fatalf("a fixed connector listed: %v", got)
	}
	if got := hub.call(t.Context(), json.RawMessage(`{"name":"mail__send","arguments":{}}`)); got["isError"] != true {
		t.Fatalf("a fixed connector was called through the hub: %v", got)
	}
	delete(hub.fixed, "mail")

	// The stream sends one notification when the leader goes away.
	old := userConnectorWatchEvery
	userConnectorWatchEvery = 20 * time.Millisecond
	defer func() { userConnectorWatchEvery = old }()
	sw := &notifyWriter{header: http.Header{}, wrote: make(chan struct{}, 8)}
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/mcp/user-connector-hub", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { d.streamUserConnectorChanges(sw, req, hub); close(done) }()
	// Flip the leader until the stream says the list changed; it starts from whichever state it read.
	leaders := []*wire.UserConnectorLease{nil, {Machine: "h-2", Generation: 3}}
	limit := afterLimit(t)
	flip := time.NewTicker(30 * time.Millisecond)
	defer flip.Stop()
	for i := 0; !sw.sawChanged(); {
		select {
		case <-sw.wrote:
		case <-flip.C:
			set([]wire.UserConnectorGrant{grant}, leaders[i%2])
			i++
		case <-limit:
			cancel()
			t.Fatal("no tools/list_changed came")
		}
	}
	cancel()
	<-done
	if !sw.sawChanged() {
		t.Fatal("no notification")
	}
}

// notifyWriter is a response writer that says when a write came.
type notifyWriter struct {
	mu     sync.Mutex
	header http.Header
	body   strings.Builder
	wrote  chan struct{}
}

func (w *notifyWriter) Header() http.Header { return w.header }
func (w *notifyWriter) WriteHeader(int)     {}
func (w *notifyWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	w.body.Write(b)
	w.mu.Unlock()
	select {
	case w.wrote <- struct{}{}:
	default:
	}
	return len(b), nil
}
func (w *notifyWriter) Flush() {
	select {
	case w.wrote <- struct{}{}:
	default:
	}
}
func (w *notifyWriter) sawChanged() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(w.body.String(), "notifications/tools/list_changed")
}

// #10248: kim is another project member. Her machine k-1 is in no lock of sam's: the owner's
// signed grant names its key, and the leader takes a call from it for kim only.
func TestTheLeaderRunsAnotherMembersCallOnlyFromAMachineTheOwnersGrantNames(t *testing.T) {
	r := newUserCallRig(t)
	kim, err := machinelock.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := r.d.machineSigner()
	grant := wire.UserConnectorGrant{ID: "g1", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam", "kim"},
		Operations: []string{"send"}, Leader: wire.UserConnectorLeader{Machine: "h-1", Key: machinelock.PublicKey(signer)},
		Members: []wire.UserConnectorMember{{Person: "kim", Machine: "k-1", Key: machinelock.PublicKey(kim), SealingKey: machinelock.PublicKey(kim)}}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.grants.Grants = []wire.UserConnectorGrant{grant}
	r.mu.Unlock()
	send := func(request string, from *ecdsa.PrivateKey, mutate func(*wire.UserConnectorCall, *userconnector.Body)) (wire.UserConnectorCall, wire.UserConnectorReply) {
		call := wire.UserConnectorCall{Scope: r.scope, Connector: "mail", Grant: "g1", Request: request, Generation: 7, Caller: "k-1", Leader: "h-1"}
		body := userconnector.Body{Tool: "send", Arguments: json.RawMessage(`{"to":"x"}`), Person: "kim", Kind: userconnector.SessionKind, Session: "s1", At: time.Now().Unix()}
		if mutate != nil {
			mutate(&call, &body)
		}
		if err := userconnector.SealCall(from, memberOf(t, r.state, "h-1").SealingKey, &call, &body); err != nil {
			t.Fatal(err)
		}
		reply := r.d.leaderUserCall(t.Context(), &call)
		return call, reply
	}
	call, reply := send("m1", kim, nil)
	if reply.Status != wire.UserConnectorStatusOk || reply.Sealed == nil || r.ran.Load() != 1 {
		t.Fatalf("%+v, ran %d", reply, r.ran.Load())
	}
	// The result is sealed to kim's machine, and no one else's key opens it.
	if _, err := userconnector.OpenResultFrom(rawKey(kim), &call, &grant, &reply); err != nil {
		t.Fatalf("the result does not open at kim's machine: %v", err)
	}
	if _, err := userconnector.OpenResultFrom(rawKey(r.peer), &call, &grant, &reply); err == nil {
		t.Fatal("another machine opened kim's result")
	}
	stranger, _ := machinelock.NewKey()
	cases := map[string]func() wire.UserConnectorReply{
		"a key the grant does not name": func() wire.UserConnectorReply { _, rep := send("m2", stranger, nil); return rep },
		"kim's machine as sam": func() wire.UserConnectorReply {
			_, rep := send("m3", kim, func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Person = "sam" })
			return rep
		},
		"a person the grant does not list": func() wire.UserConnectorReply {
			_, rep := send("m4", kim, func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Person = "lee" })
			return rep
		},
		"a tool the grant does not allow": func() wire.UserConnectorReply {
			_, rep := send("m5", kim, func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Tool = "delete" })
			return rep
		},
		"another machine ID": func() wire.UserConnectorReply {
			_, rep := send("m6", kim, func(c *wire.UserConnectorCall, _ *userconnector.Body) { c.Caller = "k-2" })
			return rep
		},
	}
	for name, run := range cases {
		if got := run(); got.Status != wire.UserConnectorStatusUnavailable {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// The owner revokes: kim's machine is no longer named.
	r.mu.Lock()
	r.grants.Grants[0].Members = nil
	r.mu.Unlock()
	if _, rep := send("m7", kim, nil); rep.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("a revoked machine ran: %+v", rep)
	}
	if r.ran.Load() != 1 {
		t.Fatalf("%d calls ran, want 1", r.ran.Load())
	}
}

// #10309: Grok does not list a server's tools again on tools/list_changed, so its servers say so
// in the status tool; a runtime that does act on the notice gets no such tool while it has tools.
func TestARuntimeThatIgnoresListChangedIsToldToStartANewSession(t *testing.T) {
	r := newUserCallRig(t)
	set := func(stale bool) []map[string]any {
		hub := &userConnectorTools{daemon: r.d, agent: "a1", project: "p1", hub: true, stale: stale,
			unknown: map[string]string{}, each: map[string]*userConnectorTools{}}
		return hub.list(t.Context())["tools"].([]map[string]any)
	}
	if got := set(false); len(got) != 0 {
		t.Fatalf("a runtime that lists again got %v", got)
	}
	got := set(true)
	if len(got) != 1 || got[0]["name"] != userConnectorStatusTool || !strings.Contains(fmt.Sprint(got[0]["description"]), "new session") {
		t.Fatalf("%v", got)
	}
	if !ignoresListChanged["grok"] || ignoresListChanged["claude"] || ignoresListChanged["opencode"] {
		t.Fatal("the checked runtimes changed")
	}
}

// #10305: a list call is answered with the tools the grant names, and only those, each with the
// description and schema of the owner's own server.
func TestTheLeaderListsOnlyTheToolsTheGrantNamesWithTheirSchemas(t *testing.T) {
	r := newUserCallRig(t)
	r.d.userCalls.list = func(context.Context, string) ([]json.RawMessage, error) {
		return []json.RawMessage{
			json.RawMessage(`{"name":"send","description":"Send a mail","inputSchema":{"type":"object","properties":{"to":{"type":"string"}},"required":["to"]}}`),
			json.RawMessage(`{"name":"delete","description":"Delete a mail","inputSchema":{"type":"object"}}`),
		}, nil
	}
	list := func(request string) (wire.UserConnectorCall, wire.UserConnectorReply) {
		return r.call(t, request, func(_ *wire.UserConnectorCall, b *userconnector.Body) { b.Tool, b.Arguments, b.List = "", nil, true })
	}
	call, reply := list("l1")
	if reply.Status != wire.UserConnectorStatusOk || reply.Sealed == nil || r.ran.Load() != 0 {
		t.Fatalf("%+v ran %d", reply, r.ran.Load())
	}
	grant := r.grants.Grants[0]
	result, err := userconnector.OpenResult(r.state, rawKey(r.peer), &call, &grant, &reply)
	if err != nil {
		t.Fatal(err)
	}
	got := readUserConnectorSchemas(result.Content, []string{"send", "delete"})
	if len(got) != 1 || got["send"].description != "Send a mail" || !strings.Contains(string(got["send"].input), `"required":["to"]`) {
		t.Fatalf("%s → %+v", result.Content, got)
	}
	// A tool and a list at once, or neither, is not a call.
	for _, mutate := range []func(*userconnector.Body){func(b *userconnector.Body) { b.List = true }, func(b *userconnector.Body) { b.Tool = "" }} {
		if _, bad := r.call(t, "l-"+strconv.Itoa(int(time.Now().UnixNano()%1000)), func(_ *wire.UserConnectorCall, b *userconnector.Body) { mutate(b) }); bad.Status == wire.UserConnectorStatusOk {
			t.Fatalf("an odd call was taken: %+v", bad)
		}
	}
	// A list needs a covering grant too: another connector's is refused.
	if _, other := r.call(t, "l3", func(c *wire.UserConnectorCall, b *userconnector.Body) {
		c.Connector, b.Tool, b.List = "other", "", true
	}); other.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("%+v", other)
	}
	// The server failing to list is unavailable: a list makes no change.
	r.d.userCalls.list = func(context.Context, string) ([]json.RawMessage, error) { return nil, errors.New("down") }
	if _, down := list("l4"); down.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("%+v", down)
	}
}

// #10305: tools/list shows the leader's description and schema, falls back to a permissive schema
// when the leader gives none, and keeps what it read until a grant changes.
func TestToolsListShowsTheLeadersSchemasAndFallsBack(t *testing.T) {
	r := newUserCallRig(t)
	d := r.d // h-1 is this machine; h-2 is the approved leader.
	grant := wire.UserConnectorGrant{ID: "g2", Scope: r.scope, Connector: "mail", Revision: "d1", Owner: "sam", Callers: []string{"sam"},
		Operations: []string{"send", "search"}, Leader: wire.UserConnectorLeader{Machine: "h-2", Key: machinelock.PublicKey(r.peer)}}
	if err := userconnector.SignGrant(r.phone, &grant); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.grants.Grants, r.grants.Leader = []wire.UserConnectorGrant{grant}, &wire.UserConnectorLease{Machine: "h-2", Generation: 3}
	r.mu.Unlock()
	me := memberOf(t, r.state, "h-1")
	var asked atomic.Int32
	answer := `{"tools":[{"name":"send","description":"Send a mail","inputSchema":{"type":"object","properties":{"to":{"type":"string"}}}},{"name":"search","description":"x","inputSchema":"not an object"},{"name":"delete","description":"y","inputSchema":{"type":"object"}}]}`
	d.userCalls.send = func(_ context.Context, call *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		asked.Add(1)
		body, _, err := userconnector.OpenCall(r.state, rawKey(r.peer), call)
		if err != nil || !body.List || body.Tool != "" {
			t.Errorf("the call is not a list: %+v %v", body, err)
		}
		sealed, err := userconnector.SealResult(r.peer, me.SealingKey, call, &userconnector.Result{Content: json.RawMessage(answer)})
		if err != nil {
			t.Fatal(err)
		}
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}, nil
	}
	u := &userConnectorTools{daemon: d, agent: "a1", project: "p1", connector: "mail", unknown: map[string]string{}}
	byName := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, tool := range u.list(t.Context())["tools"].([]map[string]any) {
			out[tool["name"].(string)] = tool
		}
		return out
	}
	tools := byName()
	if len(tools) != 2 || tools["send"]["description"] != "Send a mail" || !strings.Contains(string(tools["send"]["inputSchema"].(json.RawMessage)), `"to"`) {
		t.Fatalf("%v", tools)
	}
	// A schema that is not an object, and a tool the grant does not name, do not get in.
	if tools["search"]["description"] == "x" || tools["delete"] != nil {
		t.Fatalf("%v", tools)
	}
	byName()
	if asked.Load() != 1 {
		t.Fatalf("the list was read %d times; it is kept for a while", asked.Load())
	}
	// A leader that cannot be reached costs the detail, not the tools.
	d.userCalls.send = func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		return wire.UserConnectorReply{}, errors.New("no answer")
	}
	u.listed = userConnectorListed{}
	tools = byName()
	if len(tools) != 2 || tools["send"]["inputSchema"].(json.RawMessage) == nil || !strings.Contains(fmt.Sprint(tools["send"]["description"]), "run for you by the project leader") {
		t.Fatalf("%v", tools)
	}
}
