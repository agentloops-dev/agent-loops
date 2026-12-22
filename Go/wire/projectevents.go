package wire

import "strings"

// Organisation returns the authority in a canonical project event topic ID.
// A caller must still verify that the topic is registered in the project.
func (topic VerifiedEventTopicId) Organisation() string {
	const prefix = "urn:agentloops:topic:"
	suffix, ok := strings.CutPrefix(string(topic), prefix)
	if !ok {
		return ""
	}
	organisation, id, ok := strings.Cut(suffix, ":")
	if !ok || id == "" || strings.Contains(id, ":") {
		return ""
	}
	return organisation
}

// Matches reports whether the occurrence matches this specific project wait.
func (wait *ProjectEventWait) Matches(scope ProjectDeliveryScope, topic VerifiedEventTopicId, name string) bool {
	if wait.Scope != scope || wait.TopicId != topic {
		return false
	}
	if prefix, ok := strings.CutSuffix(wait.Name, ".*"); ok {
		return strings.HasPrefix(name, prefix+".")
	}
	return wait.Name == name
}
