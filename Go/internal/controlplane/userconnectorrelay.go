package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The relay of a sealed user connector call (#10246, specs/10129-connector-levels, "Recipient
// and call authorisation"). The calling machine signs the call for the project leader machine
// (internal/userconnector seals it); this service checks who may send it where, hands the
// signed request on as it came, and gives back the leader's reply. It reads the routing members
// of the call only: the sealed arguments and the sealed result stay closed to it, and it holds
// no key that opens them. It never sends a call twice: a call that went out and was not
// answered in time is unknown, and only its caller may decide what to do.

const (
	// userCallPatience is how long the relay waits for the leader: a little over the leader's own
	// limit on one call (agentsd userCallTimeout), so the leader's answer is the usual end.
	userCallPatience = 135 * time.Second
	// userCallParamsMost bounds the call's text that the relay reads and carries.
	userCallParamsMost = 1 << 20
)

// userCallUnavailable is a reply that says the call did not start.
func userCallUnavailable(request, why string) wire.UserConnectorReply {
	return wire.UserConnectorReply{Request: request, Status: wire.UserConnectorStatusUnavailable, Message: &why}
}

// hostUserGrants is projects/userGrants as a machine asks it. A machine of the project's owner
// reads all of it. A machine that the owner's grants name for another member (#10307) reads only
// those grants and the leader: no refusals, no approvals, and no grant that does not name it.
func (s *Service) hostUserGrants(ctx context.Context, host string, scope wire.ProjectScope) (wire.UserConnectorGrants, error) {
	var none wire.UserConnectorGrants
	project, err := s.readEventProject(ctx, deref(scope.Project))
	if err != nil {
		return none, err
	}
	if project == nil || project.Events == nil {
		return none, fail(notInProject, "This machine cannot read the project's connector grants.")
	}
	if s.canHearProjectEvents(host, project, project.Events.Organisation) {
		return s.userConnectorGrants(project), nil
	}
	if !s.namedMember(host, project) {
		return none, fail(notInProject, "This machine cannot read the project's connector grants.")
	}
	all := s.userConnectorGrants(project)
	out := wire.UserConnectorGrants{Revision: all.Revision, Grants: []wire.UserConnectorGrant{}, Scope: all.Scope, Leader: all.Leader}
	for i := range all.Grants {
		if grantNamesMachine(&all.Grants[i], host, s.ownerOf(host)) {
			out.Grants = append(out.Grants, all.Grants[i])
		}
	}
	return out, nil
}

// hostUserGrantRead serves projects/userGrants and projects/ownerLock to a machine.
func (m *Methods) hostUserGrantRead(ctx context.Context, host, method string, params json.RawMessage) (any, error) {
	scope, err := require[wire.ProjectScope](params, "ProjectScope")
	if err != nil {
		return nil, err
	}
	if method == wire.CallProjectsOwnerLock.Name {
		return m.s.hostOwnerLock(ctx, host, scope)
	}
	return m.s.hostUserGrants(ctx, host, scope)
}

// hostOwnerLock is projects/ownerLock: the project owner's machine lock, for a machine that an
// owner's grant names (#10307). The lock holds public keys and sealed recovery data. The machine
// checks the chain against the root it pinned, so this service's word is not the trust.
func (s *Service) hostOwnerLock(ctx context.Context, host string, scope wire.ProjectScope) (wire.Lock, error) {
	var none wire.Lock
	project, err := s.readEventProject(ctx, deref(scope.Project))
	if err != nil {
		return none, err
	}
	if project == nil || project.Events == nil || !s.namedMember(host, project) {
		return none, fail(notInProject, "This machine cannot read the project owner's lock.")
	}
	chain, err := s.locks.Get(ctx, project.Owner)
	if err != nil {
		return none, err
	}
	return wire.Lock{Person: project.Owner, Entries: chain.Entries}, nil
}

// hostMemberLock is projects/memberLock (#10308): another person's machine lock, for a machine of
// the project owner. The lock holds public keys and names. The owner's machine checks the chain and
// shows each key's fingerprint, and the owner checks it with the member: this service's word is
// not the trust.
func (s *Service) hostMemberLock(ctx context.Context, host string, request *wire.UserConnectorMemberMachinesRequest) (wire.Lock, error) {
	var none wire.Lock
	project, err := s.readEventProject(ctx, request.Project)
	if err != nil {
		return none, err
	}
	if project == nil || project.Events == nil || !s.canHearProjectEvents(host, project, project.Events.Organisation) {
		return none, fail(notInProject, "Only a machine of the project owner can read a member's machines.")
	}
	if request.Person == "" || request.Person == project.Owner {
		return none, fail(invalidParams, "Name a project member other than the owner.")
	}
	if person := s.records.Person(request.Person); person == nil || person.IsRemoved() || s.suspended(request.Person) {
		return none, fail(invalidParams, "That person is not a member.")
	}
	chain, err := s.locks.Get(ctx, request.Person)
	if err != nil {
		return none, err
	}
	return wire.Lock{Person: request.Person, Entries: chain.Entries}, nil
}

// namedMember says host is a machine of a person that is not the owner, and one of the project's
// grants names it.
func (s *Service) namedMember(host string, project *records.Project) bool {
	person := s.ownerOf(host)
	if person == "" || person == project.Owner || s.suspended(person) {
		return false
	}
	return slices.ContainsFunc(project.Events.UserGrants, func(g wire.UserConnectorGrant) bool { return grantNamesMachine(&g, host, person) })
}

func grantNamesMachine(g *wire.UserConnectorGrant, host, person string) bool {
	return slices.ContainsFunc(g.Members, func(m wire.UserConnectorMember) bool { return m.Machine == host && m.Person == person })
}

// leaderCall is projects/leaderCall from host. A call that fails a check before it goes out
// is an unavailable reply, so its caller knows nothing ran. After it goes out, the answer is the
// leader's, or none.
func (s *Service) leaderCall(ctx context.Context, host string, relay *wire.UserConnectorRelay) (wire.UserConnectorReply, error) {
	return s.relayToLeader(ctx, host, &relay.Deliver, wire.CallProjectsLeaderUserCall.Name, func(call *wire.UserConnectorCall) (string, wire.UserConnectorRefusalReason) {
		return s.userCallRefusal(ctx, host, call)
	})
}

// leaderRead is projects/leaderRead from host (#10628): a sealed read of a platform connector for
// the project leader. The project's own route and the caller's Allow level from projects/checkAction
// authorise it, not an owner's grant. Like leaderCall it reads routing members only, and never
// sends a read twice.
func (s *Service) leaderRead(ctx context.Context, host string, relay *wire.PlatformReadRelay) (wire.UserConnectorReply, error) {
	return s.relayToLeader(ctx, host, &relay.Deliver, wire.CallProjectsLeaderPlatformRead.Name, func(call *wire.UserConnectorCall) (string, wire.UserConnectorRefusalReason) {
		return s.platformReadRefusal(ctx, host, call, &relay.Check)
	})
}

// relayToLeader checks that deliver is a signed method request for one call, asks refuse whether
// it may go, and hands it to the leader as it came. A refusal is an unavailable reply and a reason
// to record; a call that went out and was not answered is unknown.
func (s *Service) relayToLeader(ctx context.Context, host string, deliver *wire.LockDelivery, method string,
	refuse func(*wire.UserConnectorCall) (string, wire.UserConnectorRefusalReason)) (wire.UserConnectorReply, error) {
	if deliver.Method != method || len(deliver.Params) > userCallParamsMost {
		return wire.UserConnectorReply{}, fail(invalidParams, "Give a signed %s request.", method)
	}
	var call wire.UserConnectorCall
	if err := json.Unmarshal([]byte(deliver.Params), &call); err != nil || call.Request == "" {
		return wire.UserConnectorReply{}, fail(invalidParams, "The signed call does not read.")
	}
	if why, reason := refuse(&call); why != "" {
		s.recordRelayRefusal(ctx, host, &call, reason)
		return userCallUnavailable(call.Request, why), nil
	}
	if !s.router.Holds(call.Leader) {
		s.recordRelayRefusal(ctx, host, &call, wire.UserConnectorRefusalReasonLeaderOffline)
		return userCallUnavailable(call.Request, "The project leader machine is offline."), nil
	}
	// No client: the leader's own channel, as for the machines' other signed requests.
	reply := s.router.DeliverSigned(*deliver, records.NewUUID(), "unknown", call.Leader, userCallPatience)
	if reply == nil {
		// It may have gone out. The relay does not send it again.
		msg := "The leader machine did not answer in time, so the tool may have run. Do not send it again under a new key."
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusUnknown, Message: &msg}, nil //nolint:nilerr // the call went out: the outcome is unknown, which is an answer
	}
	if len(reply.Error) > 0 {
		var refusal RPCError
		_ = json.Unmarshal(reply.Error, &refusal)
		// The leader's lock refused the request before it read it: nothing started.
		return userCallUnavailable(call.Request, "The leader machine refused the call: "+refusal.Message), nil
	}
	var answer wire.UserConnectorReply
	if err := json.Unmarshal(reply.Result, &answer); err != nil || answer.Request != call.Request {
		msg := "The leader machine's answer did not read, so the tool may have run."
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusUnknown, Message: &msg}, nil //nolint:nilerr // the call went out: the outcome is unknown, which is an answer
	}
	return answer, nil
}

