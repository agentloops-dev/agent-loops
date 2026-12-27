package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (d *Daemon) authorizeProjectTool(ctx context.Context, token string, connector *projectMCPUse, request *message, checked ...*wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	switch request.Method {
	case "initialize", "ping", "tools/list":
		return wire.ConnectorToolLevelAllow, nil
	case "tools/call":
	default:
		return wire.ConnectorToolLevelOff, errors.New("this method is unavailable for this project connector")
	}
	var tool projectToolCall
	if json.Unmarshal(request.Params, &tool) != nil {
		return wire.ConnectorToolLevelOff, errors.New("give a project connector tool and its arguments")
	}
	check, err := projectToolScope(connector, &tool)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	id, caller, folder, err := d.projectToolCaller(token, connector)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	caller.Operation, caller.Item = check.Action.Operation, check.Action.Item
	check.Action = caller
	if len(checked) > 0 {
		*checked[0] = check
	}
	level, err := d.projectToolLevel(ctx, folder, tool.Name, &check)
	if err != nil || level != wire.ConnectorToolLevelAsk {
		return level, err
	}
	if !d.askProjectTool(ctx, id, connector, &tool, &check) {
		return wire.ConnectorToolLevelOff, errors.New("the connector action was declined")
	}
	_, current, folder, err := d.projectToolCaller(token, connector)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	if current.ID != caller.ID || current.Kind != caller.Kind || deref(current.Run) != deref(caller.Run) {
		return wire.ConnectorToolLevelOff, errors.New("the connector caller changed before execution")
	}
	_, err = d.projectToolLevel(ctx, folder, tool.Name, &check)
	return level, err
}

func projectToolScope(connector *projectMCPUse, tool *projectToolCall) (wire.ConnectorActionCheck, error) {
	check := wire.ConnectorActionCheck{Project: connector.project, Connector: connector.name, Revision: connector.revision}
	switch connector.kind {
	case "email":
		operation, folders, err := emailmcp.ProjectToolScope(tool.Name, tool.Arguments)
		check.Action.Operation, check.Containers = operation, folders
		return check, err
	case "googlechat":
		operation, thread, err := googlechatmcp.ProjectToolScope(connector.space, tool.Name, tool.Arguments)
		check.Action.Operation, check.Action.Item = operation, thread
		check.Containers = []string{connector.space}
		return check, err
	case "slack":
		operation, thread, err := slackmcp.ProjectToolScope(connector.space, tool.Name, tool.Arguments)
		check.Action.Operation, check.Action.Item = operation, thread
		check.Containers = []string{connector.space}
		return check, err
	case "whatsapp":
		operation, person, item, err := whatsappmcp.ProjectToolScope(tool.Name, tool.Arguments)
		check.Action.Operation, check.Action.Item = operation, item
		check.Containers = []string{connector.space, person}
		return check, err
	default:
		return check, errors.New("this project connector does not support actions")
	}
}

func (d *Daemon) projectToolCaller(token string, connector *projectMCPUse) (wire.UUID, wire.ConnectorActionUse, string, error) {
	d.appMu.Lock()
	app := d.appTokens[token]
	d.appMu.Unlock()
	if app == nil || !d.projectMCPAllowed(connector) {
		return "", wire.ConnectorActionUse{}, "", errors.New("the project connector approval is unavailable")
	}
	agent := d.Store.Agent(app.agent)
	if agent == nil || projectOfFolder(folderPath(agent)) != connector.project {
		return "", wire.ConnectorActionUse{}, "", errors.New("the session is outside the connector project")
	}
	caller, err := projectConnectorActionIdentity(agent, connector.project)
	return app.agent, caller, folderPath(agent), err
}

func (d *Daemon) projectToolLevel(ctx context.Context, folder, tool string,
	check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	local, _ := agentsettings.ToolLevel(d.settingsPair(folder), check.Connector, tool, check.Action.Operation.Writes)
	if local == wire.ConnectorToolLevelOff {
		return local, errors.New("the local connector policy refuses this action")
	}
	level, err := projectPollAsk[wire.ConnectorToolLevel](ctx, d, wire.CallProjectsCheckAction.Name, check)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	if level != wire.ConnectorToolLevelAllow && level != wire.ConnectorToolLevelAsk {
		return wire.ConnectorToolLevelOff, errors.New("the project grant does not cover this action and its destination")
	}
	if agentsettings.ConnectorToolLevelOrder(local) > agentsettings.ConnectorToolLevelOrder(level) {
		return local, nil
	}
	return level, nil
}

func (d *Daemon) askProjectTool(ctx context.Context, id wire.UUID, connector *projectMCPUse, tool *projectToolCall,
	check *wire.ConnectorActionCheck) bool {
	title := fmt.Sprintf("%s in %s, destination %s", tool.Name, connector.name, strings.Join(check.Containers, " to "))
	if connector.credential != "" {
		title += ", credential " + connector.credential
	}
	if check.Action.Item != nil {
		title += ", item " + *check.Action.Item
	}
	kind := sdk.ToolKindRead
	if check.Action.Operation.Writes {
		kind = sdk.ToolKindEdit
	}
	return d.live(id).askConnectorCall(ctx, title, kind, tool.Arguments)
}

func (l *live) askConnectorCall(ctx context.Context, title string, kind sdk.ToolKind, arguments any) bool {
	raw, err := json.Marshal(arguments)
	if err != nil {
		return false
	}
	var display bytes.Buffer
	if err := json.Indent(&display, raw, "", "  "); err != nil {
		return false
	}
	payload := "```json\n" + strings.ReplaceAll(display.String(), "`", `\u0060`) + "\n```"
	answer := l.requestPermission(ctx, &sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{
			Title: &title, ToolCallId: sdk.ToolCallId(store.NewUUID()), RawInput: json.RawMessage(raw), Kind: &kind,
			Content: []sdk.ToolCallContent{sdk.ToolContent(sdk.TextBlock(payload))},
		},
		Options: []sdk.PermissionOption{
			{OptionId: "allow", Name: "Allow once", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "deny", Name: "Decline", Kind: sdk.PermissionOptionKindRejectOnce},
		},
	}, true)
	return answer == "allow"
}
