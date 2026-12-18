package controlplane

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine groups (#7970): discovery, registration, the list loop and the member rules of
// the approved data model (#6840). Only the provider's carrying machine calls the
// provider; a screen reads the stored group.

const (
	// machineGroupsEvery is how often each registered group is listed, as providers are.
	machineGroupsEvery = 5 * time.Minute
	// machineGroupGoneAfter is how far apart two lists without a member must be to remove it.
	machineGroupGoneAfter = 10 * time.Minute
	// machineGroupMemberPages is how many member pages one list reads (200 each, 500 kept).
	machineGroupMemberPages = 3
	machineGroupMembersMost = 500
	// machineGroupPoolPages bounds the provider's pool list (200 a page).
	machineGroupPoolPages = 10
	// machineGroupsShown is how many pools discovery shows; it counts the rest.
	machineGroupsShown = 50
)

// groupProblem is why a list failed, in the words a person reads in listProblem.
type groupProblem string

func (p groupProblem) Error() string { return string(p) }

// errPoolTooLarge is a pool past the group's limit: its members stay as they were.
const errPoolTooLarge = groupProblem("This pool has more than 500 members, the most a machine group can keep.")

// listPools is every pool of the provider that the person can see, by its provider ID.
func (s *Service) listPools(ctx context.Context, person string, provider wire.ProviderID) ([]wire.ProviderMachineGroup, error) {
	if s.groupSource == nil {
		return nil, s.providersOff()
	}
	var pools []wire.ProviderMachineGroup
	cursor := ""
	for range machineGroupPoolPages {
		page, err := s.groupSource.ListGroups(ctx, person, provider, cursor)
		if err != nil {
			return nil, err
		}
		pools = append(pools, page.Groups...)
		if page.Next == nil {
			return pools, nil
		}
		cursor = *page.Next
	}
	return nil, groupProblem("The provider lists more pools than Agent Loops reads.")
}

// listMembers is a pool's whole member list, or an error: a list that ends early is never
// taken as the whole.
func (s *Service) listMembers(ctx context.Context, person string, provider wire.ProviderID, pool string) ([]wire.MachineInfo, error) {
	var members []wire.MachineInfo
	cursor := ""
	for range machineGroupMemberPages {
		page, err := s.groupSource.ListGroupMembers(ctx, person, provider, pool, cursor)
		if err != nil {
			return nil, err
		}
		members = append(members, page.Members...)
		if len(members) > machineGroupMembersMost {
			return nil, errPoolTooLarge
		}
		if page.Next == nil {
			return members, nil
		}
		cursor = *page.Next
	}
	return nil, errPoolTooLarge
}

// discoverMachineGroups is machineGroups/discover: the provider's pools, each marked when
// a group has it already.
func (m *Methods) discoverMachineGroups(ctx context.Context, request wire.MachineGroupDiscover, person string) (wire.MachineGroupDiscovery, error) {
	pools, err := m.s.listPools(ctx, person, request.Provider)
	if err != nil {
		return wire.MachineGroupDiscovery{}, err
	}
	groups, err := m.s.machineGroups.List(ctx)
	if err != nil {
		return wire.MachineGroupDiscovery{}, fail(storeUnavailable, "The machine groups could not be read.")
	}
	registered := map[string]bool{}
	for j := range groups {
		group := &groups[j]
		if group.Provider == request.Provider {
			registered[group.ProviderGroup] = true
		}
	}
	out := wire.MachineGroupDiscovery{Groups: []wire.MachineGroupDiscovered{}}
	for i, pool := range pools {
		if i == machineGroupsShown {
			out.More = new(int64(len(pools) - machineGroupsShown))
			break
		}
		out.Groups = append(out.Groups, wire.MachineGroupDiscovered{ID: pool.ID, Name: pool.Name, State: pool.State,
			Desired: pool.Desired, Min: pool.Min, Max: pool.Max, Registered: registered[pool.ID]})
	}
	return out, nil
}

// registerMachineGroup is machineGroups/register: the person's group of one of the
// provider's pools, listed at once.
func (m *Methods) registerMachineGroup(ctx context.Context, request wire.MachineGroupRegister, person string) (wire.MachineGroup, error) {
	if !records.ValidMachineEnvironment(request.Environment) {
		return wire.MachineGroup{}, fail(invalidParams, "Choose development, test, staging or production.")
	}
	pools, err := m.s.listPools(ctx, person, request.Provider)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	index := slices.IndexFunc(pools, func(pool wire.ProviderMachineGroup) bool { return pool.ID == request.ProviderGroup })
	if index < 0 {
		return wire.MachineGroup{}, fail(invalidParams, "The provider does not list that pool.")
	}
	pool := pools[index]
	name := strings.TrimSpace(deref(request.Name))
	if name == "" {
		name = shortName(pool.Name, 64)
	}
	saved, err := m.s.machineGroups.Put(ctx, records.MachineGroupRecord{MachineGroup: wire.MachineGroup{
		Name: name, Provider: request.Provider, ProviderGroup: pool.ID, Environment: request.Environment,
		Owner: person, Desired: pool.Desired, Min: pool.Min, Max: pool.Max,
	}}, 0)
	if errors.Is(err, records.ErrMachineGroupExists) {
		return wire.MachineGroup{}, fail(invalidParams, "This pool is a machine group already.")
	}
	if err := groupWriteRefusal(err); err != nil {
		return wire.MachineGroup{}, err
	}
	m.s.announce("machineGroupRegistered", saved.ID, person)
	listed, err := m.s.syncMachineGroup(ctx, saved.ID, pools, nil, nil)
	if err != nil || listed == nil {
		m.s.machineGroupChanged(*saved)
		return saved.MachineGroup, nil
	}
	return listed.MachineGroup, nil
}

func groupWriteRefusal(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, records.ErrMachineGroupChanged) || errors.Is(err, records.ErrMachineGroupMissing) {
		return fail(invalidParams, "This group changed. Look at it again.")
	}
	var refusal records.MachineGroupRefusal
	if errors.As(err, &refusal) {
		return fail(invalidParams, "%s", refusal)
	}
	return fail(storeUnavailable, "The machine group could not be saved.")
}

