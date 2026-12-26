package agentsd

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A user connector called through the project leader machine (#10232, spec 10129-connector-levels,
// "Recipient and call authorisation"). The calling side seals a call to the leader, the leader
// opens it, checks it and runs the owner's tool, and the result comes back sealed to the caller.
// The control plane relays the two envelopes and reads neither. internal/userconnector holds the
// sealing and the checks; this file is the machine's side of them.
//
//   - The caller (callUserConnector) reads the owner's grants and the leader from the control plane,
//     then trusts none of it that its own lock does not bear out: the grant is the owner's
//     signature, and the leader's key is the one its lock names for that machine.
//   - The leader (leaderUserCall) reads the grants again at the moment a call starts, so a grant
//     revoked while the call waited stops it. A call that waits is dropped, not run late.
//   - A call that started and did not finish has an unknown outcome. The caller is told so, and
//     the call ID is not used again: no one retries it under a new key.
//
// The relay (#10246) is projects/leaderCall on the control plane: the caller signs the call for
// the leader (relayUserCall), the control plane checks the routing members and hands it on, and
// the leader takes it as projects/leaderUserCall, from a machine of its lock only. The
// interactive session's tool that calls callUserConnector comes in a later slice.

const (
	// userCallRunning is how many calls the leader runs at once; userCallWaiting how many wait.
	userCallRunning = 4
	userCallWaiting = 16
	// userCallSeenMost is how many call IDs the leader keeps.
	userCallSeenMost = 1024
)

// userCallTimeout bounds one call. It is a variable so a test can shorten it.
var userCallTimeout = 120 * time.Second

// userCallState is the leader's: the call IDs it took, and the calls it runs and holds.
type userCallState struct {
	mu      sync.Mutex
	seen    *userconnector.Seen
	running chan struct{}
	waiting int
	// run is how the leader runs a tool. The default uses the owner's hosted server.
	run func(ctx context.Context, connector, tool string, arguments json.RawMessage) (result json.RawMessage, started bool, err error)
	// send carries a sealed call when its caller gives none. The default is the control plane's relay.
	send func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error)
	// list is how the leader reads a tool list of a connector. The default asks the owner's hosted server.
	list func(ctx context.Context, connector string) (tools []json.RawMessage, err error)
	// revision is the digest of a connector's entry here. The default reads the owner's mcp.json.
	revision func(connector string) string
	// level is the effective level of a tool. The default reads the owner's policy layers.
	level func(connector, tool string) wire.ConnectorToolLevel
	// record tells the control plane a call was refused. The default asks it over the control link.
	record func(ctx context.Context, set *wire.UserConnectorRefusalSet) error
}

func (s *userCallState) gate() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = make(chan struct{}, userCallRunning)
	}
	return s.running
}

func (s *userCallState) take(id string, signed time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = &userconnector.Seen{Since: time.Now().Add(-time.Minute), Most: userCallSeenMost}
	}
	return s.seen.Take(id, signed)
}

func unavailable(call *wire.UserConnectorCall, why string) wire.UserConnectorReply {
	return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusUnavailable, Message: &why}
}

// userGrants reads the project's grants and leader from the control plane.
func (d *Daemon) userGrants(ctx context.Context, project string) (wire.UserConnectorGrants, error) {
	return projectPollAsk[wire.UserConnectorGrants](ctx, d, wire.CallProjectsUserGrants.Name, wire.ProjectScope{Project: &project})
}

