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
	list := st.Snapshots()
	for i := range list {
		s := &list[i]
		if s.Type == lineage.KindGoal && s.State == lineage.SnapshotOpen && scopes[planningScope(s.Ref)] {
			goals = append(goals, *s)
		}
	}

	// Collect live issue references and their blockers before asking the shared resolver.
	// It answers from snapshots and schedules only missing states in the background.
	members := map[string][]wire.LineageNode{}
	blockers := map[wire.LineageNode][]wire.LineageNode{}
	nodes := map[wire.LineageNode]bool{}
	for i := range goals {
		goal := &goals[i]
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
	texts := d.planningTexts(project, lineage.KindGoal, st, goals)
	sessions := d.issueSessions()
	for i := range goals {
		goal := &goals[i]
		summary := goalSummary(goal, members[goal.Ref], blockers, graph.Resolved)
		summary.Description, summary.Document, summary.DocRef = texts[goal.Ref].fields()
		summary.Issues = withSessions(goalIssues(st, members[goal.Ref], blockers, graph.Resolved), sessions)
		if summary.Unresolved == 0 {
			summary.ReadyCount = goalReadyCount(summary.Issues, blockers, graph.Resolved)
		}
		out.Goals = append(out.Goals, summary)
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

func goalSummary(goal *lineage.Snapshot, issues []wire.LineageNode, blockers map[wire.LineageNode][]wire.LineageNode, resolved map[string]wire.LineageResolved) wire.WorkGoalSummary {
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

// goalIssues are the goal's open issues in the work order of forge/next (#8027): goals have
// no queue of their own. An issue with no copy here is ordered by its labels. Each says its
// priority, whether it is on hold, and whether an issue it is blocked by is still open.
func goalIssues(st lineage.Store, issues []wire.LineageNode, blockers map[wire.LineageNode][]wire.LineageNode,
	resolved map[string]wire.LineageResolved,
) []wire.WorkLaneIssue {
	items := []wire.ForgeItem{}
	seen := map[string]bool{}
	for _, issue := range issues {
		if seen[issue.Ref] {
			continue
		}
		seen[issue.Ref] = true
		r := resolved[issue.Ref]
		if deref(r.State) != lineage.SnapshotOpen {
			continue
		}
		item := wire.ForgeItem{Node: issue, Title: r.Title}
		if s, ok := st.Snapshot(issue.Ref); ok && s.CreatedAt != nil {
			item.Title, item.CreatedAt = cmp.Or(s.Title, r.Title), s.CreatedAt
			item.Priority, item.OnHold = optional(s.Priority), new(s.OnHold)
			if s.Size != "" {
				item.Labels = []wire.ForgeLabel{{Name: "size:" + s.Size}}
			}
		} else {
			labels := r.Labels
			if ok {
				item.Title = cmp.Or(s.Title, r.Title)
				if len(s.Labels) > 0 {
					labels = s.Labels
				}
			}
			item.CreatedAt = r.CreatedAt
			item.Labels = forgeLabelsOf(labels, nil)
			withPlanLabels(&item, forgeOwn{})
		}
		items = append(items, item)
	}
	nextOrder(items)
	out := make([]wire.WorkLaneIssue, 0, len(items))
	for i := range items {
		item := &items[i]
		row := laneIssueOf(item)
		row.Blockers = []wire.WorkLaneBlocker{}
		if slices.ContainsFunc(blockers[item.Node], func(n wire.LineageNode) bool {
			return deref(resolved[n.Ref].State) == lineage.SnapshotOpen
		}) {
			row.Blocked = new(true)
		}
		out = append(out, row)
	}
	return out
}

// goalReadyCount uses the same snapshots and background resolver as the issue rows.
func goalReadyCount(issues []wire.WorkLaneIssue, blockers map[wire.LineageNode][]wire.LineageNode,
	resolved map[string]wire.LineageResolved,
) *int64 {
	var ready int64
	for _, row := range issues {
		if !canCountAsReady(&row) {
			continue
		}
		node := wire.LineageNode{Kind: lineage.KindIssue, Ref: row.Ref}
		if slices.ContainsFunc(blockers[node], func(n wire.LineageNode) bool {
			return deref(resolved[n.Ref].State) == ""
		}) {
			return nil
		}
		ready++
	}
	return &ready
}

// issueSessions are the sessions on this machine that are not archived, by the issue each works
// on or is labelled with (lower case), as forge/next counts an issue taken (#8027).
func (d *Daemon) issueSessions() map[string][]wire.WorkLaneSession {
	out := map[string][]wire.WorkLaneSession{}
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.State == wire.AgentStateArchived {
			continue
		}
		session := wire.WorkLaneSession{ID: string(a.ID), Title: agentTitle(&a), State: a.State}
		seen := map[string]bool{}
		add := func(ref string) {
			ref = strings.ToLower(ref)
			if !seen[ref] {
				seen[ref] = true
				out[ref] = append(out[ref], session)
			}
		}
		for i := range a.WorksOn {
			ref := &a.WorksOn[i]
			if ref.Ref.Key.ItemKind == "issue" {
				add(refNode(&ref.Ref).Ref)
			}
		}
		for _, n := range d.labelIssues(a) {
			add(n.Ref)
		}
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b wire.WorkLaneSession) int {
			return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
		})
	}
	return out
}

// withSessions gives each row its open sessions (#8027).
func withSessions(rows []wire.WorkLaneIssue, sessions map[string][]wire.WorkLaneSession) []wire.WorkLaneIssue {
	for i := range rows {
		if list := sessions[strings.ToLower(rows[i].Ref)]; len(list) > 0 {
			rows[i].Sessions = list
		}
	}
	return rows
}

// laneIssueOf is a detail row of Goals or Lanes (#8027): the issue, its priority and whether it
// is on hold, as forge/next read them.
func laneIssueOf(item *wire.ForgeItem) wire.WorkLaneIssue {
	row := wire.WorkLaneIssue{Ref: item.Node.Ref, Title: item.Title, Priority: item.Priority}
	if item.OnHold != nil && *item.OnHold {
		row.OnHold = new(true)
	}
	return row
}