// shortName is at most most runes of name.
func shortName(name string, most int) string {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) <= most {
		return name
	}
	return strings.TrimSpace(string([]rune(name)[:most]))
}

// refreshMachineGroup is machineGroups/refresh: the group listed now.
func (m *Methods) refreshMachineGroup(ctx context.Context, id, person string) (wire.MachineGroup, error) {
	group, err := m.machineGroupFor(ctx, id, person)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	if m.s.groupSource == nil {
		return wire.MachineGroup{}, m.s.providersOff()
	}
	pools, listErr := m.s.listPools(ctx, group.Owner, group.Provider)
	listed, err := m.s.syncMachineGroup(ctx, id, pools, listErr, nil)
	if err != nil {
		return wire.MachineGroup{}, groupWriteRefusal(err)
	}
	if listed == nil {
		return wire.MachineGroup{}, fail(invalidParams, "There is no machine group with that ID.")
	}
	m.s.queueGroupInstalls(ctx, id)
	if now, err := m.s.machineGroups.Get(ctx, id); err == nil && now != nil {
		listed = now
	}
	return machineGroupPage(listed.MachineGroup, nil, nil, machineGroupFilter{})
}

// machineGroupHistory is machineGroups/history: the provider's own scaling events, read
// live and never kept. A provider with no history says so; nothing else needs it.
func (m *Methods) machineGroupHistory(ctx context.Context, query wire.MachineGroupHistoryQuery, person string) (wire.MachineGroupHistory, error) {
	group, err := m.machineGroupFor(ctx, query.ID, person)
	if err != nil {
		return wire.MachineGroupHistory{}, err
	}
	if m.s.groupHistory == nil {
		return wire.MachineGroupHistory{}, fail(invalidParams, "This provider keeps no history for its pools.")
	}
	return m.s.groupHistory.GroupHistory(ctx, group.Owner, group.Provider, group.ProviderGroup, deref(query.Cursor))
}

// syncAllMachineGroups lists every registered group: one pool list for each provider and
// owner, then each group's members.
func (s *Service) syncAllMachineGroups(ctx context.Context) {
	if s.groupSource == nil {
		return
	}
	groups, err := s.machineGroups.List(ctx)
	if err != nil {
		s.log("machine groups: could not read the groups: " + err.Error())
		return
	}
	type source struct {
		provider wire.ProviderID
		owner    string
	}
	type listing struct {
		pools []wire.ProviderMachineGroup
		err   error
	}
	listed := map[source]listing{}
	for i, group := range groups { //nolint:gocritic // rangeValCopy: the loop replaces groups[i] and reads its copy
		key := source{group.Provider, group.Owner}
		got, ok := listed[key]
		if !ok {
			got.pools, got.err = s.listPools(ctx, group.Owner, group.Provider)
			listed[key] = got
		}
		// The groups read once for the whole run, each kept as it is saved, so one run
		// reads each group's record a few times, not once for each other group (#8120).
		saved, err := s.syncMachineGroup(ctx, group.ID, got.pools, got.err, groups)
		if err != nil {
			s.log("machine groups: could not keep the list of " + group.ID + ": " + err.Error())
			continue
		}
		if saved != nil {
			groups[i] = *saved
		}
		s.queueGroupInstalls(ctx, group.ID)
	}
}

