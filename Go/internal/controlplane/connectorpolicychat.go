package controlplane

import (
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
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

func (s *Service) projectGoogleChatGrantLevel(project *records.Project, host string, request *wire.ConnectorActionCheck,
	destination *wire.ConnectorActionDestination) wire.ConnectorToolLevel {
	space := destination.Target.Container
	if request.Revision != destination.Revision || len(request.Containers) != 1 || request.Containers[0] != space ||
		request.Action.Kind == "person" || !googlechatmcp.ValidProjectAction(space, &request.Action.Operation, request.Action.Item, false) {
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
