package controlplane

import (
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func projectGoogleChatDestination(project *records.Project, name string) *wire.ConnectorActionDestination {
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.Name != name || entry.Definition.Kind != "googlechat" || entry.TopicId == nil {
			continue
		}
		route := project.Events.Routes[string(*entry.TopicId)]
		if route.Active && route.Source == name && strings.HasPrefix(route.Connection, "project-googlechat:"+project.ID+":") {
			return &wire.ConnectorActionDestination{Label: name, Connector: name, Connection: route.Connection, Revision: entry.Revision,
				Target: wire.ConnectorActionTarget{Provider: "googlechat", Account: string(*entry.TopicId), Container: entry.Definition.Endpoint}}
		}
	}
	return nil
}

func projectSlackDestination(project *records.Project, name string) (*wire.ConnectorActionDestination, records.ProjectEventRoute) {
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.Name != name || entry.Definition.Kind != "slack" || entry.TopicId == nil {
			continue
		}
		channel, ok := slackmcp.ParseProjectEndpoint(entry.Definition.Endpoint)
		route := project.Events.Routes[string(*entry.TopicId)]
		if ok && route.Active && route.Source == channel.Workspace+"/"+channel.Channel && strings.HasPrefix(route.Connection, "slack:") {
			return &wire.ConnectorActionDestination{Label: channel.Channel, Connector: entry.Name, Connection: route.Connection, Revision: entry.Revision,
				Target: wire.ConnectorActionTarget{Provider: "slack", Account: channel.Workspace, Container: channel.Channel}}, route
		}
	}
	return nil, records.ProjectEventRoute{}
}

func validMessagingGrant(destination *wire.ConnectorActionDestination, grant *wire.ConnectorActionGrant) bool {
	return destination != nil && destination.Revision == grant.Revision && destination.Connection == grant.Connection &&
		grant.Target.Account == destination.Target.Account && grant.Target.Container == destination.Target.Container && grant.Caller.Kind != "person" &&
		validProjectMessageAction(&destination.Target, &grant.Operation, grant.Target.Item, true)
}

func validProjectMessageAction(target *wire.ConnectorActionTarget, operation *wire.ConnectorActionOperation, item *string, grant bool) bool {
	switch target.Provider {
	case "slack":
		return slackmcp.ValidProjectAction(operation, item, grant)
	case "googlechat":
		return googlechatmcp.ValidProjectAction(target.Container, operation, item, grant)
	case "whatsapp":
		return whatsappmcp.ValidProjectAction(target.Container, operation, item, grant)
	default:
		return false
	}
}

func (s *Service) projectMessagingGrantLevel(project *records.Project, host string, request *wire.ConnectorActionCheck,
	destination *wire.ConnectorActionDestination) wire.ConnectorToolLevel {
	space := destination.Target.Container
	if request.Revision != destination.Revision || len(request.Containers) != 1 || request.Containers[0] != space ||
		request.Action.Kind == "person" || !validProjectMessageAction(&destination.Target, &request.Action.Operation, request.Action.Item, false) {
		return wire.ConnectorToolLevelOff
	}
	caller, ok := projectConnectorCaller(project, host, &request.Action)
	if !ok {
		return wire.ConnectorToolLevelOff
	}
	target := destination.Target
	target.Item = request.Action.Item
	action := connectorAction{Connector: destination.Connector, Connection: destination.Connection, Revision: destination.Revision,
		Caller: caller, Operation: request.Action.Operation, Target: target}
	return s.projectActionGrantLevel(project.Events, &action, wire.ConnectorToolLevelAllow)
}