// startMachineGroups lists the registered groups on the providers' cadence, while the
// control plane runs.
func (s *Service) startMachineGroups() {
	go s.syncMachineGroupsEvery(machineGroupsEvery)
}

func (s *Service) syncMachineGroupsEvery(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			if s.phase.now() == phaseServing {
				s.syncAllMachineGroups(context.Background())
			}
		}
	}
}

// groupLink is a member's machine that the list found, to join to the group.
type groupLink struct{ machine, member string }

// groupPlan is what one list changes: the members to keep, and the machines to link or
// remove once the group is kept.
type groupPlan struct {
	members   []wire.MachineGroupMember
	link      []groupLink
	gone      []string
	elsewhere map[string]int
}

// syncMachineGroup lists one group and keeps what the list says. pools is the provider's
// pool list, or poolsErr why it failed. A failed or partial list keeps every member as it
// was and says why in listProblem. others is every group as the caller read it, or nil to
// read them here; a retry after a change reads them again.
func (s *Service) syncMachineGroup(ctx context.Context, id string, pools []wire.ProviderMachineGroup, poolsErr error, others []records.MachineGroupRecord) (*records.MachineGroupRecord, error) {
	s.groupList.Lock()
	defer s.groupList.Unlock()
	group, err := s.machineGroups.Get(ctx, id)
	if err != nil || group == nil {
		return nil, err
	}
	var members []wire.MachineInfo
	var pool wire.ProviderMachineGroup
	listErr := poolsErr
	if listErr == nil {
		index := slices.IndexFunc(pools, func(pool wire.ProviderMachineGroup) bool { return pool.ID == group.ProviderGroup })
		if index < 0 {
			listErr = groupProblem("The provider no longer lists this pool.")
		} else {
			pool = pools[index]
			members, listErr = s.listMembers(ctx, group.Owner, group.Provider, group.ProviderGroup)
		}
	}
	s.groupSync.Lock()
	defer s.groupSync.Unlock()
	now := s.now()
	// The owner and provider pool are fixed. Read the group again to keep any changes
	// made while the provider listed its members.
	for attempt := 0; ; attempt++ {
		if group, err = s.machineGroups.Get(ctx, id); err != nil || group == nil {
			return nil, err
		}
		var plan groupPlan
		if listErr != nil {
			group.ListProblem = new(shortWords(failureWords(listErr), 1024))
		} else {
			if others == nil || attempt > 0 {
				if others, err = s.machineGroups.List(ctx); err != nil {
					return nil, err
				}
			}
			plan = s.planMembers(group, members, others, now)
			group.Desired, group.Min, group.Max = pool.Desired, pool.Min, pool.Max
			group.Members, group.ListedAt, group.ListProblem = plan.members, new(wire.DateOf(now)), elsewhereWords(plan.elsewhere)
		}
		saved, err := s.machineGroups.Put(ctx, *group, group.Rev)
		if errors.Is(err, records.ErrMachineGroupChanged) && attempt < 2 {
			continue
		}
		if err != nil {
			return nil, err
		}
		s.applyGroupPlan(ctx, *saved, plan)
		s.machineGroupChanged(*saved)
		return saved, nil
	}
}

func failureWords(err error) string {
	var failure *providers.ProviderFailure
	if errors.As(err, &failure) {
		return failure.Words
	}
	var refused *RPCError
	if errors.As(err, &refused) {
		return refused.Message
	}
	return err.Error()
}

// shortWords is words cut to at most most bytes, on a rune.
func shortWords(words string, most int) string {
	if len(words) <= most {
		return words
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(words[cut]) {
		cut--
	}
	return words[:cut]
}

// elsewhereWords says which members another group shows instead, or nil.
func elsewhereWords(elsewhere map[string]int) *string {
	if len(elsewhere) == 0 {
		return nil
	}
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(elsewhere)) {
		count := elsewhere[name]
		noun := "members are"
		if count == 1 {
			noun = "member is"
		}
		parts = append(parts, fmt.Sprintf("%d %s in the machine group %s", count, noun, name))
	}
	return new(shortWords(strings.Join(parts, "; ")+", and shown there only.", 1024))
}

func workspaceKey(provider, workspace string) string { return provider + "\x00" + workspace }

