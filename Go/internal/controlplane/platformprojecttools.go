package controlplane

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func attachPlatformProjectTools(current, next *records.Project, topic string, definition *wire.ProjectConnectorDefinition) (*records.Project, error) {
	key := sha256.Sum256([]byte(topic))
	name := fmt.Sprintf("%s-%x", definition.Kind, key[:8])
	index := slices.IndexFunc(current.Connectors, func(entry wire.ProjectConnector) bool {
		return entry.TopicId != nil && string(*entry.TopicId) == topic
	})
	if index >= 0 && sameProjectConnectorDefinition(current.Connectors[index].Definition, *definition) {
		return next, nil
	}
	if index < 0 && len(current.Connectors) >= projectConnectorsMost {
		return nil, fail(invalidParams, "This project has too many connectors.")
	}
	if index < 0 && slices.ContainsFunc(current.Connectors, func(entry wire.ProjectConnector) bool { return entry.Name == name }) {
		return nil, fail(invalidParams, "This project already uses the platform connector name.")
	}
	if next == nil {
		copy := *current
		next = &copy
	}
	next.Connectors = slices.Clone(current.Connectors)
	entry := wire.ProjectConnector{Name: name, Revision: int64(current.Rev) + 1,
		TopicId: new(wire.VerifiedEventTopicId(topic)), Definition: *definition}
	if index < 0 {
		next.Connectors = append(next.Connectors, entry)
	} else {
		next.Connectors[index] = entry
	}
	return next, nil
}