// leaderUserCall is the leader's answer to a sealed call that the relay forwarded. It never
// returns an error: a refusal is an unavailable reply with its reason, and a call that started
// and did not finish is unknown.
func (d *Daemon) leaderUserCall(ctx context.Context, call *wire.UserConnectorCall) wire.UserConnectorReply {
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" || d.HostKey == nil {
		return unavailable(call, "This machine has no lock to check the call against.")
	}
	private, found, err := d.HostKey.Load()
	signer, serr := d.machineSigner()
	if err != nil || !found || serr != nil {
		return unavailable(call, "This machine has no key to open the call with.")
	}
	// The grant that the call names says which machines of other members may call. Its signature is
	// the owner's, checked against the owner's lock here; the call is checked against a fresh read
	// again when it starts.
	var granted *wire.UserConnectorGrant
	if grants, err := d.userGrants(ctx, call.Scope.ProjectId); err == nil {
		for i := range grants.Grants {
			g := &grants.Grants[i]
			if g.ID == call.Grant && userconnector.CheckGrant(state, g, time.Now()) == nil {
				granted = g
			}
		}
	}
	var members []wire.UserConnectorMember
	if granted != nil {
		members = granted.Members
	}
	body, callerKey, err := userconnector.OpenCallFrom(state, private, call, members)
	if err != nil {
		return unavailable(call, "The call does not open: "+err.Error())
	}
	if signer, ok := requestSignerOf(ctx); ok && !bytes.Equal(signer.member.Key, callerKey) {
		return unavailable(call, "The call is not signed by the machine that sealed it.")
	}
	sealing := userconnector.CallerSealingKey(state, granted, call, callerKey)
	if len(sealing) == 0 {
		return unavailable(call, "The calling machine is not in this lock, and the owner's grant does not name it.")
	}
	release, grant, why := d.userCallStart(ctx, state, me, call, body, callerKey)
	if why != "" {
		return unavailable(call, why)
	}
	defer release()
	if body.List {
		return d.leaderUserList(ctx, signer, sealing, call, grant)
	}
	started, result, err := d.runUserCall(ctx, call, body)
	if err != nil {
		reply := wire.UserConnectorReply{Request: call.Request, Status: userconnector.Outcome(started, err)}
		msg := err.Error()
		if reply.Status == wire.UserConnectorStatusUnknown {
			msg = "The tool started and did not finish, so it may have made a change. Do not send it again under a new key: " + msg
		}
		reply.Message = &msg
		return reply
	}
	sealed, err := userconnector.SealResult(signer, sealing, call, &userconnector.Result{Content: result})
	if err != nil {
		// The tool ran and its result cannot go back: the caller cannot tell, so it is unknown.
		msg := "The result could not be sealed: " + err.Error()
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusUnknown, Message: &msg}
	}
	return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}
}

// userCallStart waits for a place to run, then checks the call against the grants as they are
// at that moment. A tool whose level is Ask waits for the owner's decision first, without a
// place, and is checked again after it. why is empty when the call may start; release then
// gives its place back.
func (d *Daemon) userCallStart(ctx context.Context, state *machinelock.State, me string, call *wire.UserConnectorCall, body *userconnector.Body, callerKey []byte) (release func(), grant *wire.UserConnectorGrant, why string) {
	s := &d.userCalls
	gate := s.gate()
	s.mu.Lock()
	if s.waiting >= userCallWaiting {
		s.mu.Unlock()
		return nil, nil, "The leader has too many calls waiting."
	}
	s.waiting++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.waiting--
		s.mu.Unlock()
	}()
	approved := false
	for {
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			return nil, nil, "The call was cancelled while it waited."
		}
		release = func() { <-gate }
		admitted, why := d.admitUserCall(ctx, state, me, call, body, callerKey)
		if why != "" {
			release()
			return nil, nil, why
		}
		grant = admitted
		// A list runs no tool, so no tool's level applies to it.
		if approved || body.List {
			break
		}
		switch d.userToolLevel(call.Connector, body.Tool) {
		case wire.ConnectorToolLevelAllow:
		case wire.ConnectorToolLevelAsk:
			// No place is held while the owner decides.
			release()
			if why := d.askUserCall(ctx, call.Scope.ProjectId, call.Request, call.Connector, body.Person, body.Tool); why != "" {
				return nil, nil, why
			}
			approved = true
			continue
		case wire.ConnectorToolLevelOff:
			release()
			return nil, nil, "The owner's policy turns this tool off."
		default:
			release()
			return nil, nil, "The owner's policy for this tool is not known."
		}
		break
	}
	// The ID is used last, so a refused call does not use it up.
	if !s.take(call.Request, time.Unix(body.At, 0)) {
		release()
		return nil, nil, userconnector.ErrReplayed.Error()
	}
	if approved {
		if err := d.markUserCallUsed(ctx, call.Scope.ProjectId, call.Request, call.Connector, body.Person, body.Tool); err != nil {
			release()
			return nil, nil, "The approval could not be used: " + err.Error()
		}
	}
	return release, grant, ""
}