// planMembers is the members after a complete list, from the rules of the data model:
//   - a listed member is kept with its state, also when it is not running;
//   - a member another group lists already is shown in that group only;
//   - a member that is already a machine, by the provider's workspace link and of the
//     group's owner, in no other group, is linked to it;
//   - a member missing from two lists in a row, at least 10 minutes apart, is gone, and
//     its machine is removed.
func (s *Service) planMembers(group *records.MachineGroupRecord, listed []wire.MachineInfo, others []records.MachineGroupRecord, now time.Time) groupPlan {
	claimed := claimedMembers(group, others)
	byWorkspace := map[string]records.MachineRecord{}
	hosts := s.records.Hosts()
	for j := range hosts {
		host := &hosts[j]
		if link := providers.LinkOf(host); link != nil {
			byWorkspace[workspaceKey(link.Provider, link.Workspace)] = *host
		}
	}
	before := make(map[string]wire.MachineGroupMember, len(group.Members))
	for _, member := range group.Members {
		before[member.ProviderId] = member
	}
	plan := groupPlan{members: []wire.MachineGroupMember{}, elsewhere: map[string]int{}}
	linked := map[string]bool{}
	seen := map[string]bool{}
	stamp := wire.DateOf(now)
	for i := range listed {
		info := &listed[i]
		if seen[info.ID] {
			continue
		}
		seen[info.ID] = true
		if name, ok := claimed[info.ID]; ok {
			plan.elsewhere[name]++
			continue
		}
		member := wire.MachineGroupMember{ProviderId: info.ID, Name: info.Name, State: info.State, SeenAt: stamp}
		if len(info.Addresses) > 0 {
			member.Address = new(info.Addresses[0])
		}
		if was, ok := before[info.ID]; ok {
			member.Machine, member.Install = was.Machine, was.Install
		}
		member.Machine = s.memberMachine(*group, member, byWorkspace, linked)
		if member.Machine != nil {
			linked[string(*member.Machine)] = true
			plan.link = append(plan.link, groupLink{machine: string(*member.Machine), member: info.ID})
		}
		plan.members = append(plan.members, member)
	}
	plan.missing(group.Members, seen, linked, now)
	return plan
}

// claimedMembers is the members that another group of the provider shows, by provider ID,
// with that group's name.
func claimedMembers(group *records.MachineGroupRecord, others []records.MachineGroupRecord) map[string]string {
	claimed := map[string]string{}
	for i := range others {
		other := &others[i]
		if other.ID == group.ID || other.Provider != group.Provider {
			continue
		}
		for _, member := range other.Members {
			if member.MissingSince == nil {
				claimed[member.ProviderId] = other.Name
			}
		}
	}
	return claimed
}

// missing keeps the members that this list left out: missing since now, or gone when the
// first list without them was at least machineGroupGoneAfter ago.
func (plan *groupPlan) missing(members []wire.MachineGroupMember, seen, linked map[string]bool, now time.Time) {
	stamp := wire.DateOf(now)
	for _, was := range members {
		if seen[was.ProviderId] {
			continue
		}
		switch {
		case was.MissingSince == nil:
			was.MissingSince = new(stamp)
		case now.Sub(was.MissingSince.Time()) >= machineGroupGoneAfter:
			if was.Machine != nil {
				plan.gone = append(plan.gone, string(*was.Machine))
			}
			continue
		}
		if was.Machine != nil && linked[string(*was.Machine)] {
			was.Machine = nil
		}
		plan.members = append(plan.members, was)
	}
}

// memberMachine is the member's machine: the one it has while that machine is still the
// owner's and in no other group, else the owner's machine on the same workspace.
func (s *Service) memberMachine(group records.MachineGroupRecord, member wire.MachineGroupMember, byWorkspace map[string]records.MachineRecord, linked map[string]bool) *wire.MachineRef { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	fits := func(host records.MachineRecord) bool {
		return !linked[host.ID] && s.ownerOf(host.ID) == group.Owner &&
			(host.Group == nil || *host.Group == "" || *host.Group == group.ID)
	}
	if member.Machine != nil {
		if host := s.records.Host(string(*member.Machine)); host != nil && fits(*host) {
			return member.Machine
		}
	}
	if host, ok := byWorkspace[workspaceKey(string(group.Provider), member.ProviderId)]; ok && fits(host) {
		return new(wire.MachineRef(host.ID))
	}
	return nil
}

