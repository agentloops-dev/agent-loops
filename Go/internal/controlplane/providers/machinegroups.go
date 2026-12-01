package providers

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine groups (#7970): the control plane reads a provider's pools through the machine
// that carries it. Each call is for a person, the group's owner, who must still be able to
// use the provider: a person taken out of its group can no longer list its pools.

// groupPager is a connection that reads the optional group tools (Carried).
type groupPager interface {
	GroupPage(tool, id, cursor string) (json.RawMessage, error)
}

// groupConnection is the provider's connection for the person's group calls, after the
// provider's capabilities say it has groups. A record kept before groups had no `groups`
// capability: it is checked again, by the same Check an update runs, and kept with what it
// says now.
func (p *Providers) groupConnection(person string, id wire.ProviderID) (groupPager, error) {
	record, ok := p.record(string(id))
	if !ok {
		return nil, providerFailure("That provider was removed.")
	}
	if !p.MayUse(person, record) {
		return nil, providerFailure("You can no longer use the provider %s.", record.Name)
	}
	connection, err := p.connection(string(id))
	if err != nil {
		return nil, err
	}
	if !slices.Contains(record.Capabilities, "groups") {
		if err := p.checkGroups(record, connection); err != nil {
			return nil, err
		}
	}
	pager, ok := connection.(groupPager)
	if !ok {
		return nil, providerFailure("The provider %s does not list machine groups.", record.Name)
	}
	return pager, nil
}

// checkGroups runs the provider's Check again and keeps the capabilities it says.
func (p *Providers) checkGroups(record ProviderRecord, connection Provider) error {
	checked, err := connection.Check()
	if err != nil {
		return err
	}
	if !slices.Contains(checked.Capabilities, "groups") {
		return providerFailure("The provider %s does not list machine groups.", record.Name)
	}
	p.mu.Lock()
	held, ok := p.providers[record.ID]
	p.mu.Unlock()
	if !ok {
		return providerFailure("That provider was removed.")
	}
	updated := held.record
	updated.Capabilities = checked.Capabilities
	if checked.Contract != 0 {
		updated.Contract = checked.Contract
	}
	data, err := encodeWithin(updated, &held.record)
	if err != nil {
		return err
	}
	tag, err := p.store.Put(context.Background(), ProviderKey(record.ID), data, store.Matching(held.etag))
	if err != nil {
		// Another write won: the next call checks again.
		return providerFailure("The provider %s changed. Try again.", record.Name)
	}
	p.mu.Lock()
	if current, ok := p.providers[record.ID]; ok && current.etag == held.etag {
		p.providers[record.ID] = heldProvider{updated, tag}
	}
	p.mu.Unlock()
	p.changed()
	return nil
}

func groupPage[T any](p *Providers, person string, id wire.ProviderID, tool, group, cursor string) (T, error) {
	var page T
	pager, err := p.groupConnection(person, id)
	if err != nil {
		return page, err
	}
	raw, err := pager.GroupPage(tool, group, cursor)
	if err != nil {
		return page, err
	}
	if json.Unmarshal(raw, &page) != nil {
		return page, incompleteGroupPage(groupListKey(tool))
	}
	return page, nil
}

// ListGroups is one page of the provider's pools, for the person.
func (p *Providers) ListGroups(_ context.Context, person string, id wire.ProviderID, cursor string) (wire.ProviderGroupsPage, error) {
	page, err := groupPage[wire.ProviderGroupsPage](p, person, id, "groups_list", "", cursor)
	if err == nil && page.Groups == nil {
		err = incompleteGroupPage("groups")
	}
	return page, err
}

// ListGroupMembers is one page of a pool's members, for the person.
func (p *Providers) ListGroupMembers(_ context.Context, person string, id wire.ProviderID, group, cursor string) (wire.ProviderGroupMembersPage, error) {
	page, err := groupPage[wire.ProviderGroupMembersPage](p, person, id, "group_members", group, cursor)
	if err == nil && page.Members == nil {
		err = incompleteGroupPage("members")
	}
	return page, err
}

// GroupHistory is one page of a pool's scaling events, read live. A provider with no
// history tool says so in its failure; nothing else depends on it.
func (p *Providers) GroupHistory(_ context.Context, person string, id wire.ProviderID, group, cursor string) (wire.MachineGroupHistory, error) {
	page, err := groupPage[wire.ProviderGroupHistoryPage](p, person, id, "group_history", group, cursor)
	if err != nil {
		return wire.MachineGroupHistory{}, err
	}
	events := page.History
	if events == nil {
		events = []wire.MachineGroupHistoryEvent{}
	}
	return wire.MachineGroupHistory{Events: events, Next: page.Next}, nil
}

// GroupCarrier is the machine that carries the provider, or "" for none: the member installs
// of its groups are counted for each carrying machine.
func (p *Providers) GroupCarrier(id wire.ProviderID) string {
	record, ok := p.record(string(id))
	if !ok {
		return ""
	}
	return deref(record.Machine)
}

// InstallGroupMember installs Agents on a machine group's member (#7971): the provider's
// carrying machine runs install.sh with code over its own ssh to destination, so no key or
// token leaves it. The owner must still be able to use the provider.
func (p *Providers) InstallGroupMember(_ context.Context, owner string, id wire.ProviderID, destination, name, code string) error {
	record, ok := p.record(string(id))
	if !ok {
		return providerFailure("That provider was removed.")
	}
	if !p.MayUse(owner, record) {
		return providerFailure("The group's owner can no longer use the provider %s.", record.Name)
	}
	machine := deref(record.Machine)
	if machine != "" && p.router.Online(machine) && !p.router.HostCan(machine, wire.CapProvidersCarry6) {
		return providerFailure("Update %s, which carries %s, to install on machine group members.", p.hostName(machine), record.Name)
	}
	p.mu.Lock()
	if p.installing == nil {
		p.installing = map[string]int{}
	}
	p.installing[machine]++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.installing[machine]--; p.installing[machine] <= 0 {
			delete(p.installing, machine)
		}
		p.mu.Unlock()
	}()
	_, err := Ask(p.router, machine, p.hostName(machine), wire.CallProvidersSSH.Name, wire.ProviderSSH{
		Provider: id, Op: "installMember", Destination: destination, Name: &name, HostCode: &code}, carriedInstallPatience)
	return err
}
