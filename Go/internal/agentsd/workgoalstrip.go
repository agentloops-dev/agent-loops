package agentsd

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) registerWorkGoalStrip() {
	On(d, wire.CallWorkGoalStrip, func(_ context.Context, _ *Client, r wire.WorkGoalStripRequest) (wire.WorkGoalStrip, error) {
		if !wire.ValidProjectID(r.Project) {
			return wire.WorkGoalStrip{}, Invalid("work/goal-strip: project is a project's id")
		}
		return d.workGoalStrip(r.Project), nil
	})
}

func (d *Daemon) workGoalStrip(project string) wire.WorkGoalStrip {
	st := d.lineage()
	scopes := d.planningScopes(project, lineage.KindGoal, st)
	out := wire.WorkGoalStrip{Goals: []wire.WorkGoalSummary{}}
	var goals []lineage.Snapshot
	for _, s := range st.Snapshots() {
		if s.Type == lineage.KindGoal && s.State == lineage.SnapshotOpen && scopes[planningScope(s.Ref)] {
			goals = append(goals, s)
		}
	}

	// Collect live issue references and their blockers before asking the shared resolver.
	// It answers from snapshots and schedules only missing states in the background.
	members := map[string][]wire.LineageNode{}
	blockers := map[wire.LineageNode][]wire.LineageNode{}
	nodes := map[wire.LineageNode]bool{}
	for _, goal := range goals {
		for _, edge := range st.Reverse(wire.LineageNode{Kind: lineage.KindGoal, Ref: goal.Ref}) {
			if edge.Rel != lineage.RelReferences || edge.EndedAt != nil || edge.From.Kind != lineage.KindIssue {
				continue
			}
			issue := edge.From
			members[goal.Ref] = append(members[goal.Ref], issue)
			if _, seen := blockers[issue]; seen {
				continue
			}
			nodes[issue] = true
			blockers[issue] = nil
			for _, link := range st.ActiveFrom(issue, lineage.RelBlockedBy) {
				nodes[link.To] = true
				blockers[issue] = append(blockers[issue], link.To)
			}
		}
	}
	graph := wire.LineageGraph{Nodes: make([]wire.LineageNode, 0, len(nodes))}
	for node := range nodes {
		graph.Nodes = append(graph.Nodes, node)
	}
	slices.SortFunc(graph.Nodes, func(a, b wire.LineageNode) int { return cmp.Compare(a.Ref, b.Ref) })
	graph = d.resolvedGraph(graph)
	out.Resolving = graph.Resolving != nil && *graph.Resolving
	for _, goal := range goals {
		out.Goals = append(out.Goals, goalSummary(goal, members[goal.Ref], blockers, graph.Resolved))
	}
	slices.SortFunc(out.Goals, func(a, b wire.WorkGoalSummary) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Ref, b.Ref))
	})
	return out
}

func (d *Daemon) planningScopes(project, kind string, st lineage.Store) map[string]bool {
	scopes := map[string]bool{}
	for _, folder := range d.folderPaths() {
		if projectOfFolder(folder) != project {
			continue
		}
		ref, err := wire.ParseRef(d.docRefPrefix(folder) + "-")
		if err != nil {
			continue
		}
		ref.Type = kind
		node := st.Canon(lineage.NodeOf(kind, ref))
		scopes[planningScope(node.Ref)] = true
	}
	return scopes
}

// A planning document ref is scoped to its repository, or to its folder when it has no remote.
func planningScope(ref string) string {
	scope, _, _ := strings.Cut(ref, "#")
	return scope
}

func goalSummary(goal lineage.Snapshot, issues []wire.LineageNode, blockers map[wire.LineageNode][]wire.LineageNode, resolved map[string]wire.LineageResolved) wire.WorkGoalSummary {
	out := wire.WorkGoalSummary{Ref: goal.Ref, Title: goal.Title}
	state := func(n wire.LineageNode) string {
		if s := resolved[n.Ref].State; s != nil {
			return *s
		}
		return ""
	}
	for _, issue := range issues {
		status := state(issue)
		if status == lineage.SnapshotDeleted {
			continue
		}
		out.IssueRefs = append(out.IssueRefs, issue.Ref)
		out.Total++
		switch status {
		case lineage.SnapshotClosed:
			out.Done++
		case lineage.SnapshotOpen:
			out.Open++
			if slices.ContainsFunc(blockers[issue], func(n wire.LineageNode) bool { return state(n) == lineage.SnapshotOpen }) {
				out.Blocked++
			}
		default:
			out.Unresolved++
		}
	}
	slices.Sort(out.IssueRefs)
	switch {
	case out.Total == 0:
		out.Status = wire.WorkGoalStatusNoIssues
	case out.Done == out.Total:
		out.Status = wire.WorkGoalStatusDone
	case out.Blocked > 0:
		out.Status = wire.WorkGoalStatusBlocked
	case out.Open > 0:
		out.Status = wire.WorkGoalStatusInProgress
	default:
		out.Status = wire.WorkGoalStatusUnknown
	}
	return out
}