// platformReadRefusal is why host may not send call as a platform connector read, or "", and the
// reason to record. The caller is a machine with a folder in the project; the project has a current
// leader that is the call's machine and generation; the check names the call's project and
// connector, carries no write, and the caller's level for it is Allow (Ask and Off refuse: a read
// waits for no approval). The leader checks all of it again.
func (s *Service) platformReadRefusal(ctx context.Context, host string, call *wire.UserConnectorCall, check *wire.ConnectorActionCheck) (string, wire.UserConnectorRefusalReason) {
	if call.Caller != host {
		return "The call names another machine as its caller.", wire.UserConnectorRefusalReasonNotAllowed
	}
	if call.Grant != "" || check.Project != call.Scope.ProjectId || check.Connector != call.Connector || check.Action.Operation.Writes {
		return "The read does not match the action it was checked under.", wire.UserConnectorRefusalReasonNotAllowed
	}
	project, err := s.readEventProject(ctx, call.Scope.ProjectId)
	if err != nil {
		return "The project could not be read.", ""
	}
	if project == nil || project.Events == nil || project.Events.Organisation != call.Scope.OrganisationId {
		return "This machine cannot read the project's connectors.", wire.UserConnectorRefusalReasonNotAllowed
	}
	if why, reason := userLeaseRefusal(project.Events, call, s.now()); why != "" {
		return why, reason
	}
	level, err := s.checkProjectConnectorAction(ctx, host, check)
	if err != nil || level != wire.ConnectorToolLevelAllow {
		return "The project does not allow this machine to read this connector.", wire.UserConnectorRefusalReasonNotAllowed
	}
	return "", ""
}

