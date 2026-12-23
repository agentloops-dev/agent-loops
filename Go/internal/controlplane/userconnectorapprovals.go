package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Call approvals for a user connector (#10284, specs/10129-connector-levels). When the effective
// policy for a tool is Ask, the project leader writes a pending approval here (caller, tool and
// destination, no arguments), holds the call until it is decided, and marks it used or expired.
// The leader cannot approve or deny: a decision is the owner's (#10285). Each approval is for one
// call, and its ID is that call's ID, so a decision cannot be used for another call.

// The statuses of a call approval (the schema's enum).
const (
	callApprovalPending  = "pending"
	callApprovalApproved = "approved"
	callApprovalDenied   = "denied"
	callApprovalUsed     = "used"
	callApprovalExpired  = "expired"
)

// recordCallApprovalFrom reads the request of projects/recordCallApproval and records it.
func (s *Service) recordCallApprovalFrom(ctx context.Context, host string, params json.RawMessage) (any, error) {
	record, err := require[wire.UserConnectorCallApprovalRecord](params, "UserConnectorCallApprovalRecord")
	if err != nil {
		return nil, err
	}
	return s.recordCallApproval(ctx, host, &record)
}

// recordCallApproval is projects/recordCallApproval from host, a machine of the project's owner.
func (s *Service) recordCallApproval(ctx context.Context, host string, request *wire.UserConnectorCallApprovalRecord) (wire.UserConnectorCallApproval, error) {
	var stored wire.UserConnectorCallApproval
	a := &request.Approval
	if !wire.ValidProjectID(request.Project) || !userCallApprovalShape(a) {
		return stored, fail(invalidParams, "Give the project and a call approval with its call ID, connector, caller and tool.")
	}
	err := store.RetryConflicts(5, errors.New("project call approvals changed during the write"), func() error {
		_, err := s.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if project == nil || project.Events == nil || !s.canHearProjectEvents(host, project, project.Events.Organisation) {
				return nil, fail(notInProject, "This machine cannot record call approvals for the project.")
			}
			state := *project.Events
			if lease := state.Lease; lease == nil || lease.Machine != host || !s.now().Before(lease.ExpiresAt) {
				return nil, fail(notInProject, "Only the project leader machine records call approvals.")
			}
			next, change, err := changeCallApproval(&state, project.Owner, a)
			if err != nil {
				return nil, err
			}
			stored = *next
			if !change {
				return nil, nil
			}
			out := *project
			out.Events = &state
			return &out, nil
		})
		return err
	})
	return stored, err
}

func userCallApprovalShape(a *wire.UserConnectorCallApproval) bool {
	for _, v := range []string{a.ID, a.Connector, a.Caller, a.Operation} {
		if v == "" || len(v) > userGrantFieldBytesMost || strings.ContainsAny(v, "\n\r\x00") {
			return false
		}
	}
	return a.Destination == nil || len(*a.Destination) <= userGrantFieldBytesMost && !strings.ContainsAny(*a.Destination, "\n\r\x00")
}

// changeCallApproval puts a into state, as the leader may: a new approval is pending, and a
// pending one expires, and an approved one is used or expires. Anything else leaves the record as
// it is and answers with it. change is false then.
func changeCallApproval(state *records.ProjectEventState, owner string, a *wire.UserConnectorCallApproval) (stored *wire.UserConnectorCallApproval, change bool, err error) {
	i := slices.IndexFunc(state.UserCallApprovals, func(x wire.UserConnectorCallApproval) bool { return x.ID == a.ID })
	if i >= 0 {
		have := state.UserCallApprovals[i]
		if have.Connector != a.Connector || have.Caller != a.Caller || have.Operation != a.Operation {
			return nil, false, fail(invalidParams, "This approval is for another call.")
		}
		allowed := (have.Status == callApprovalPending && a.Status == callApprovalExpired) ||
			(have.Status == callApprovalApproved &&
				(a.Status == callApprovalUsed || a.Status == callApprovalExpired))
		if !allowed {
			return &have, false, nil
		}
		have.Status = a.Status
		state.UserCallApprovals = slices.Clone(state.UserCallApprovals)
		state.UserCallApprovals[i] = have
		return &have, true, nil
	}
	if a.Status != callApprovalPending {
		return nil, false, fail(invalidParams, "A new call approval is pending.")
	}
	// Only a call that a current grant covers needs an approval; user connectors serve their owner alone.
	covered := a.Caller == owner && slices.ContainsFunc(state.UserGrants, func(g wire.UserConnectorGrant) bool {
		return g.Connector == a.Connector && slices.Contains(g.Callers, a.Caller) && slices.Contains(g.Operations, a.Operation)
	})
	if !covered {
		return nil, false, fail(invalidParams, "No grant covers this connector, caller and tool.")
	}
	add := *a
	add.Decided = nil
	list := append(slices.Clone(state.UserCallApprovals), add)
	if len(list) > userCallApprovalsMost {
		list = list[len(list)-userCallApprovalsMost:]
	}
	state.UserCallApprovals = list
	return &add, true, nil
}

// decideUserCall is projects/decideUserCall (#10285): the project owner approves or denies one
// pending call approval. The route is the owner's client alone (callerPerson), and a machine
// reaches only recordCallApproval, so a session cannot decide its own call. Only a pending
// approval takes a decision, once, and an approval past the leader's wait is expired already.
func (s *Service) decideUserCall(ctx context.Context, owner string, request *wire.UserConnectorCallDecision) (wire.UserConnectorGrants, error) {
	var answer wire.UserConnectorGrants
	if !wire.ValidProjectID(request.Project) || request.ID == "" || len(request.ID) > userGrantFieldBytesMost ||
		(request.Decision != callApprovalApproved && request.Decision != callApprovalDenied) {
		return answer, fail(invalidParams, "Give the project, the call approval's ID and approved or denied.")
	}
	err := store.RetryConflicts(5, errors.New("project call approvals changed during the decision"), func() error {
		project, err := s.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if project == nil || project.Events == nil || !s.canEditProjectConnectors(project, owner, false) {
				return nil, fail(notInProject, "Only the project owner can decide a call approval.")
			}
			state := *project.Events
			if err := decideCallApproval(&state, request, s.now()); err != nil {
				return nil, err
			}
			out := *project
			out.Events = &state
			return &out, nil
		})
		if err == nil && project != nil {
			answer = s.userConnectorGrants(project)
		}
		return err
	})
	return answer, err
}

// decideCallApproval puts the owner's decision on a pending approval in state, once.
func decideCallApproval(state *records.ProjectEventState, request *wire.UserConnectorCallDecision, now time.Time) error {
	i := slices.IndexFunc(state.UserCallApprovals, func(x wire.UserConnectorCallApproval) bool { return x.ID == request.ID })
	if i < 0 {
		return fail(invalidParams, "No call approval has this ID.")
	}
	have := state.UserCallApprovals[i]
	if have.Status != callApprovalPending {
		return fail(invalidParams, "This call approval is %s, so it cannot be decided.", have.Status)
	}
	have.Status = request.Decision
	decided := wire.DateOf(now)
	have.Decided = &decided
	state.UserCallApprovals = slices.Clone(state.UserCallApprovals)
	state.UserCallApprovals[i] = have
	return nil
}
