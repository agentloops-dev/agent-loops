package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectMailTool struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (d *Daemon) authorizeProjectMailTool(ctx context.Context, token string, connector *projectMCPUse, request *message) error {
	switch request.Method {
	case "initialize", "ping", "tools/list":
		return nil
	case "tools/call":
	default:
		return errors.New("this method is unavailable for project Email")
	}
	var tool projectMailTool
	if json.Unmarshal(request.Params, &tool) != nil {
		return errors.New("give an Email tool and its arguments")
	}
	operation, folders, err := emailmcp.ProjectToolScope(tool.Name, tool.Arguments)
	if err != nil {
		return err
	}
	id, caller, folder, err := d.projectMailCaller(token, connector)
	if err != nil {
		return err
	}
	caller.Operation = operation
	check := wire.ConnectorActionCheck{Project: connector.project, Connector: connector.name, Revision: connector.revision,
		Action: caller, Containers: folders}
	level, err := d.projectMailToolLevel(ctx, folder, tool.Name, &check)
	if err != nil || level != wire.ConnectorToolLevelAsk {
		return err
	}
	if !d.askProjectMailTool(ctx, id, connector.name, &tool, &check) {
		return errors.New("the Email action was declined")
	}
	_, current, folder, err := d.projectMailCaller(token, connector)
	if err != nil {
		return err
	}
	if current.ID != caller.ID || current.Kind != caller.Kind || deref(current.Run) != deref(caller.Run) {
		return errors.New("the Email caller changed before execution")
	}
	_, err = d.projectMailToolLevel(ctx, folder, tool.Name, &check)
	return err
}

func (d *Daemon) projectMailCaller(token string, connector *projectMCPUse) (wire.UUID, wire.ConnectorActionUse, string, error) {
	d.appMu.Lock()
	app := d.appTokens[token]
	d.appMu.Unlock()
	if app == nil || !d.projectMCPAllowed(connector) {
		return "", wire.ConnectorActionUse{}, "", errors.New("the project Email connector approval is unavailable")
	}
	agent := d.Store.Agent(app.agent)
	if agent == nil || projectOfFolder(folderPath(agent)) != connector.project {
		return "", wire.ConnectorActionUse{}, "", errors.New("the session is outside this Email project")
	}
	caller, err := projectConnectorActionIdentity(agent, connector.project)
	return app.agent, caller, folderPath(agent), err
}

func (d *Daemon) projectMailToolLevel(ctx context.Context, folder, tool string,
	check *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
	local, _ := policylayers.ToolLevel(d.toolLevelLayers(folder), check.Connector, tool, check.Action.Operation.Writes)
	if local == wire.ConnectorToolLevelOff {
		return local, errors.New("the local connector policy refuses this Email action")
	}
	level, err := projectPollAsk[wire.ConnectorToolLevel](ctx, d, wire.CallProjectsCheckAction.Name, check)
	if err != nil {
		return wire.ConnectorToolLevelOff, err
	}
	if level != wire.ConnectorToolLevelAllow && level != wire.ConnectorToolLevelAsk {
		return wire.ConnectorToolLevelOff, errors.New("the project grant does not cover this Email action and its folders")
	}
	if policylayers.ConnectorToolLevelOrder(local) > policylayers.ConnectorToolLevelOrder(level) {
		return local, nil
	}
	return level, nil
}

func (d *Daemon) askProjectMailTool(ctx context.Context, id wire.UUID, name string, tool *projectMailTool,
	check *wire.ConnectorActionCheck) bool {
	title := fmt.Sprintf("Email %s in %s, folder %s", tool.Name, name, strings.Join(check.Containers, " to "))
	kind := sdk.ToolKindRead
	if check.Action.Operation.Writes {
		kind = sdk.ToolKindEdit
	}
	answer := d.live(id).Permission(ctx, sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{Title: &title, ToolCallId: sdk.ToolCallId(store.NewUUID()), RawInput: tool.Arguments, Kind: &kind},
		Options: []sdk.PermissionOption{
			{OptionId: "allow", Name: "Allow once", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "deny", Name: "Decline", Kind: sdk.PermissionOptionKindRejectOnce},
		},
	})
	return answer == "allow"
}
