package agentsd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A platform connector read answered by the project leader (#10628, specs/10129-connector-levels,
// "Platform connector reads on the leader"). The reading machine seals a read to the leader and
// signs it; the control plane's projects/leaderRead checks the route and the caller's Allow level
// and relays it; the leader opens it, checks the caller, generation and level again, and answers
// from a reader that a connector registered, or says it is unavailable. A leader that lacks the
// credential or the history reports no-credential: no other machine's is borrowed. The sealing
// and the one-time call ID are those of a user connector call (internal/userconnector). A read
// changes nothing, so a failed read is unavailable, never unknown; only a read that went out
// and was not answered is unknown, and it is not sent again under a new key.

// ErrNoPlatformCredential is what a platform reader returns when this machine lacks the credential
// or the history that the read needs. The leader answers it as unavailable, no credential.
var ErrNoPlatformCredential = errors.New("no credential on the leader")

// PlatformReader answers one read of a platform connector on the leader: the operation and its
// JSON arguments in, the JSON result out.
type PlatformReader func(ctx context.Context, operation string, arguments json.RawMessage) (json.RawMessage, error)

// platformReadBody is what a read's sealed arguments hold: the action the caller read under, and
// the operation's own arguments. The leader checks the action again.
type platformReadBody struct {
	Check     wire.ConnectorActionCheck `json:"check"`
	Arguments json.RawMessage           `json:"arguments,omitempty"`
}

// platformReadState is the leader's: the readers that connectors registered, with seams for tests.
type platformReadState struct {
	mu      sync.Mutex
	readers map[string]PlatformReader
	// level is the caller's level for an action. The default asks the control plane's projects/checkAction.
	level func(ctx context.Context, check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error)
	// leader is the project's leader machine and generation. The default reads the project's grants.
	leader func(ctx context.Context, project string) (machine string, generation int64, err error)
	// send carries a sealed read when the caller gives none. The default is the control plane's relay.
	send func(context.Context, *wire.UserConnectorCall, *wire.ConnectorActionCheck) (wire.UserConnectorReply, error)
}

// RegisterPlatformReader sets the reader that answers reads of a platform connector on this
// machine when it is the leader. A connector that registers none is unavailable here.
func (d *Daemon) RegisterPlatformReader(connector string, read PlatformReader) {
	s := &d.platformReads
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readers == nil {
		s.readers = map[string]PlatformReader{}
	}
	if read == nil {
		delete(s.readers, connector)
		return
	}
	s.readers[connector] = read
}

func (s *platformReadState) reader(connector string) PlatformReader {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readers[connector]
}

// leaderPlatformRead is the leader's answer to a sealed read that the relay forwarded. It never
// returns an error: a refusal is an unavailable reply, and the control plane is told why.
func (d *Daemon) leaderPlatformRead(ctx context.Context, call *wire.UserConnectorCall) wire.UserConnectorReply {
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" || d.HostKey == nil {
		return unavailable(call, "This machine has no lock to check the read against.")
	}
	private, found, err := d.HostKey.Load()
	signer, serr := d.machineSigner()
	if err != nil || !found || serr != nil {
		return unavailable(call, "This machine has no key to open the read with.")
	}
	body, callerKey, err := userconnector.OpenCall(state, private, call)
	if err != nil {
		return unavailable(call, "The read does not open: "+err.Error())
	}
	if signed, ok := requestSignerOf(ctx); ok && !bytes.Equal(signed.member.Key, callerKey) {
		return unavailable(call, "The read is not signed by the machine that sealed it.")
	}
	sealing := userconnector.CallerSealingKey(state, nil, call, callerKey)
	if len(sealing) == 0 || call.Grant != "" {
		return unavailable(call, "The calling machine is not in this lock.")
	}
	refuse := func(reason wire.UserConnectorRefusalReason, why string) wire.UserConnectorReply {
		d.recordPlatformRefusal(ctx, call, body.Tool, reason)
		return unavailable(call, why)
	}
	// Generation, both sides: this machine is the leader the read names, now.
	leaderOf := d.platformReads.leader
	if leaderOf == nil {
		leaderOf = d.projectLeader
	}
	machine, generation, err := leaderOf(ctx, call.Scope.ProjectId)
	if err != nil {
		return unavailable(call, "The project's leader could not be read: "+err.Error())
	}
	if call.Leader != me || machine != me || generation != call.Generation {
		return refuse(wire.UserConnectorRefusalReasonWrongLeader, "This machine is not the project leader for this read.")
	}
	at := time.Unix(body.At, 0)
	if now := time.Now(); now.Sub(at) > userconnector.CallLife || at.Sub(now) > time.Minute {
		return unavailable(call, userconnector.ErrExpired.Error())
	}
	var args platformReadBody
	if json.Unmarshal(body.Arguments, &args) != nil || args.Check.Project != call.Scope.ProjectId || args.Check.Connector != call.Connector ||
		args.Check.Action.Operation.Writes || args.Check.Action.Operation.Name != body.Tool {
		return refuse(wire.UserConnectorRefusalReasonNotAllowed, "The read does not match the action it was checked under.")
	}
	levelOf := d.platformReads.level
	if levelOf == nil {
		levelOf = func(ctx context.Context, check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
			return projectPollAsk[wire.ConnectorToolLevel](ctx, d, wire.CallProjectsCheckAction.Name, check)
		}
	}
	if level, err := levelOf(ctx, &args.Check); err != nil || level != wire.ConnectorToolLevelAllow {
		return refuse(wire.UserConnectorRefusalReasonNotAllowed, "The project does not allow this read.")
	}
	read := d.platformReads.reader(call.Connector)
	if read == nil {
		return refuse(wire.UserConnectorRefusalReasonNoCredential, "no credential on the leader: this machine cannot read "+call.Connector+".")
	}
	// The ID is used last, so a refused read does not use it up.
	if !d.userCalls.take(call.Request, at) {
		return unavailable(call, userconnector.ErrReplayed.Error())
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout)
	defer cancel()
	result, err := read(work, body.Tool, args.Arguments)
	if errors.Is(err, ErrNoPlatformCredential) {
		return refuse(wire.UserConnectorRefusalReasonNoCredential, err.Error())
	}
	if err != nil {
		// A read changes nothing: a failed one is unavailable.
		return unavailable(call, "The read failed: "+err.Error())
	}
	sealed, err := userconnector.SealResult(signer, sealing, call, &userconnector.Result{Content: result})
	if err != nil {
		return unavailable(call, "The result could not be sealed: "+err.Error())
	}
	return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}
}

