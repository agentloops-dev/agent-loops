package controlplane

import (
	"context"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func projectWhatsAppDestination(project *records.Project, name string) (*wire.ConnectorActionDestination, records.ProjectEventRoute) {
	for i := range project.Connectors {
		entry := &project.Connectors[i]
		if entry.Name != name || entry.Definition.Kind != "whatsapp" || entry.TopicId == nil {
			continue
		}
		_, number, ok := whatsappmcp.ParseProjectEndpoint(entry.Definition.Endpoint)
		route := project.Events.Routes[string(*entry.TopicId)]
		if ok && route.Active && route.Source == number && strings.HasPrefix(route.Connection, "whatsapp:") {
			return &wire.ConnectorActionDestination{Label: number, Connector: name, Connection: route.Connection, Revision: entry.Revision,
				Target: wire.ConnectorActionTarget{Provider: "whatsapp", Account: entry.Definition.Endpoint}}, route
		}
	}
	return nil, records.ProjectEventRoute{}
}

func (s *Service) activeWhatsAppGrantRoute(ctx context.Context, destination *wire.ConnectorActionDestination,
	route *records.ProjectEventRoute) (*whatsAppPlatformEndpoint, error) {
	endpoint, err := s.readWhatsAppPlatform(ctx, strings.TrimPrefix(route.Connection, "whatsapp:"))
	if err != nil || endpoint == nil || endpoint.BusinessAccount+"/"+endpoint.PhoneNumber != destination.Target.Account {
		return nil, err
	}
	return endpoint, nil
}

func (s *Service) projectWhatsAppGrantLevel(ctx context.Context, project *records.Project, host string, request *wire.ConnectorActionCheck,
	destination *wire.ConnectorActionDestination, route *records.ProjectEventRoute) (wire.ConnectorToolLevel, error) {
	endpoint, err := s.activeWhatsAppGrantRoute(ctx, destination, route)
	if err != nil || endpoint == nil || !endpoint.hasReceiver(host) || len(request.Containers) != 2 || request.Containers[0] != endpoint.PhoneNumber {
		return wire.ConnectorToolLevelOff, err
	}
	// Reuse the messaging check for one canonical conversation after resolving the current receiving number.
	copy := *request
	copy.Containers = request.Containers[1:]
	target := *destination
	target.Target.Container = copy.Containers[0]
	return s.projectMessagingGrantLevel(project, host, &copy, &target), nil
}
