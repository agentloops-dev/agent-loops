package controlplane

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// MachineGroupProvider reads pages through the machine that carries the provider.
type MachineGroupProvider interface {
	ListGroups(ctx context.Context, owner string, provider wire.ProviderID, cursor string) (wire.ProviderGroupsPage, error)
	ListGroupMembers(ctx context.Context, owner string, provider wire.ProviderID, providerGroup, cursor string) (wire.ProviderGroupMembersPage, error)
}

// MachineGroupHistoryProvider reads live scaling history from a provider that offers it.
type MachineGroupHistoryProvider interface {
	GroupHistory(ctx context.Context, owner string, provider wire.ProviderID, providerGroup, cursor string) (wire.MachineGroupHistory, error)
}

// MachineGroupInstaller runs an approved member install on the provider's carrying machine
// (#7971), and says which machine that is, so each one runs at most a few at a time.
type MachineGroupInstaller interface {
	GroupCarrier(provider wire.ProviderID) string
	InstallGroupMember(ctx context.Context, owner string, provider wire.ProviderID, destination, name, code string, noRuntimes bool) error
}

func groupSummary(g records.MachineGroupRecord) wire.MachineGroupSummary {
	summary := wire.MachineGroupSummary{
		ID: g.ID, Name: g.Name, Provider: g.Provider, ProviderGroup: g.ProviderGroup,
		Owner: g.Owner, Environment: g.Environment, Install: g.Install, Rev: g.Rev,
		ListedAt: g.ListedAt, ListProblem: g.ListProblem, Desired: g.Desired, Min: g.Min, Max: g.Max,
		Forgotten: g.Forgotten, ForgottenAt: g.ForgottenAt, MemberCount: int64(len(g.Members)),
	}
	for _, member := range g.Members {
		if member.Machine != nil {
			summary.MachineCount++
		}
	}
	return summary
}

func (s *Service) canSeeMachineGroup(person string, group records.MachineGroupRecord) bool {
	return group.Owner == person || s.isAdmin(person)
}

func (s *Service) machineGroupChanged(group records.MachineGroupRecord) {
	s.setGroupView(group)
	summary := groupSummary(group)
	s.router.BroadcastControlEach(wire.NotifyControlMachineGroupChanged.Name, func(person string) any {
		if s.canSeeMachineGroup(person, group) {
			return summary
		}
		return nil
	})
}

func (m *Methods) listMachineGroups(ctx context.Context, query wire.MachineGroupListQuery, person string) ([]wire.MachineGroupSummary, error) {
	if query.Environment != nil && !records.ValidMachineEnvironment(*query.Environment) {
		return nil, fail(invalidParams, "Choose development, test, staging or production.")
	}
	groups, err := m.s.machineGroups.List(ctx)
	if err != nil {
		return nil, fail(storeUnavailable, "The machine groups could not be read.")
	}
	out := make([]wire.MachineGroupSummary, 0, len(groups))
	for _, group := range groups {
		if m.s.canSeeMachineGroup(person, group) &&
			(query.Provider == nil || group.Provider == *query.Provider) &&
			(query.Environment == nil || group.Environment == *query.Environment) {
			out = append(out, groupSummary(group))
		}
	}
	return out, nil
}

func (m *Methods) machineGroupFor(ctx context.Context, id, person string) (*records.MachineGroupRecord, error) {
	group, err := m.s.machineGroups.Get(ctx, id)
	if err != nil {
		return nil, fail(storeUnavailable, "The machine group could not be read.")
	}
	if group == nil || !m.s.canSeeMachineGroup(person, *group) {
		return nil, fail(invalidParams, "There is no machine group with that ID.")
	}
	return group, nil
}

func machineGroupPage(group wire.MachineGroup, cursor *string, limit *int64) (wire.MachineGroup, error) {
	const maxPage = 100
	size := maxPage
	if limit != nil {
		if *limit < 1 || *limit > maxPage {
			return wire.MachineGroup{}, fail(invalidParams, "Choose a page size from 1 to 100.")
		}
		size = int(*limit)
	}
	offset, err := pageOffset(cursor)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	start := min(offset, len(group.Members))
	end := min(start+size, len(group.Members))
	if end < len(group.Members) {
		group.Next = new(pageCursor(end))
	}
	group.Members = group.Members[start:end]
	return group, nil
}

