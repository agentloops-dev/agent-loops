package betterstackmcp

import (
	"regexp"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var projectMonitorID = regexp.MustCompile(`^[0-9]{1,32}$`)

func ParseProjectEndpoint(endpoint string) (team, monitor string, valid bool) {
	team, monitor, valid = strings.Cut(endpoint, "/")
	return team, monitor, valid && team == strings.TrimSpace(team) && team != "" && len(team) <= 100 &&
		!strings.ContainsAny(team, ":#\n\r\t") && projectMonitorID.MatchString(monitor)
}

// Include the monitor in the project reference. An incident ID by itself does not identify the approved monitor.
func projectMonitorRef(ref wire.Ref, entry map[string]any) (wire.Ref, bool) {
	data, _ := entry["data"].(map[string]any)
	incident, _ := data["incident"].(map[string]any)
	monitor, _ := incident["monitor"].(string)
	ref.Topic += "/" + monitor
	_, _, ok := ParseProjectEndpoint(ref.Topic)
	return ref, ok
}

func ProjectOccurrenceInScope(endpoint, name string, occurrence *wire.MCPOccurrence) bool {
	return mcpevents.ReferenceInScope("betterstack", "incident", endpoint, name, occurrence)
}