// admitUserCall reads the grants again and checks the call against them and this machine.
func (d *Daemon) admitUserCall(ctx context.Context, state *machinelock.State, me string, call *wire.UserConnectorCall, body *userconnector.Body, callerKey []byte) (*wire.UserConnectorGrant, string) {
	// Read again now: a grant revoked, or a leader changed, while the call waited stops it.
	grants, err := d.userGrants(ctx, call.Scope.ProjectId)
	if err != nil {
		return nil, "The grants could not be read: " + err.Error()
	}
	if grants.Leader == nil || grants.Leader.Machine != me {
		d.recordUserRefusal(ctx, call, body, wire.UserConnectorRefusalReasonWrongLeader)
		return nil, "This machine is not the project leader."
	}
	check := userconnector.LeaderCheck{State: state, Grants: grants.Grants, Machine: me, Caller: callerKey, Generation: grants.Leader.Generation, Now: time.Now()}
	if signer, err := d.machineSigner(); err == nil {
		check.Key = machinelock.PublicKey(signer)
	}
	revision := d.userConnectorRevision(call.Connector)
	if revision == "" {
		return nil, "The connector is not set up on this machine."
	}
	admitted, err := check.Admit(call, body, revision)
	if err != nil {
		d.recordUserRefusal(ctx, call, body, userRefusalReason(err, grants.Grants, call, body, time.Now()))
		return nil, err.Error()
	}
	return admitted, ""
}

// userRefusalReason names why Admit refused a call, for the record the clients show (#10276).
func userRefusalReason(err error, grants []wire.UserConnectorGrant, call *wire.UserConnectorCall, body *userconnector.Body, now time.Time) wire.UserConnectorRefusalReason {
	switch {
	case errors.Is(err, userconnector.ErrGeneration):
		return wire.UserConnectorRefusalReasonWrongLeader
	case errors.Is(err, userconnector.ErrGrant):
		for i := range grants {
			g := &grants[i]
			if g.ID != call.Grant {
				continue
			}
			switch {
			case g.Expires != nil && !now.Before(g.Expires.Time()):
				return wire.UserConnectorRefusalReasonEnded
			case !contains(g.Callers, body.Person) || !body.List && !contains(g.Operations, body.Tool):
				return wire.UserConnectorRefusalReasonNotAllowed
			}
		}
		return wire.UserConnectorRefusalReasonNoGrant
	default:
		return wire.UserConnectorRefusalReasonOther
	}
}

// recordUserRefusal tells the control plane why the leader refused a call. It is best effort: a
// refusal that cannot be recorded is still a refusal, so a failure only goes to the log. The
// record holds the reason, connector and tool, never the arguments.
func (d *Daemon) recordUserRefusal(ctx context.Context, call *wire.UserConnectorCall, body *userconnector.Body, reason wire.UserConnectorRefusalReason) {
	set := wire.UserConnectorRefusalSet{Project: call.Scope.ProjectId, Connector: call.Connector, Reason: reason}
	if body != nil && body.Tool != "" {
		set.Tool = &body.Tool
	}
	record := d.userCalls.record
	if record == nil {
		record = func(ctx context.Context, set *wire.UserConnectorRefusalSet) error {
			_, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsRecordUserRefusal.Name, set)
			return err
		}
	}
	if err := record(ctx, &set); err != nil {
		log.Printf("user connector: a refusal of %s was not recorded: %v", call.Request, err)
	}
}