// projectLeader is the project's leader machine and generation, read from the control plane.
func (d *Daemon) projectLeader(ctx context.Context, project string) (string, int64, error) {
	grants, err := d.userGrants(ctx, project)
	if err != nil {
		return "", 0, err
	}
	if grants.Leader == nil {
		return "", 0, errors.New("the project has no leader machine")
	}
	return grants.Leader.Machine, grants.Leader.Generation, nil
}

// recordPlatformRefusal tells the control plane why the leader refused a read. Best effort.
func (d *Daemon) recordPlatformRefusal(ctx context.Context, call *wire.UserConnectorCall, operation string, reason wire.UserConnectorRefusalReason) {
	set := wire.UserConnectorRefusalSet{Project: call.Scope.ProjectId, Connector: call.Connector, Reason: reason}
	if operation != "" {
		set.Tool = &operation
	}
	record := d.userCalls.record
	if record == nil {
		record = func(ctx context.Context, set *wire.UserConnectorRefusalSet) error {
			_, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsRecordUserRefusal.Name, set)
			return err
		}
	}
	if err := record(ctx, &set); err != nil {
		log.Printf("platform read: a refusal of %s was not recorded: %v", call.Request, err)
	}
}

// registerPlatformRead serves projects/leaderPlatformRead. The lock check has taken it from a
// machine of the lock only; the signer must also be the machine the read names as its caller.
func (d *Daemon) registerPlatformRead() {
	On(d, wire.CallProjectsLeaderPlatformRead, func(ctx context.Context, _ *Client, call wire.UserConnectorCall) (wire.UserConnectorReply, error) {
		signer, ok := requestSignerOf(ctx)
		if !ok || signer.foreign || signer.member.ID != call.Caller {
			return unavailable(&call, "The read is not signed by the machine it names as its caller."), nil
		}
		return d.leaderPlatformRead(ctx, &call), nil
	})
}

