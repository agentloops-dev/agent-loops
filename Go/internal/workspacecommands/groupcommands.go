package workspacecommands

import "strconv"

type groupCommand struct {
	listing Listing
	next    string
}

func commandGroupTools(o map[string]any, config *Config) (Config, error) {
	_, groups := o["groups"]
	_, members := o["members"]
	if !groups && !members {
		return *config, nil
	}
	if !groups || !members {
		return Config{}, ConfigError("groups and members must be configured together")
	}
	groupList, err := readGroupCommand(o["groups"], "groups")
	if err != nil {
		return Config{}, err
	}
	memberList, err := readGroupCommand(o["members"], "members")
	if err != nil {
		return Config{}, err
	}
	config.groups = func(p *Provider, tool, id, cursor string) (map[string]any, error) {
		if tool == "groups_list" {
			return groupList.call(p, "groups", id, cursor)
		}
		if id == "" {
			return nil, Failure{Reason: "Give a group ID."}
		}
		return memberList.call(p, "members", id, cursor)
	}
	return *config, nil
}

func readGroupCommand(value any, key string) (groupCommand, error) {
	o, ok := value.(map[string]any)
	if !ok {
		return groupCommand{}, ConfigError(key + " must be an object")
	}
	command, _ := o["command"].(string)
	var request *Request
	if given, has := o["request"]; has {
		var err error
		request, err = requestFrom(given, key+".request")
		if err != nil {
			return groupCommand{}, err
		}
	}
	if (command != "") == (request != nil) {
		return groupCommand{}, ConfigError(key + " needs one command or request")
	}
	fields, ok := o["json"].(map[string]any)
	if !ok {
		return groupCommand{}, ConfigError(key + " needs json paths")
	}
	shape, err := jsonShape(fields)
	if err != nil {
		return groupCommand{}, err
	}
	next := shape.Fields["next"]
	delete(shape.Fields, "next")
	return groupCommand{Listing{Command: command, Request: request, Shape: shape}, next}, nil
}

func (c *groupCommand) call(p *Provider, key, id, cursor string) (map[string]any, error) {
	values := map[string]string{"id": id, "cursor": cursor}
	listing := c.listing
	listing.Command = Fill(listing.Command, values, true)
	output, read, err := p.runListingWithValues(&listing, values)
	if err != nil {
		return nil, err
	}
	value, err := read(output.Output)
	items, ok := PathValue(listing.Shape.Items, value).([]any)
	if err != nil || !ok || len(items) > ListLimit {
		return nil, notAnArray(&listing)
	}
	rows := make([]any, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		fields := jsonRow(listing.Shape, item)
		workspace, ok := p.listedWorkspace(&listing, fields)
		if !ok || seen[workspace.ID] {
			return nil, Failure{Reason: "The group command returned missing or duplicate IDs."}
		}
		seen[workspace.ID] = true
		if key == "members" {
			row := workspace.JSON()
			if fields["ssh"] != "" {
				row["ssh"] = fields["ssh"]
			}
			rows = append(rows, row)
			continue
		}
		row := map[string]any{"id": workspace.ID, "name": workspace.Name, "state": workspace.State}
		for _, field := range []string{"desired", "min", "max"} {
			if n, err := strconv.ParseUint(fields[field], 10, 64); err == nil {
				row[field] = n
			}
		}
		rows = append(rows, row)
	}
	next := ""
	if c.next != "" {
		next, _ = PathText(c.next, value)
		if (next != "" && next == cursor) || len(next) > 512 {
			return nil, Failure{Reason: "The group command returned an invalid next page."}
		}
	}
	return groupPage(key, rows, next), nil
}
