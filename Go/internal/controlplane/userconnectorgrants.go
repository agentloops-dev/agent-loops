package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// User connector grants (#10232, specs/10129-connector-levels, "Recipient and call
// authorisation"). The owner approves one grant for a user connector on the project leader
// machine: the project, the connector's entry revision, the callers, the tools and the leader's
// key. The machines check the owner's signature against their own lock (internal/userconnector),
// so the control plane keeps the grant and orders its revocation, and cannot make one up. A
// grant holds no credential.

const (
	projectUserGrantsMost     = 16
	userGrantOperationsMost   = 32
	userGrantCallersMost      = 8
	userGrantMembersMost      = 16
	userGrantDestinationsMost = 32
	userGrantFieldBytesMost   = 256
	userGrantKeyBytes         = 65
	userGrantSignatureBytes   = 64
	userGrantDigestBytesMost  = 128
	// userRefusalsMost and userRefusalsLife bound the refusals a project keeps (#10276).
	userRefusalsMost      = 64
	userRefusalsLife      = 90 * 24 * time.Hour
	userCallApprovalsMost = 50
)

func (m *Methods) userConnectorGrantMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	owner := m.callerPerson(from)
	if method == wire.CallProjectsSetUserGrant.Name {
		request, err := require[wire.UserConnectorGrantSet](params, "UserConnectorGrantSet")
		if err != nil {
			return nil, err
		}
		return m.s.setUserConnectorGrant(ctx, owner, &request)
	}
	if method == wire.CallProjectsDecideUserCall.Name {
		request, err := require[wire.UserConnectorCallDecision](params, "UserConnectorCallDecision")
		if err != nil {
			return nil, err
		}
		return m.s.decideUserCall(ctx, owner, &request)
	}
	project, err := m.s.ownedGrantProject(ctx, params, owner)
	if err != nil {
		return nil, err
	}
	return m.s.userConnectorGrants(project), nil
}

// userConnectorGrants is the project's grants with its leader as the lease holds it now. A
// lease that ended names no leader: a call has nowhere to go.
func (s *Service) userConnectorGrants(project *records.Project) wire.UserConnectorGrants {
	out := wire.UserConnectorGrants{Grants: []wire.UserConnectorGrant{}}
	if project.Events == nil {
		return out
	}
	state := project.Events
	out.Revision = state.GrantRevision
	out.Grants = append(out.Grants, state.UserGrants...)
	cutoff := s.now().Add(-userRefusalsLife)
	for _, r := range state.UserRefusals {
		if r.At.Time().After(cutoff) {
			out.Refusals = append(out.Refusals, r)
		}
	}
	approvals := state.UserCallApprovals
	if len(approvals) > userCallApprovalsMost {
		approvals = approvals[len(approvals)-userCallApprovalsMost:]
	}
	out.Approvals = slices.Clone(approvals)
	out.Scope = &wire.ProjectDeliveryScope{OrganisationId: state.Organisation, ProjectId: project.ID}
	if lease := state.Lease; lease != nil && lease.Machine != "" && s.now().Before(lease.ExpiresAt) {
		out.Leader = &wire.UserConnectorLease{Machine: lease.Machine, Generation: lease.Generation, ExpiresAt: wire.DateOf(lease.ExpiresAt)}
	}
	return out
}

func (s *Service) setUserConnectorGrant(ctx context.Context, owner string, request *wire.UserConnectorGrantSet) (wire.UserConnectorGrants, error) {
	var answer wire.UserConnectorGrants
	if !wire.ValidProjectID(request.Project) || !records.IsUUID(request.ID) || request.Revision < 0 {
		return answer, fail(invalidParams, "Give the project, grant ID and current grants revision.")
	}
	err := store.RetryConflicts(5, errors.New("project user connector grants changed during approval"), func() error {
		project, err := s.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if !s.canEditProjectConnectors(project, owner, false) || project.Events == nil {
				return nil, fail(notInProject, "Only the project owner can change its user connector grants.")
			}
			answer = s.userConnectorGrants(project)
			return s.changeUserConnectorGrant(ctx, project, request)
		})
		if err == nil && project != nil {
			answer = s.userConnectorGrants(project)
		}
		return err
	})
	return answer, err
}

