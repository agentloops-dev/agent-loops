package mcpevents

import (
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
)

// StoredDeployNotice reads <environment>=agents:artifact:<topic>#<id>.
// With no environment, the system name is the environment, as for other notices.
func StoredDeployNotice(notice string) (string, artifacts.Ref, bool) {
	env, raw, named := strings.Cut(notice, "=")
	if !named {
		env, raw = artifacts.System, notice
	}
	ref, err := artifacts.ParseRef(raw)
	return env, ref, env != "" && !strings.ContainsAny(env, " /\t\r\n") && err == nil && ref.Stored()
}
