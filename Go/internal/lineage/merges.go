package lineage

import (
	"math"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Merge is one counted PR's end: a merge, or a merged revert.
type Merge struct {
	At       wire.Date
	Reverted bool
}

// Merges is the counted PRs of nodes that ended at or after since, by node, as Velocity
// counts them: a PR that merged or a merged revert, that a session worked on. A PR no session
// worked on (a person's own, or another's in the same repo) is not the agents' work. A PR an
// agent only reviewed counts too: a review session's P#n label is a works-on link, so lineage
// cannot tell it apart.
func Merges(nodes []wire.LineageCostNode, since wire.Date) map[wire.LineageNode]Merge {
	out := map[wire.LineageNode]Merge{}
	for ix := range nodes {
		n := &nodes[ix]
		if n.Node.Kind != KindPR || n.Outcome == nil || n.EndedAt == nil || *n.EndedAt < since || len(n.Sessions) == 0 {
			continue
		}
		switch *n.Outcome {
		case OutcomeMerged:
			out[n.Node] = Merge{At: *n.EndedAt}
		case OutcomeReverted:
			out[n.Node] = Merge{At: *n.EndedAt, Reverted: true}
		}
	}
	return out
}

// AllMerges is the time to keep merges from: all of them. A merge is at most a few a day, so
// a person's every merge is a few thousand.
var AllMerges = wire.Date(math.Inf(-1))