// recordRelayRefusal keeps why the relay did not send a call to the leader (#10310), in the list
// the leader's own refusals use. It is best effort: the caller already has its answer. Only a
// machine of the project owner is recorded, which recordUserConnectorRefusal checks, and the record
// holds the connector and the reason, never the sealed call. The tool stays sealed to the relay.
func (s *Service) recordRelayRefusal(ctx context.Context, host string, call *wire.UserConnectorCall, reason wire.UserConnectorRefusalReason) {
	if reason == "" {
		return
	}
	_ = s.recordUserConnectorRefusal(ctx, host, &wire.UserConnectorRefusalSet{Project: call.Scope.ProjectId, Connector: call.Connector, Reason: reason})
}

// userCallRefusal is why host may not send call, or "", and the reason to record for it, or "" when
// the project is not known well enough to keep one. The caller is a machine of the project
// owner that has a folder in the project; the call names the lease's machine and generation and a
// grant that is still in the project's record for that connector and leader.
func (s *Service) userCallRefusal(ctx context.Context, host string, call *wire.UserConnectorCall) (string, wire.UserConnectorRefusalReason) {
	if call.Caller != host {
		return "The call names another machine as its caller.", wire.UserConnectorRefusalReasonNotAllowed
	}
	project, err := s.readEventProject(ctx, call.Scope.ProjectId)
	if err != nil {
		return "The project could not be read.", ""
	}
	if project == nil || project.Events == nil || !s.canCallProjectConnectors(host, project, call) {
		return "This machine cannot call the project's connectors.", wire.UserConnectorRefusalReasonNotAllowed
	}
	folders, err := s.eventFoldersOnHost(ctx, host)
	if err != nil || !folders[project.ID] {
		return "This machine has no folder in the project.", wire.UserConnectorRefusalReasonNotAllowed
	}
	return userCallRoute(project.Events, call, s.now())
}

// canCallProjectConnectors says host may send call: a machine of the project's owner, or a machine
// that the owner's grant names for another member (#10248). The leader checks the key again.
func (s *Service) canCallProjectConnectors(host string, project *records.Project, call *wire.UserConnectorCall) bool {
	if s.canHearProjectEvents(host, project, call.Scope.OrganisationId) {
		return true
	}
	person := s.ownerOf(host)
	if person == "" || s.suspended(person) || project.Events == nil || project.Events.Organisation != call.Scope.OrganisationId {
		return false
	}
	return slices.ContainsFunc(project.Events.UserGrants, func(g wire.UserConnectorGrant) bool {
		return g.ID == call.Grant && slices.ContainsFunc(g.Members, func(m wire.UserConnectorMember) bool {
			return m.Machine == host && m.Person == person
		})
	})
}

// userCallRoute is why call may not go to the leader the project's record names, or "": the lease
// is current and is the call's machine and generation, and the grant is still in the record for that
// connector and leader. A revoked grant is gone from the record, so a call that waits for it stops.
func userCallRoute(state *records.ProjectEventState, call *wire.UserConnectorCall, now time.Time) (string, wire.UserConnectorRefusalReason) {
	if why, reason := userLeaseRefusal(state, call, now); why != "" {
		return why, reason
	}
	granted := slices.ContainsFunc(state.UserGrants, func(g wire.UserConnectorGrant) bool {
		return g.ID == call.Grant && g.Connector == call.Connector && g.Leader.Machine == call.Leader &&
			g.Scope == call.Scope && (g.Expires == nil || now.Before(g.Expires.Time()))
	})
	if !granted {
		return "The owner has no grant for this call.", wire.UserConnectorRefusalReasonNoGrant
	}
	return "", ""
}

// userLeaseRefusal is why call may not go to the leader the project's record names, or "": the
// lease is current and is the call's machine and generation.
func userLeaseRefusal(state *records.ProjectEventState, call *wire.UserConnectorCall, now time.Time) (string, wire.UserConnectorRefusalReason) {
	lease := state.Lease
	if lease == nil || lease.Machine == "" || !now.Before(lease.ExpiresAt) {
		return "The project has no leader machine.", wire.UserConnectorRefusalReasonNoLeader
	}
	if lease.Machine != call.Leader || lease.Generation != call.Generation {
		return "The project leader changed.", wire.UserConnectorRefusalReasonWrongLeader
	}
	return "", ""
}