func (s *Service) changeUserConnectorGrant(ctx context.Context, project *records.Project, request *wire.UserConnectorGrantSet) (*records.Project, error) {
	state := *project.Events
	if state.GrantRevision != request.Revision {
		return nil, fail(invalidParams, "Refresh the connector grants before making this change.")
	}
	index := slices.IndexFunc(state.UserGrants, func(g wire.UserConnectorGrant) bool { return g.ID == request.ID })
	if request.Grant == nil {
		if index < 0 {
			return nil, nil
		}
		state.UserGrants = slices.Delete(slices.Clone(state.UserGrants), index, index+1)
	} else {
		if index >= 0 && reflect.DeepEqual(&state.UserGrants[index], request.Grant) {
			return nil, nil
		}
		if index >= 0 || len(state.UserGrants) >= projectUserGrantsMost {
			return nil, fail(invalidParams, "Use a new grant ID and keep at most %d user connector grants in the project.", projectUserGrantsMost)
		}
		if err := s.validateUserConnectorGrant(ctx, project, request); err != nil {
			return nil, err
		}
		state.UserGrants = append(slices.Clone(state.UserGrants), *request.Grant)
	}
	state.GrantRevision++
	next := *project
	next.Events = &state
	return &next, nil
}

// validateUserConnectorGrant keeps a malformed grant out of the record. It does not check the
// owner's signature: that needs the owner's lock, which each machine holds and this service
// does not. A machine takes only a grant that its lock's key signed.
func (s *Service) validateUserConnectorGrant(ctx context.Context, project *records.Project, request *wire.UserConnectorGrantSet) error {
	if err := s.userConnectorGrantShape(project, request); err != nil {
		return err
	}
	g := request.Grant
	if s.ownerOf(g.Leader.Machine) != project.Owner {
		return fail(invalidParams, "The leader machine is not the owner's.")
	}
	folders, err := s.eventFoldersOnHost(ctx, g.Leader.Machine)
	if err != nil {
		return err
	}
	if !folders[project.ID] {
		return fail(invalidParams, "The leader machine has no folder in the project.")
	}
	return nil
}

func (s *Service) userConnectorGrantShape(project *records.Project, request *wire.UserConnectorGrantSet) error {
	g := request.Grant
	bad := func(why string) error { return fail(invalidParams, "%s", why) }
	switch {
	case g.ID != request.ID:
		return bad("The grant ID must be the request's.")
	case g.Scope.ProjectId != project.ID || g.Scope.OrganisationId != project.Events.Organisation:
		return bad("The grant names another project.")
	case g.Owner != project.Owner:
		return bad("Only the project owner is a connector's owner.")
	case g.Connector == "" || g.Revision == "" || len(g.Connector) > userGrantFieldBytesMost || len(g.Revision) > userGrantDigestBytesMost:
		return bad("Name the connector and its entry revision.")
	case len(g.Callers) == 0 || len(g.Callers) > userGrantCallersMost || len(g.Operations) == 0 || len(g.Operations) > userGrantOperationsMost:
		return bad("Name the callers and the tools to allow.")
	case g.Expires != nil && !s.now().Before(g.Expires.Time()):
		return bad("The grant has expired.")
	case len(g.Leader.Key) != userGrantKeyBytes || len(g.Approval.Key) != userGrantKeyBytes || len(g.Approval.Sig) != userGrantSignatureBytes:
		return bad("Give the leader's key and the owner's approval.")
	}
	if err := s.userConnectorGrantMembers(project, g); err != nil {
		return err
	}
	if len(g.Destinations) > userGrantDestinationsMost {
		return bad("Name at most 32 destinations.")
	}
	for _, d := range g.Destinations {
		if !userconnector.DestinationValid(d) {
			return bad("A destination is not sentry:<organisation>, sentry:<organisation>/<project> or betterstack:<monitor id>.")
		}
	}
	for _, name := range append(slices.Clone(g.Operations), g.Connector) {
		if name == "" || len(name) > userGrantFieldBytesMost || strings.ContainsAny(name, "\n\r\x00") {
			return bad("A tool or connector name is empty, too long or not a name.")
		}
	}
	return nil
}