// PlatformReadOutcome is the answer to PlatformRead. Result is nil unless the status is ok.
type PlatformReadOutcome struct {
	Status  wire.UserConnectorStatus
	Message string
	Result  json.RawMessage
}

// PlatformRead reads a platform connector through the project's leader. On the leader it answers
// from its own reader; elsewhere it seals the read to the leader and sends it through
// projects/leaderRead. The caller has checked the action's level; the relay and the leader check it
// again.
func (d *Daemon) PlatformRead(ctx context.Context, scope wire.ProjectDeliveryScope, check *wire.ConnectorActionCheck, arguments json.RawMessage) (*PlatformReadOutcome, error) {
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" || d.HostKey == nil {
		return nil, errors.New("this machine has no lock to check the leader against")
	}
	leaderOf := d.platformReads.leader
	if leaderOf == nil {
		leaderOf = d.projectLeader
	}
	machine, generation, err := leaderOf(ctx, scope.ProjectId)
	if err != nil {
		return nil, err
	}
	if machine == me {
		return d.platformReadHere(ctx, scope, check, arguments)
	}
	signer, err := d.machineSigner()
	if err != nil {
		return nil, err
	}
	private, found, err := d.HostKey.Load()
	if err != nil || !found {
		return nil, errors.New("this machine has no key")
	}
	leader := leaderMember(state, machine)
	if leader == nil {
		return nil, errors.New("the project's leader is not a machine of this lock")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	call := wire.UserConnectorCall{Scope: scope, Connector: check.Connector, Request: hex.EncodeToString(id), Generation: generation, Caller: me, Leader: machine}
	args, err := json.Marshal(platformReadBody{Check: *check, Arguments: arguments})
	if err != nil {
		return nil, err
	}
	body := userconnector.Body{Tool: check.Action.Operation.Name, Arguments: args, Person: state.Person, Kind: userconnector.SessionKind, Session: check.Action.ID, At: time.Now().Unix()}
	if err := userconnector.SealCall(signer, leader.SealingKey, &call, &body); err != nil {
		return nil, err
	}
	send := d.platformReads.send
	if send == nil {
		send = d.relayPlatformRead
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout+10*time.Second)
	defer cancel()
	out := &PlatformReadOutcome{}
	reply, err := send(work, &call, check)
	if err != nil {
		out.Status = wire.UserConnectorStatusUnknown
		out.Message = fmt.Sprintf("No answer came back, so the read may have run. Do not send it again under a new key: %v", err)
		return out, nil
	}
	out.Status = reply.Status
	if reply.Message != nil {
		out.Message = *reply.Message
	}
	if reply.Status != wire.UserConnectorStatusOk {
		return out, nil
	}
	// The leader's key is the one this machine's own lock names for it: the relay cannot answer for it.
	result, err := userconnector.OpenResultFrom(private, &call, &wire.UserConnectorGrant{Leader: wire.UserConnectorLeader{Machine: machine, Key: leader.Key}}, &reply)
	if err != nil {
		log.Printf("platform read: the result of %s was not taken: %v", call.Request, err)
		out.Status, out.Message = wire.UserConnectorStatusUnknown, "The result did not check, so the read may have run."
		return out, nil
	}
	if result.IsError {
		out.Status, out.Message = wire.UserConnectorStatusUnavailable, string(result.Content)
		return out, nil
	}
	out.Result = result.Content
	return out, nil
}