func (m *Methods) machineGroupMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	person := m.callerPerson(from)
	switch method {
	case "machineGroups/list":
		query, err := require[wire.MachineGroupListQuery](params, "MachineGroupListQuery")
		if err != nil {
			return nil, err
		}
		return m.listMachineGroups(ctx, query, person)
	case "machineGroups/get":
		query, err := require[wire.MachineGroupGet](params, "MachineGroupGet")
		if err != nil {
			return nil, err
		}
		group, err := m.machineGroupFor(ctx, query.ID, person)
		if err != nil {
			return nil, err
		}
		return machineGroupPage(group.MachineGroup, query.Cursor, query.Limit)
	case "machineGroups/set":
		request, err := require[wire.MachineGroupSet](params, "MachineGroupSet")
		if err != nil {
			return nil, err
		}
		return m.setMachineGroup(ctx, request, person)
	case "machineGroups/discover":
		request, err := require[wire.MachineGroupDiscover](params, "MachineGroupDiscover")
		if err != nil {
			return nil, err
		}
		return m.discoverMachineGroups(ctx, request, person)
	case "machineGroups/register":
		request, err := require[wire.MachineGroupRegister](params, "MachineGroupRegister")
		if err != nil {
			return nil, err
		}
		return m.registerMachineGroup(ctx, request, person)
	case "machineGroups/refresh":
		request, err := require[wire.MachineGroupRequest](params, "MachineGroupRequest")
		if err != nil {
			return nil, err
		}
		return m.refreshMachineGroup(ctx, request.ID, person)
	case "machineGroups/history":
		query, err := require[wire.MachineGroupHistoryQuery](params, "MachineGroupHistoryQuery")
		if err != nil {
			return nil, err
		}
		return m.machineGroupHistory(ctx, query, person)
	case "machineGroups/linkMember":
		request, err := require[wire.MachineGroupLinkMember](params, "MachineGroupLinkMember")
		if err != nil {
			return nil, err
		}
		return m.linkMachineGroupMember(ctx, request, person)
	case "machineGroups/remove":
		request, err := require[wire.MachineGroupRemove](params, "MachineGroupRemove")
		if err != nil {
			return nil, err
		}
		return m.removeMachineGroup(ctx, request, person, from)
	case "machineGroups/approveInstall":
		request, err := require[wire.MachineGroupApproveInstall](params, "MachineGroupApproveInstall")
		if err != nil {
			return nil, err
		}
		return m.approveMachineGroupInstall(ctx, request, person)
	case "machineGroups/stopInstall":
		request, err := require[wire.MachineGroupRevision](params, "MachineGroupRevision")
		if err != nil {
			return nil, err
		}
		return m.stopMachineGroupInstall(ctx, request, person)
	case "machineGroups/installAgain":
		request, err := require[wire.MachineGroupInstallAgain](params, "MachineGroupInstallAgain")
		if err != nil {
			return nil, err
		}
		return m.installMachineGroupMemberAgain(ctx, request, person)
	default:
		return nil, notFound(method)
	}
}

func (m *Methods) setMachineGroup(ctx context.Context, request wire.MachineGroupSet, person string) (any, error) {
	group, err := m.machineGroupFor(ctx, request.ID, person)
	if err != nil {
		return nil, err
	}
	if request.Rev <= 0 || request.Rev != group.Rev {
		return nil, fail(invalidParams, "This group changed. Look at it again.")
	}
	if request.Name != nil {
		group.Name = *request.Name
	}
	environmentChanged := request.Environment != nil && *request.Environment != group.Environment
	if environmentChanged {
		if !records.ValidMachineEnvironment(*request.Environment) {
			return nil, fail(invalidParams, "Choose development, test, staging or production.")
		}
		if err := m.s.confirmGroupEnvironment(ctx, group.ID, deref(request.ConfirmRunning)); err != nil {
			return nil, err
		}
		group.Environment = *request.Environment
	}
	saved, err := m.s.machineGroups.Put(ctx, *group, request.Rev)
	if errors.Is(err, records.ErrMachineGroupChanged) || errors.Is(err, records.ErrMachineGroupMissing) {
		return nil, fail(invalidParams, "This group changed. Look at it again.")
	}
	var refusal records.MachineGroupRefusal
	if errors.As(err, &refusal) {
		return nil, fail(invalidParams, "%s", refusal)
	}
	if err != nil {
		return nil, fail(storeUnavailable, "The machine group could not be saved.")
	}
	if environmentChanged {
		m.s.updateMachineGroupEnvironment(ctx, saved.ID)
		m.s.announce("machineGroupEnvironmentChanged", saved.ID, person)
	}
	m.s.machineGroupChanged(*saved)
	return saved.MachineGroup, nil
}

func (m *Methods) machineGroupLabel(host records.MachineRecord) string {
	if host.Group == nil {
		return ""
	}
	group, err := m.s.machineGroups.Get(context.Background(), *host.Group)
	if err != nil || group == nil || group.Owner != m.s.ownerOf(host.ID) {
		return ""
	}
	return group.Name
}
