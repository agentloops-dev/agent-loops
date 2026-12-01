package providers

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// GroupPage asks the provider's carrying machine for one page of groups, members or history.
func (c *Carried) GroupPage(tool, id, cursor string) (json.RawMessage, error) {
	if groupListKey(tool) == "" {
		return nil, providerFailure("The provider has no group call with that name.")
	}
	if c.Router.Online(c.machine()) && !c.Router.HostCan(c.machine(), wire.CapProvidersCarry5) {
		return nil, providerFailure("Update the machine that carries this provider to read machine groups.")
	}
	options, err := json.Marshal(wire.ProviderGroupPageOptions{Cursor: optional(cursor)})
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.call(tool, wire.ProviderCarry{Workspace: optional(id), Options: options}, &result)
	return result, err
}

func groupListKey(tool string) string {
	switch tool {
	case "groups_list":
		return "groups"
	case "group_members":
		return "members"
	case "group_history":
		return "history"
	default:
		return ""
	}
}

// GroupPage reads one optional group tool on the machine that runs the provider.
func (c *Connection) GroupPage(tool, id, cursor string) (any, error) {
	list := groupListKey(tool)
	if list == "" {
		return nil, providerFailure("The provider has no group call with that name.")
	}
	args := map[string]any{}
	if cursor != "" {
		args["cursor"] = "{cursor}"
	}
	if list != "groups" {
		args["id"] = "{id}"
	}
	content, err := c.call(Call{Tool: tool, Arguments: args}, map[string]any{"id": id, "cursor": cursor}, c.timing.Quick)
	if err != nil {
		return nil, err
	}
	items, ok := arr(get(content, list))
	if !ok || len(items) > 200 {
		return nil, incompleteGroupPage(list)
	}
	next, ok := str(get(content, "next"))
	if has(content, "next") && (!ok || next == "" || next == cursor || len(next) > 512) {
		return nil, providerFailure("The provider returned an invalid next page.")
	}
	switch list {
	case "members":
		return c.groupMembersPage(items, optional(next))
	case "groups":
		return providerGroupsPage(items, optional(next))
	default:
		return providerGroupHistoryPage(items, optional(next))
	}
}

func incompleteGroupPage(list string) error {
	return providerFailure("The provider returned an incomplete %s page.", list)
}

func (c *Connection) groupMembersPage(items []any, next *string) (wire.ProviderGroupMembersPage, error) {
	page := wire.ProviderGroupMembersPage{Members: make([]MachineInfo, 0, len(items)), Next: next}
	seen := map[string]bool{}
	for _, item := range items {
		member := c.mapping.Workspace(item)
		if member == nil || seen[member.ID] {
			return wire.ProviderGroupMembersPage{}, incompleteGroupPage("members")
		}
		seen[member.ID] = true
		page.Members = append(page.Members, *member)
	}
	return page, nil
}

func providerGroupsPage(items []any, next *string) (wire.ProviderGroupsPage, error) {
	page := wire.ProviderGroupsPage{Groups: make([]wire.ProviderMachineGroup, 0, len(items)), Next: next}
	seen := map[string]bool{}
	for _, item := range items {
		group := wire.ProviderMachineGroup{
			ID: strOr(get(item, "id")), Name: strOr(get(item, "name")), State: strOr(get(item, "state")),
			Desired: groupCount(item, "desired"), Min: groupCount(item, "min"), Max: groupCount(item, "max"),
		}
		if group.ID == "" || group.Name == "" || group.State == "" || seen[group.ID] {
			return wire.ProviderGroupsPage{}, incompleteGroupPage("groups")
		}
		seen[group.ID] = true
		page.Groups = append(page.Groups, group)
	}
	return page, nil
}

func groupCount(item any, key string) *int64 {
	number, ok := integer(get(item, key))
	if !ok || number < 0 {
		return nil
	}
	return new(int64(number))
}

func providerGroupHistoryPage(items []any, next *string) (wire.ProviderGroupHistoryPage, error) {
	page := wire.ProviderGroupHistoryPage{History: make([]wire.MachineGroupHistoryEvent, 0, len(items)), Next: next}
	for _, item := range items {
		at, err := time.Parse(time.RFC3339Nano, strOr(get(item, "at")))
		state := strOr(get(item, "state"))
		if err != nil || state == "" {
			return wire.ProviderGroupHistoryPage{}, incompleteGroupPage("history")
		}
		var description []string
		if current, desired := groupCount(item, "current"), groupCount(item, "desired"); current != nil && desired != nil {
			description = append(description, fmt.Sprintf("Current size %d, desired size %d", *current, *desired))
		}
		for _, key := range []string{"reason", "error", "description"} {
			if words := strOr(get(item, key)); words != "" {
				description = append(description, words)
			}
		}
		page.History = append(page.History, wire.MachineGroupHistoryEvent{
			ID: optional(strOr(get(item, "id"))), At: wire.DateOf(at), State: state, Description: optional(strings.Join(description, ". ")),
		})
	}
	return page, nil
}