// leaderUserList answers a list call (#10305): the tools of the owner's hosted server that the
// grant names, each with its description and input schema, sealed to the caller. A tool the grant
// does not name is not in it. Listing makes no change, so a failure is unavailable, never unknown.
func (d *Daemon) leaderUserList(ctx context.Context, signer *ecdsa.PrivateKey, callerSealingKey []byte, call *wire.UserConnectorCall, grant *wire.UserConnectorGrant) wire.UserConnectorReply {
	list := d.userCalls.list
	if list == nil {
		list = d.listUserConnectorTools
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout)
	defer cancel()
	all, err := list(work, call.Connector)
	if err != nil {
		return unavailable(call, "The tools could not be listed: "+err.Error())
	}
	named := make([]json.RawMessage, 0, len(grant.Operations))
	for _, raw := range all {
		var t struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &t) == nil && slices.Contains(grant.Operations, t.Name) {
			named = append(named, raw)
		}
	}
	content, err := json.Marshal(map[string]any{"tools": named})
	if err != nil {
		return unavailable(call, "The tools could not be listed: "+err.Error())
	}
	sealed, err := userconnector.SealResult(signer, callerSealingKey, call, &userconnector.Result{Content: content})
	if err != nil {
		return unavailable(call, "The tool list could not be sealed: "+err.Error())
	}
	return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}
}

func (d *Daemon) runUserCall(ctx context.Context, call *wire.UserConnectorCall, body *userconnector.Body) (started bool, result json.RawMessage, err error) {
	run := d.userCalls.run
	if run == nil {
		run = d.runUserConnectorTool
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout)
	defer cancel()
	result, started, err = run(work, call.Connector, body.Tool, body.Arguments)
	return started, result, err
}

// userConnectorServer is the owner's personal server of that name, ready to run as a hosted copy.
func (d *Daemon) userConnectorServer(name string) (eventServer, bool) {
	home := d.personalHome()
	if home == "" || name == appServerName {
		return eventServer{}, false
	}
	entries, _ := readMCPFile(filepath.Join(home, ".agents", "mcp.json"))
	for i := range entries {
		e := &entries[i]
		if e.name != name {
			continue
		}
		if d.personalGate().waits(e) || e.kind == wire.MCPTransportNameSse || !e.hosted {
			return eventServer{}, false
		}
		filled, gone := filledServer(e.server, d.secrets())
		if len(gone) > 0 || filled.Stdio == nil {
			return eventServer{}, false
		}
		return eventServer{name: name, scope: "~", cwd: home, entry: serverDigest(filled), filled: filled, hosted: true}, true
	}
	return eventServer{}, false
}

// userConnectorRevision is the digest of the owner's entry for a connector here, or "".
func (d *Daemon) userConnectorRevision(name string) string {
	if d.userCalls.revision != nil {
		return d.userCalls.revision(name)
	}
	if s, ok := d.userConnectorServer(name); ok {
		return s.entry
	}
	return ""
}

