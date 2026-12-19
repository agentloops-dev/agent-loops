package agentsd

import (
	"strconv"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// leadStartOf is Start lead's form (Web/src/model/epicPlan.ts, leadStart): the epic's first
// line, the lead skill and the epic's address, the labels #<n> and lead, no worktree. The
// start gives the Lead persona (leadRequest), which says it is a lead (#9857).
func leadStartOf(i *wire.ForgeItem) wire.ForgeStart {
	first := i.Title
	if _, n, ok := nodeOfRepo(i.Node); ok {
		first = "#" + strconv.Itoa(n) + ": " + i.Title
	}
	lead := "Lead this epic"
	if url := deref(i.URL); url != "" {
		lead += ": " + url
	} else {
		lead += "."
	}
	return wire.ForgeStart{Prompt: first + "\n\n" + lead, Labels: []string{}, WorksOn: forgeWorkRefs(i)}
}