// applyGroupPlan joins the linked machines to the group and removes the gone ones' machines.
func (s *Service) applyGroupPlan(ctx context.Context, group records.MachineGroupRecord, plan groupPlan) { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	joined := false
	for _, link := range plan.link {
		changed := false
		if err := s.records.ChangeHost(ctx, link.machine, func(h *records.MachineRecord) bool {
			if h.Group != nil && *h.Group != "" {
				return false
			}
			// The record keeps a group only with its environment.
			h.Group, h.Environment, changed = new(group.ID), new(group.Environment), true
			return true
		}); err != nil {
			s.log("machine groups: could not link " + link.machine + ": " + err.Error())
		}
		joined = joined || changed
	}
	if joined {
		s.updateMachineGroupEnvironment(ctx, group.ID)
	}
	for _, host := range plan.gone {
		_, err := s.methods.removeHostIf(ctx, host, Caller{Person: group.Owner}, func(h records.MachineRecord) bool {
			return deref(h.Group) == group.ID
		})
		if err != nil {
			s.log("machine groups: could not remove " + host + ", which left its pool: " + err.Error())
		}
	}
}

// linkMachineGroupMember is machineGroups/linkMember: a person links a possible match,
// one of the owner's machines in no other group, to a member with no machine.
func (m *Methods) linkMachineGroupMember(ctx context.Context, request wire.MachineGroupLinkMember, person string) (wire.MachineGroup, error) {
	m.s.groupSync.Lock()
	defer m.s.groupSync.Unlock()
	group, err := m.machineGroupFor(ctx, request.ID, person)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	index := slices.IndexFunc(group.Members, func(member wire.MachineGroupMember) bool { return member.ProviderId == request.Member })
	if index < 0 {
		return wire.MachineGroup{}, fail(invalidParams, "This group has no member with that ID.")
	}
	if group.Members[index].Machine != nil {
		return wire.MachineGroup{}, fail(invalidParams, "This member is linked to a machine already.")
	}
	host := m.records.Host(string(request.Machine))
	if host == nil || m.s.ownerOf(host.ID) != group.Owner {
		return wire.MachineGroup{}, fail(invalidParams, "Link a machine of the group's owner.")
	}
	if host.Group != nil && *host.Group != "" && *host.Group != group.ID {
		return wire.MachineGroup{}, fail(invalidParams, "That machine is in another machine group.")
	}
	for _, member := range group.Members {
		if member.Machine != nil && *member.Machine == request.Machine {
			return wire.MachineGroup{}, fail(invalidParams, "That machine is linked to another member.")
		}
	}
	group.Members[index].Machine = new(request.Machine)
	saved, err := m.s.machineGroups.Put(ctx, *group, group.Rev)
	if err := groupWriteRefusal(err); err != nil {
		return wire.MachineGroup{}, err
	}
	m.s.applyGroupPlan(ctx, *saved, groupPlan{link: []groupLink{{machine: host.ID, member: request.Member}}})
	m.s.announce("machineGroupMemberLinked", saved.ID, person)
	m.s.machineGroupChanged(*saved)
	return machineGroupPage(saved.MachineGroup, nil, nil, machineGroupFilter{})
}

// removeMachineGroup is machineGroups/remove: Agent Loops stops listing the pool. Its
// machines stay with their environment, so a production machine stays one, unless the
// person removes them too.
func (m *Methods) removeMachineGroup(ctx context.Context, request wire.MachineGroupRemove, person string, from Caller) (any, error) {
	m.s.groupSync.Lock()
	defer m.s.groupSync.Unlock()
	group, err := m.machineGroupFor(ctx, request.ID, person)
	if err != nil {
		return nil, err
	}
	removed, err := m.s.machineGroups.Remove(ctx, group.ID, request.Rev, m.s.now())
	if err := groupWriteRefusal(err); err != nil {
		return nil, err
	}
	m.s.voidGroupRuns(ctx, group.ID)
	hosts := m.records.Hosts()
	for i := range hosts {
		host := &hosts[i]
		if deref(host.Group) != group.ID {
			continue
		}
		if request.RemoveMachines {
			if _, err := m.removeHostIf(ctx, host.ID, from, func(h records.MachineRecord) bool { return deref(h.Group) == group.ID }); err != nil {
				m.s.log("machine groups: could not remove " + host.ID + " with its group: " + err.Error())
			}
			continue
		}
		environment := group.Environment
		if err := m.records.ChangeHost(ctx, host.ID, func(h *records.MachineRecord) bool {
			if deref(h.Group) != group.ID {
				return false
			}
			h.Group, h.Environment = nil, &environment
			return true
		}); err != nil {
			m.s.log("machine groups: could not take " + host.ID + " out of its group: " + err.Error())
			continue
		}
		m.s.sendMachineEnvironment(host.ID)
		m.router.HostChanged(host.ID, nil)
	}
	m.s.announce("machineGroupRemoved", group.ID, person)
	m.s.machineGroupChanged(*removed)
	return map[string]any{}, nil
}
