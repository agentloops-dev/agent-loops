package lineage

import (
	"slices"
	"sort"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/boundmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Cost on the link (#2350): each turn's cost, tokens and time are banked under the links
// that are active when it is banked, split evenly, so the totals add up to the real spend.
// What is banked stays where it went: a label changed later moves nothing. A node's banked
// cost is a wire.LineageCostNode; Rollup adds them up to a PR, an issue, a release or a
// repo. The host and the control plane add up the same way.

// The outcomes of a PR. The list is open.
const (
	OutcomeMerged   = "merged"
	OutcomeClosed   = "closed"
	OutcomeReverted = "reverted"
	// KindRepo is a rollup's node only: a repo or tracker, as LineageCostNode.repo names it.
	// It was project; a project is now only the record many folders join (#3275).
	KindRepo = "repo"
	// KindEpic and KindFeature are spend rollups over the work stamped at banking.
	KindEpic    = "epic"
	KindFeature = "feature"
)

// Wasted says a PR's cost is waste: closed without a merge, or a merged revert.
func Wasted(n wire.LineageCostNode) bool { //nolint:gocritic // hugeParam: exported, and agentsd passes the node as a value
	return n.Node.Kind == KindPR && n.Outcome != nil && (*n.Outcome == OutcomeClosed || *n.Outcome == OutcomeReverted)
}

// AddCost adds o to c.
func AddCost(c *wire.LineageCost, o wire.LineageCost) {
	if c.Cost == nil {
		c.Cost = map[string]float64{}
	}
	for k, v := range o.Cost {
		boundmap.AddMoney(c.Cost, k, v)
	}
	c.InputTokens += o.InputTokens
	c.OutputTokens += o.OutputTokens
	if o.LimitTokens != nil {
		n := *o.LimitTokens
		if c.LimitTokens != nil {
			n += *c.LimitTokens
		}
		c.LimitTokens = &n
	}
	c.Turns += o.Turns
	c.WorkingSeconds += o.WorkingSeconds
	c.WaitingSeconds += o.WaitingSeconds
}

// Split is c in n even shares. The tokens are whole: the first shares take what is left
// over, so the shares add up to c.
func Split(c wire.LineageCost, n int) []wire.LineageCost {
	if n <= 1 {
		return []wire.LineageCost{c}
	}
	share := func(v int64, i int) int64 {
		q, r := v/int64(n), v%int64(n)
		if int64(i) < r {
			q++
		}
		return q
	}
	out := make([]wire.LineageCost, n)
	for i := range out {
		s := wire.LineageCost{Cost: map[string]float64{}, InputTokens: share(c.InputTokens, i), OutputTokens: share(c.OutputTokens, i),
			Turns: c.Turns / float64(n), WorkingSeconds: c.WorkingSeconds / float64(n), WaitingSeconds: c.WaitingSeconds / float64(n)}
		for k, v := range c.Cost {
			s.Cost[k] = v / float64(n)
		}
		if c.LimitTokens != nil {
			t := share(*c.LimitTokens, i)
			s.LimitTokens = &t
		}
		out[i] = s
	}
	return out
}

// RepoOf is the ref of the repo or tracker an issue's, PR's or release's ref is in (#4800):
// github:repo:#alexec/agents for github:issue:alexec/agents#12 or
// github:release:alexec/agents#v1.2.0, linear:repo:#eng for linear:issue:eng#ENG-4. An old
// form is read as RefOf reads it. Other refs have none.
func RepoOf(n wire.LineageNode) string {
	if n.Kind != KindIssue && n.Kind != KindPR && n.Kind != KindRelease {
		return ""
	}
	r, ok := RefOf(n)
	if !ok {
		return ""
	}
	return RepoNode(r).Ref
}

func blankCost() wire.LineageCost { return wire.LineageCost{Cost: map[string]float64{}} }

// IsReleaseRef says a ref in a node's PartOf is a release's (#3023): <forge>:release:<repo>#<tag>
// (.../release/<tag> in the old form). A host from before #3878 sends its milestones there
// too, which nothing adds up now.
func IsReleaseRef(ref string) bool {
	if r, err := wire.ParseRef(ref); err == nil {
		return r.Type == KindRelease
	}
	return strings.Contains(ref, "/release/")
}

// Rollup adds up of's cost from nodes, which hold each node once:
//
//   - a PR, or any other node: itself;
//   - an issue: itself and the PRs that fix it;
//   - a release (#3023): itself (a release session's own work, #4524), the PRs part of it,
//     and the issues those PRs fix;
//   - a repo (kind repo, ref as LineageCostNode.repo): every node in it.
//
// Each part counts once. Waste is the parts' PRs closed without a merge or reverted, and
// unlinked is the parts' sessions.
func Rollup(nodes []wire.LineageCostNode, of wire.LineageNode) wire.LineageCostRollup {
	r := emptyRollup(of)
	in := rollupMembers(nodes, of)
	for ix := range nodes {
		n := &nodes[ix]
		if in[n.Node] {
			addToRollup(&r, n, of)
		}
	}
	finishRollup(&r)
	return r
}

// InitiativeRollup adds up nodes whose spend was charged to of. The caller has
// already selected the shares of each node that belong to the initiative.
func InitiativeRollup(nodes []wire.LineageCostNode, of wire.LineageNode) wire.LineageCostRollup {
	r := emptyRollup(of)
	own := of
	if of.Kind == KindEpic {
		own.Kind = KindIssue
	}
	for ix := range nodes {
		n := &nodes[ix]
		addToRollup(&r, n, own)
	}
	finishRollup(&r)
	return r
}

// IssueRollups visits the ledger once. Each issue gets its own cost and the PRs that
// fix it, including PRs whose links have ended.
func IssueRollups(nodes []wire.LineageCostNode, issues []wire.LineageNode) map[wire.LineageNode]*wire.LineageCostRollup {
	rollups := make(map[wire.LineageNode]*wire.LineageCostRollup, len(issues))
	for _, issue := range issues {
		rollups[issue] = new(emptyRollup(issue))
	}
	for ix := range nodes {
		n := &nodes[ix]
		if r := rollups[n.Node]; r != nil {
			addToRollup(r, n, n.Node)
		}
		if n.Node.Kind != KindPR {
			continue
		}
		seen := map[string]bool{}
		for _, ref := range n.Fixes {
			issue := wire.LineageNode{Kind: KindIssue, Ref: ref}
			if r := rollups[issue]; r != nil && !seen[ref] {
				addToRollup(r, n, issue)
				seen[ref] = true
			}
		}
	}
	for _, r := range rollups {
		finishRollup(r)
	}
	return rollups
}

func emptyRollup(of wire.LineageNode) wire.LineageCostRollup {
	return wire.LineageCostRollup{Node: of, Own: blankCost(), Total: blankCost(), Waste: blankCost(), Unlinked: blankCost(),
		Parts: []wire.LineageCostNode{}}
}

func finishRollup(r *wire.LineageCostRollup) {
	sort.SliceStable(r.Parts, func(i, j int) bool { return r.Parts[i].LastAt > r.Parts[j].LastAt })
	if len(r.Parts) > MostAnswer {
		r.Parts = r.Parts[:MostAnswer]
		t := true
		r.Limited = &t
	}
}

// rollupMembers says which nodes a rollup of the node of counts: an issue and the PRs that
// fix it, a release with its PRs and the issues they fix, every node of a repo, or the node
// alone.
func rollupMembers(nodes []wire.LineageCostNode, of wire.LineageNode) map[wire.LineageNode]bool {
	in := map[wire.LineageNode]bool{}
	switch of.Kind {
	case KindIssue:
		in[of] = true
		for ix := range nodes {
			n := &nodes[ix]
			if n.Node.Kind == KindPR && slices.Contains(n.Fixes, of.Ref) {
				in[n.Node] = true
			}
		}
	case KindRelease:
		in[of] = true
		addReleaseMembers(in, nodes, of.Ref)
	case KindRepo:
		for ix := range nodes {
			n := &nodes[ix]
			if n.Repo != nil && SameRepo(*n.Repo, of.Ref) {
				in[n.Node] = true
			}
		}
	default:
		in[of] = true
	}
	return in
}

// addReleaseMembers adds the PRs that are part of the release ref, and the issues they fix.
func addReleaseMembers(in map[wire.LineageNode]bool, nodes []wire.LineageCostNode, ref string) {
	fixed := map[string]bool{}
	for ix := range nodes {
		n := &nodes[ix]
		if n.Node.Kind == KindPR && slices.Contains(n.PartOf, ref) {
			in[n.Node] = true
			for _, f := range n.Fixes {
				fixed[f] = true
			}
		}
	}
	for ix := range nodes {
		n := &nodes[ix]
		if n.Node.Kind == KindIssue && fixed[n.Node.Ref] {
			in[n.Node] = true
		}
	}
}

// addToRollup adds one member node's cost, outcome and failed checks to the rollup of the
// node of.
func addToRollup(r *wire.LineageCostRollup, n *wire.LineageCostNode, of wire.LineageNode) {
	if n.Node == of {
		AddCost(&r.Own, n.Banked)
	}
	AddCost(&r.Total, n.Banked)
	if Wasted(*n) {
		AddCost(&r.Waste, n.Banked)
	}
	if n.Node.Kind == KindSession {
		AddCost(&r.Unlinked, n.Banked)
	}
	if n.Node.Kind == KindPR && n.Outcome != nil {
		countOutcome(r, *n.Outcome)
	}
	if n.FailedChecks != nil {
		r.FailedChecks += *n.FailedChecks
	}
	r.Parts = append(r.Parts, *n)
}

// countOutcome counts a PR's outcome in the rollup: a revert is a merge too.
func countOutcome(r *wire.LineageCostRollup, outcome string) {
	switch outcome {
	case OutcomeMerged:
		r.PrsMerged++
	case OutcomeClosed:
		r.PrsClosed++
	case OutcomeReverted:
		r.PrsMerged++
		r.PrsReverted++
	}
}

// The levels of an issue (#3265, #3562): a hierarchy level from its labels, else bug.
var hierarchyLevels = []string{"epic", "story", "task", "spike"}

// LevelOf is an issue's level from its labels: epic, story, task or spike, else bug, else
// none. A hierarchy level wins over bug, as a bug can be an epic's child.
func LevelOf(labels []string) string {
	bug := false
	for _, l := range labels {
		name := strings.ToLower(strings.TrimSpace(l))
		if slices.Contains(hierarchyLevels, name) {
			return name
		}
		bug = bug || name == "bug"
	}
	if bug {
		return "bug"
	}
	return ""
}

// LabelValue is the value of the first label with prefix, such as feature: or area:, in any
// case: work for feature:work.
func LabelValue(labels []string, prefix string) string {
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if len(l) > len(prefix) && strings.EqualFold(l[:len(prefix)], prefix) {
			if v := strings.TrimSpace(l[len(prefix):]); v != "" {
				return v
			}
		}
	}
	return ""
}
