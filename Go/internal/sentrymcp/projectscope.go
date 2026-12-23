package sentrymcp

import (
	"regexp"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var projectSlug = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func ParseProjectEndpoint(endpoint string) (organ, project string, valid bool) {
	organ, project, valid = strings.Cut(endpoint, "/")
	return organ, project, valid && projectSlug.MatchString(organ) && projectSlug.MatchString(project)
}

func ProjectOccurrenceInScope(endpoint, name string, occurrence *wire.MCPOccurrence) bool {
	return mcpevents.ReferenceInScope("sentry", "issue", endpoint, name, occurrence)
}