// leaderMember is the machine of the lock with that ID, or nil.
func leaderMember(state *machinelock.State, machine string) *machinelock.Member {
	list := state.Members(wire.LockEntryKindAddMachine)
	for i := range list {
		if list[i].ID == machine && len(list[i].SealingKey) > 0 {
			return &list[i]
		}
	}
	return nil
}

// relayPlatformRead is the caller's send: the read, signed for the leader machine, through the
// control plane's projects/leaderRead. A refusal from the control plane is an answer that nothing
// started; no answer is an error, and the caller reports the outcome unknown.
func (d *Daemon) relayPlatformRead(ctx context.Context, call *wire.UserConnectorCall, check *wire.ConnectorActionCheck) (wire.UserConnectorReply, error) {
	var reply wire.UserConnectorReply
	ask := d.askControl.Load()
	if ask == nil {
		return unavailable(call, "This machine isn’t on a control plane."), nil
	}
	if !d.controlHas(wire.CapProjectsLeaderReads1) {
		return unavailable(call, "This control plane does not relay reads to the project leader."), nil
	}
	signer, err := d.machineSigner()
	if err != nil {
		return unavailable(call, "This machine has no key to sign the read with."), nil //nolint:nilerr // a refusal before the read goes out is an answer: nothing started
	}
	text, err := json.Marshal(call)
	if err != nil {
		return reply, err
	}
	sig, err := machinelock.SignRequest(signer, call.Leader, wire.CallProjectsLeaderPlatformRead.Name, text, time.Now())
	if err != nil {
		return unavailable(call, "The read could not be signed: "+err.Error()), nil //nolint:nilerr // a refusal before the read goes out is an answer: nothing started
	}
	relay := wire.PlatformReadRelay{Deliver: wire.LockDelivery{Method: wire.CallProjectsLeaderPlatformRead.Name, Params: string(text), Lock: sig}, Check: *check}
	raw, err := (*ask)(ctx, wire.CallProjectsLeaderRead.Name, relay)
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
		return reply, errors.New("the reply is for another read")
	}
	return reply, nil
}

// platformReadHere answers a read on the leader itself: the level is checked, and the reader runs.
func (d *Daemon) platformReadHere(ctx context.Context, scope wire.ProjectDeliveryScope, check *wire.ConnectorActionCheck, arguments json.RawMessage) (*PlatformReadOutcome, error) {
	if check.Project != scope.ProjectId || check.Action.Operation.Writes {
		return &PlatformReadOutcome{Status: wire.UserConnectorStatusUnavailable, Message: "The read does not match the action it was checked under."}, nil
	}
	levelOf := d.platformReads.level
	if levelOf == nil {
		levelOf = func(ctx context.Context, check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
			return projectPollAsk[wire.ConnectorToolLevel](ctx, d, wire.CallProjectsCheckAction.Name, check)
		}
	}
	if level, err := levelOf(ctx, check); err != nil || level != wire.ConnectorToolLevelAllow {
		return &PlatformReadOutcome{Status: wire.UserConnectorStatusUnavailable, Message: "The project does not allow this read."}, nil //nolint:nilerr // a refusal is an answer
	}
	read := d.platformReads.reader(check.Connector)
	if read == nil {
		return &PlatformReadOutcome{Status: wire.UserConnectorStatusUnavailable, Message: "no credential on the leader: this machine cannot read " + check.Connector + "."}, nil
	}
	work, cancel := context.WithTimeout(ctx, userCallTimeout)
	defer cancel()
	result, err := read(work, check.Action.Operation.Name, arguments)
	if err != nil {
		return &PlatformReadOutcome{Status: wire.UserConnectorStatusUnavailable, Message: err.Error()}, nil //nolint:nilerr // a failed read is an answer: nothing changed
	}
	return &PlatformReadOutcome{Status: wire.UserConnectorStatusOk, Result: result}, nil
}
