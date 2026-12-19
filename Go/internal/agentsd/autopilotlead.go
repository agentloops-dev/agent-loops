package agentsd

import (
	"strconv"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// leadStartOf is Start lead's form (Web/src/model/epicPlan.ts, leadStart): the epic's first
// line, the lead skill and the epic's address, the labels #<n> and lead, no worktree. The
// start gives the Lead persona (leadRequest), which says it is a lead (#9857).
func leadStartOf(i *wire.ForgeItem) wire.ForgeStart {
	labels := []string{legacyLeadLabel}
	first := i.Title
	if _, n, ok := nodeOfRepo(i.Node); ok {
		labels = []string{"#" + strconv.Itoa(n), legacyLeadLabel}
		first = "#" + strconv.Itoa(n) + ": " + i.Title
	}
	lead := "Lead this epic"
	if url := deref(i.URL); url != "" {
		lead += ": " + url
	} else {
		lead += "."
	}
	return wire.ForgeStart{Prompt: first + "\n\n" + lead, Labels: labels, WorksOn: forgeWorkRefs(i)}
}