// userConnectorGrantMembers checks the machines of the callers other than the owner (#10248). The
// owner's own sessions come from machines of the owner's lock. Another caller's machine is in no
// lock of the owner, so the grant names its key, and the owner's signature is what makes the
// leader trust it. Each caller other than the owner needs at least one machine, each machine is
// a machine that person owns, and each key is a P-256 key.
func (s *Service) userConnectorGrantMembers(project *records.Project, g *wire.UserConnectorGrant) error {
	bad := func(why string) error { return fail(invalidParams, "%s", why) }
	if len(g.Members) > userGrantMembersMost {
		return bad("Name at most 16 machines of other members.")
	}
	named := map[string]bool{}
	for i := range g.Members {
		m := &g.Members[i]
		switch {
		case m.Person == "" || m.Person == project.Owner || !slices.Contains(g.Callers, m.Person):
			return bad("A machine of another member names a caller who is not the owner.")
		case s.ownerOf(m.Machine) != m.Person:
			return bad("A machine named in the grant is not its caller's.")
		case len(m.Key) != userGrantKeyBytes || len(m.SealingKey) != userGrantKeyBytes:
			return bad("Give each member machine's key and sealing key.")
		}
		named[m.Person] = true
	}
	for _, caller := range g.Callers {
		if caller != project.Owner && !named[caller] {
			return bad("Name a machine and its keys for each caller other than the owner.")
		}
	}
	return nil
}

// recordUserConnectorRefusal keeps why the leader refused a call (#10276). Only the project's
// leader machine may say so, and a record holds a reason, never a call's contents. The list
// keeps the newest userRefusalsMost and drops what is older than userRefusalsLife.
func (s *Service) recordUserConnectorRefusal(ctx context.Context, host string, request *wire.UserConnectorRefusalSet) error {
	if !wire.ValidProjectID(request.Project) || request.Connector == "" || len(request.Connector) > userGrantFieldBytesMost ||
		len(deref(request.Tool)) > userGrantFieldBytesMost || strings.ContainsAny(request.Connector+deref(request.Tool), "\n\r\x00") {
		return fail(invalidParams, "Name the project, the connector and the reason.")
	}
	switch request.Reason {
	case wire.UserConnectorRefusalReasonEnded, wire.UserConnectorRefusalReasonWrongLeader, wire.UserConnectorRefusalReasonNotAllowed,
		wire.UserConnectorRefusalReasonNoGrant, wire.UserConnectorRefusalReasonOther,
		wire.UserConnectorRefusalReasonNoLeader, wire.UserConnectorRefusalReasonLeaderOffline, wire.UserConnectorRefusalReasonNoCredential:
	default:
		return fail(invalidParams, "Name the project, the connector and the reason.")
	}
	return store.RetryConflicts(5, errors.New("project user connector refusals changed"), func() error {
		_, err := s.records.ChangeProject(ctx, request.Project, func(project *records.Project) (*records.Project, error) {
			if project.Events == nil || s.ownerOf(host) != project.Owner {
				return nil, fail(notInProject, "Only a machine of the project owner can record a refusal.")
			}
			next := withUserRefusal(project, s.now(), request)
			return next, nil
		})
		return err
	})
}

// withUserRefusal is project with the refusal first in its list, which keeps the newest
// userRefusalsMost and nothing older than userRefusalsLife.
func withUserRefusal(project *records.Project, now time.Time, request *wire.UserConnectorRefusalSet) *records.Project {
	state := *project.Events
	kept := []wire.UserConnectorRefusal{{At: wire.DateOf(now), Connector: request.Connector, Tool: request.Tool, Reason: request.Reason}}
	for _, r := range state.UserRefusals {
		if len(kept) < userRefusalsMost && r.At.Time().After(now.Add(-userRefusalsLife)) {
			kept = append(kept, r)
		}
	}
	state.UserRefusals = kept
	next := *project
	next.Events = &state
	return &next
}