// userConnectorHosted is the owner's hosted server of a connector, started and ready. release
// gives its place back.
func (d *Daemon) userConnectorHosted(connector string) (h *hostedServer, release func(), err error) {
	server, ok := d.userConnectorServer(connector)
	if !ok {
		return nil, nil, errors.New("the connector is not set up on this machine")
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	user := "user call " + hex.EncodeToString(id)
	path, err := d.hostedUse(*server.filled.Stdio, nil, server.cwd, user)
	if err != nil {
		return nil, nil, err
	}
	d.hostedMu.Lock()
	h = d.hostedByRoute[path[len(hostedPathPrefix):]]
	d.hostedMu.Unlock()
	release = func() { d.hostedRelease(user) }
	if h == nil {
		release()
		return nil, nil, errors.New("the connector stopped")
	}
	if _, rerr := d.hostedReady(h); rerr != nil {
		release()
		return nil, nil, errors.New(rerr.Message)
	}
	return h, release, nil
}

// userConnectorListPages bounds the pages of one tool list.
const userConnectorListPages = 8

// listUserConnectorTools reads every tool of the owner's hosted server, page by page.
func (d *Daemon) listUserConnectorTools(ctx context.Context, connector string) ([]json.RawMessage, error) {
	h, release, err := d.userConnectorHosted(connector)
	if err != nil {
		return nil, err
	}
	defer release()
	timeout := userCallTimeout
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	var all []json.RawMessage
	cursor := ""
	for range userConnectorListPages {
		params := json.RawMessage(`{}`)
		if cursor != "" {
			params, _ = json.Marshal(map[string]string{"cursor": cursor})
		}
		result, _, rerr := d.hostedSendWritten(h, "tools/list", params, timeout)
		if rerr != nil {
			return nil, errors.New(rerr.Message)
		}
		var page struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &page); err != nil {
			return nil, errors.New("the connector's tool list does not read")
		}
		all = append(all, page.Tools...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return all, nil
}

// runUserConnectorTool calls a tool of the owner's hosted server. started says the request
// reached the server: an error after it leaves the outcome unknown. A tool's own error is an
// answer, not a failure of the call.
func (d *Daemon) runUserConnectorTool(ctx context.Context, connector, tool string, arguments json.RawMessage) (json.RawMessage, bool, error) {
	h, release, err := d.userConnectorHosted(connector)
	if err != nil {
		return nil, false, err
	}
	defer release()
	if arguments == nil {
		arguments = json.RawMessage(`{}`)
	}
	params, _ := json.Marshal(map[string]any{"name": tool, "arguments": arguments})
	timeout := userCallTimeout
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	result, written, rerr := d.hostedSendWritten(h, "tools/call", params, timeout)
	switch {
	case rerr == nil:
		return result, true, nil
	case !written:
		return nil, false, errors.New(rerr.Message)
	case rerr.Code == -32000 || rerr.Code == -32001:
		// The server went, or did not answer, after it had the request.
		return nil, true, errors.New(rerr.Message)
	default:
		// The server answered with an error of its own: the call finished.
		failure, _ := json.Marshal(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": rerr.Message}}})
		return failure, true, nil
	}
}

// UserCallOutcome is what a caller learns of a call.
type UserCallOutcome struct {
	Status  wire.UserConnectorStatus
	Result  *userconnector.Result
	Message string
	// Request is the call ID. A caller that sees unknown keeps it and does not send the call again.
	Request string
}

// callUserConnector calls tool of the owner's user connector through the project leader. send
// carries the sealed call through the control plane's relay and returns the reply. The caller is
// an interactive session of this machine's person.
func (d *Daemon) callUserConnector(ctx context.Context, scope wire.ProjectDeliveryScope, connector, session, tool string,
	arguments json.RawMessage, send func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error)) (*UserCallOutcome, error) {
	return d.sealedUserCall(ctx, scope, connector, session, userCallWhat{tool: tool, arguments: arguments}, send)
}

// userCallWhat is what a sealed call asks of the leader: one tool, or (list) the tools that the
// grant named by grant (any grant of the owner, when empty) allows.
type userCallWhat struct {
	tool      string
	arguments json.RawMessage
	list      bool
	grant     string
}

func (d *Daemon) sealedUserCall(ctx context.Context, scope wire.ProjectDeliveryScope, connector, session string, what userCallWhat,
	send func(context.Context, *wire.UserConnectorCall) (wire.UserConnectorReply, error)) (*UserCallOutcome, error) {
	tool, arguments := what.tool, what.arguments
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" || d.HostKey == nil || session == "" {
		return nil, errors.New("this machine has no lock to check the leader against")
	}
	grants, err := d.userGrants(ctx, scope.ProjectId)
	if err != nil {
		return nil, err
	}
	if grants.Leader == nil {
		return nil, errors.New("the project has no leader machine")
	}
	signer, err := d.machineSigner()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	grant, leader, memberCall := d.pickUserGrant(ctx, state, me, signer, scope, connector, &what, &grants)
	if grant == nil {
		return nil, userconnector.ErrGrant
	}
	private, found, err := d.HostKey.Load()
	if err != nil || !found {
		return nil, errors.New("this machine has no key")
	}
	request := make([]byte, 16)
	if _, err := rand.Read(request); err != nil {
		return nil, err
	}
	call := wire.UserConnectorCall{Scope: scope, Connector: connector, Grant: grant.ID, Request: hex.EncodeToString(request),
		Generation: grants.Leader.Generation, Caller: me, Leader: leader.ID}
	body := userconnector.Body{Tool: tool, Arguments: arguments, List: what.list, Person: state.Person, Kind: userconnector.SessionKind, Session: session, At: now.Unix()}
	if err := userconnector.SealCall(signer, leader.SealingKey, &call, &body); err != nil {
		return nil, err
	}
	out := &UserCallOutcome{Request: call.Request}
	if send == nil {
		send = d.userCalls.send
	}
	if send == nil {
		send = d.relayUserCall
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout+10*time.Second)
	defer cancel()
	reply, err := send(work, &call)
	if err != nil {
		// The call went and no answer came back: it may have run.
		out.Status = wire.UserConnectorStatusUnknown
		out.Message = fmt.Sprintf("No answer came back, so the tool may have run. Do not send it again under a new key: %v", err)
		return out, nil
	}
	out.Status = reply.Status
	if reply.Message != nil {
		out.Message = *reply.Message
	}
	if reply.Status != wire.UserConnectorStatusOk {
		return out, nil
	}
	var result *userconnector.Result
	if memberCall {
		// The leader's key is the one the pinned owner's lock bears out and the grant binds.
		result, err = userconnector.OpenResultFrom(private, &call, grant, &reply)
	} else {
		result, err = userconnector.OpenResult(state, private, &call, grant, &reply)
	}
	if err != nil {
		log.Printf("user connector: the result of %s was not taken: %v", call.Request, err)
		out.Status, out.Message = wire.UserConnectorStatusUnknown, "The result did not check, so the tool may have run."
		return out, nil
	}
	out.Result = result
	return out, nil
}

// registerUserConnectorCall serves projects/leaderUserCall. The control plane relays the call,
// signed by the calling machine for this one. The lock check has taken it from a machine of
// the lock only; here the signer must also be the machine that the call names as its caller.
func (d *Daemon) registerUserConnectorCall() {
	On(d, wire.CallProjectsLeaderUserCall, func(ctx context.Context, _ *Client, call wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		signer, ok := requestSignerOf(ctx)
		// A machine of another member signs with a key the owner's grant names, which leaderUserCall
		// checks: the lock check took only its signature (takeSigned).
		if !ok || !signer.foreign && signer.member.ID != call.Caller {
			return unavailable(&call, "The call is not signed by the machine it names as its caller."), nil
		}
		return d.leaderUserCall(ctx, &call), nil
	})
}

// relayUserCall is the caller's send: the call, signed for the leader machine, through the
// control plane's projects/leaderCall. A refusal from the control plane or the leader is an
// answer that nothing started. No answer, or one that does not read, is an error: the caller
// then reports the outcome unknown and never sends the call again.
func (d *Daemon) relayUserCall(ctx context.Context, call *wire.UserConnectorCall) (wire.UserConnectorReply, error) {
	return d.relaySealed(ctx, call, wire.CallProjectsLeaderUserCall.Name, wire.CallProjectsLeaderCall.Name, wire.CapProjectsUserConnectorCalls1,
		func(deliver wire.LockDelivery) any { return wire.UserConnectorRelay{Deliver: deliver} })
}

// relaySealed signs call for the leader as method, and sends it through the control plane's
// relayMethod when it has the capability. A refusal before it goes out, or from the control plane,
// is an answer that nothing started; no answer, or one that does not read, is an error.
func (d *Daemon) relaySealed(ctx context.Context, call *wire.UserConnectorCall, method, relayMethod, capability string, envelope func(wire.LockDelivery) any) (wire.UserConnectorReply, error) {
	var reply wire.UserConnectorReply
	ask := d.askControl.Load()
	if ask == nil {
		return unavailable(call, "This machine isn’t on a control plane."), nil
	}
	if !d.controlHas(capability) {
		return unavailable(call, "This control plane does not relay this call."), nil
	}
	signer, err := d.machineSigner()
	if err != nil {
		return unavailable(call, "This machine has no key to sign the call with."), nil //nolint:nilerr // a refusal before the call goes out is an answer: nothing started
	}
	text, err := json.Marshal(call)
	if err != nil {
		return reply, err
	}
	sig, err := machinelock.SignRequest(signer, call.Leader, method, text, time.Now())
	if err != nil {
		return unavailable(call, "The call could not be signed: "+err.Error()), nil //nolint:nilerr // a refusal before the call goes out is an answer: nothing started
	}
	raw, err := (*ask)(ctx, relayMethod, envelope(wire.LockDelivery{Method: method, Params: string(text), Lock: sig}))
	var refused *controllink.AskError
	if errors.As(err, &refused) {
		return unavailable(call, refused.Message), nil
	}
	if err != nil {
		return reply, err
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return reply, err
	}
	if reply.Request != call.Request {
		return reply, errors.New("the reply is for another call")
	}
	return reply, nil
}

// errNoOwnerPin and errWrongOwnerPin say why trustedOwnerLock refused (#10345).
var (
	errNoOwnerPin    = errors.New("no lock root is pinned")
	errWrongOwnerPin = errors.New("the lock read is not the one pinned")
)

// trustedOwnerLock is the owner's machine lock as this machine trusts it (#10307): read from the
// control plane, which may lie, and taken only when it checks as a chain, is the owner's, and its
// root is the fingerprint this machine's person pinned after the owner told them. With no pin, or
// another root, it is nothing.
func (d *Daemon) trustedOwnerLock(ctx context.Context, project, owner string) (*machinelock.State, error) {
	root, ok := d.ownerLockPin(owner)
	if !ok {
		return nil, fmt.Errorf("%w for %s", errNoOwnerPin, owner)
	}
	lock, err := projectPollAsk[wire.Lock](ctx, d, wire.CallProjectsOwnerLock.Name, wire.ProjectScope{Project: &project})
	if err != nil {
		return nil, err
	}
	state, err := machinelock.Check(lock.Entries)
	if err != nil {
		return nil, err
	}
	if state.Person != owner || state.Root != root {
		return nil, fmt.Errorf("%w for %s", errWrongOwnerPin, owner)
	}
	return state, nil
}

// pickUserGrant is the first grant that covers what the session asks, the leader machine of the
// lock that bears it out, and whether the grant is another member's (#10307). The anchor lock
// that checks the grant is this machine's own person's, or the owner's that the person pinned:
// the relay supplies neither. It gives nil when no grant covers the call.
func (d *Daemon) pickUserGrant(ctx context.Context, state *machinelock.State, me string, signer *ecdsa.PrivateKey, scope wire.ProjectDeliveryScope,
	connector string, what *userCallWhat, grants *wire.UserConnectorGrants) (*wire.UserConnectorGrant, *machinelock.Member, bool) {
	now := time.Now()
	owners := map[string]*machinelock.State{}
	for i := range grants.Grants {
		g := &grants.Grants[i]
		covers := what.list && (what.grant == "" || g.ID == what.grant) || !what.list && contains(g.Operations, what.tool) && userconnector.DestinationsCover(g.Destinations, what.arguments)
		if g.Leader.Machine != grants.Leader.Machine || g.Scope != scope || g.Connector != connector || !contains(g.Callers, state.Person) || !covers {
			continue
		}
		anchor, member := state, g.Owner != state.Person
		if member {
			if !namesMachine(g, state.Person, me, machinelock.PublicKey(signer)) {
				continue
			}
			if _, tried := owners[g.Owner]; !tried {
				lock, err := d.trustedOwnerLock(ctx, scope.ProjectId, g.Owner)
				if err != nil {
					log.Printf("user connector: the owner's lock is not trusted: %v", err)
					d.recordPinRefusal(g.Owner, connector, err)
				}
				owners[g.Owner] = lock
			}
			if anchor = owners[g.Owner]; anchor == nil {
				continue
			}
		}
		if userconnector.CheckGrant(anchor, g, now) != nil {
			continue
		}
		// The leader's key is the one the anchor lock names for that machine, and the grant binds it.
		list := anchor.Members(wire.LockEntryKindAddMachine)
		for j := range list {
			if list[j].ID == g.Leader.Machine && bytes.Equal(list[j].Key, g.Leader.Key) && len(list[j].SealingKey) > 0 {
				return g, &list[j], member
			}
		}
	}
	return nil, nil, false
}

// namesMachine says the grant names this person's machine and key as a member.
func namesMachine(g *wire.UserConnectorGrant, person, machine string, key []byte) bool {
	return slices.ContainsFunc(g.Members, func(m wire.UserConnectorMember) bool {
		return m.Person == person && m.Machine == machine && bytes.Equal(m.Key, key)
	})
}
