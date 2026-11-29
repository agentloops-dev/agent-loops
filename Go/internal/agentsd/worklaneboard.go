package agentsd

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type laneFilterCache struct {
	mu      sync.Mutex
	entries map[[3]string]laneFilter
}

func (c *laneFilterCache) filter(s lineage.Snapshot) (laneFilter, error) {
	key := [3]string{s.Forge, s.Query, s.Order}
	c.mu.Lock()
	defer c.mu.Unlock()
	if filter, ok := c.entries[key]; ok {
		return filter, nil
	}
	filter, err := compileLaneFilter(s.Forge, s.Query, s.Order)
	if err == nil {
		if c.entries == nil || len(c.entries) >= lineage.MostSnapshots {
			c.entries = make(map[[3]string]laneFilter)
		}
		c.entries[key] = filter
	}
	return filter, err
}

func (d *Daemon) registerWorkLaneBoard() {
	On(d, wire.CallWorkLaneBoard, func(_ context.Context, _ *Client, r wire.WorkLaneBoardRequest) (wire.WorkLaneBoard, error) {
		if !wire.ValidProjectID(r.Project) {
			return wire.WorkLaneBoard{}, Invalid("work/lane-board: project is a project's id")
		}
		return d.workLaneBoard(r.Project), nil
	})
}

type boardLane struct {
	wire.WorkLaneColumn
	filter laneFilter
}

func (d *Daemon) workLaneBoard(project string) wire.WorkLaneBoard {
	st := d.lineage()
	scopes := d.planningScopes(project, lineage.KindLane, st)
	out := wire.WorkLaneBoard{Lanes: []wire.WorkLaneColumn{}}
	if len(scopes) == 0 {
		return out
	}

	snapshots := st.Snapshots()
	lanes := d.boardLanes(snapshots, scopes)
	if len(lanes) == 0 {
		return out
	}
	known, membership := matchBoardIssues(lanes, snapshots)
	links, unordered, graph := d.boardLinks(st, lanes, known, membership)
	out.Resolving = graph.Resolving != nil && *graph.Resolving
	for ref, issue := range graph.Resolved {
		if deref(issue.State) == lineage.SnapshotOpen {
			membership[ref] = resolvedLaneNames(ref, issue, lanes)
		}
	}
	for _, lane := range lanes {
		lane.noteUnordered(unordered[lane.Ref], graph.Resolved)
		for i := range lane.Issues {
			row := &lane.Issues[i]
			row.Blockers = lane.crossLaneBlockers(links[row.Ref], known, graph.Resolved, membership)
		}
		out.Lanes = append(out.Lanes, lane.WorkLaneColumn)
	}
	return out
}

func (d *Daemon) boardLanes(snapshots []lineage.Snapshot, scopes map[string]bool) []boardLane {
	var lanes []boardLane
	for _, s := range snapshots {
		if s.Type != lineage.KindLane || s.State != lineage.SnapshotOpen || !scopes[planningScope(s.Ref)] {
			continue
		}
		filter, err := d.laneFilters.filter(s)
		if err == nil {
			lanes = append(lanes, boardLane{wire.WorkLaneColumn{Ref: s.Ref, Title: s.Title, Issues: []wire.WorkLaneIssue{}}, filter})
		}
	}
	slices.SortFunc(lanes, func(a, b boardLane) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Ref, b.Ref))
	})
	return lanes
}

func matchBoardIssues(lanes []boardLane, snapshots []lineage.Snapshot) (map[string]lineage.Snapshot, map[string][]wire.WorkLaneName) {
	issues := map[string][]lineage.Snapshot{}
	for _, lane := range lanes {
		issues[lane.filter.topic] = nil
	}
	known := map[string]lineage.Snapshot{}
	for _, s := range snapshots {
		if s.Type != lineage.KindIssue {
			continue
		}
		known[s.Ref] = s
		ref, err := wire.ParseRef(s.Ref)
		if err == nil && ref.Provider == "github" && s.State != lineage.SnapshotDeleted {
			if _, relevant := issues[ref.Topic]; relevant {
				issues[ref.Topic] = append(issues[ref.Topic], s)
			}
		}
	}

	membership := map[string][]wire.WorkLaneName{}
	for i := range lanes {
		lane := &lanes[i]
		lane.collectIssues(issues[lane.filter.topic], membership)
	}

	return known, membership
}

func (lane *boardLane) collectIssues(issues []lineage.Snapshot, membership map[string][]wire.WorkLaneName) {
	var matches []lineage.Snapshot
	for _, issue := range issues {
		match, uncertain := lane.filter.matches(issue.State, issue.Labels, len(issue.Labels) >= lineage.SnapshotLabelsMost)
		lane.Incomplete = lane.Incomplete || uncertain
		if match {
			matches = append(matches, issue)
			membership[issue.Ref] = append(membership[issue.Ref], wire.WorkLaneName{Ref: lane.Ref, Title: lane.Title})
		}
	}
	slices.SortFunc(matches, func(a, b lineage.Snapshot) int {
		order := cmp.Compare(a.UpdatedAt, b.UpdatedAt)
		if lane.filter.newestFirst {
			order = -order
		}
		return cmp.Or(order, cmp.Compare(a.Ref, b.Ref))
	})
	for _, issue := range matches {
		lane.Issues = append(lane.Issues, wire.WorkLaneIssue{Ref: issue.Ref, Title: issue.Title})
	}
}

func (d *Daemon) boardLinks(st lineage.Store, lanes []boardLane, known map[string]lineage.Snapshot, membership map[string][]wire.WorkLaneName) (
	map[string][]wire.LineageLink, map[string][]wire.LineageNode, wire.LineageGraph,
) {
	links := map[string][]wire.LineageLink{}
	missing := map[wire.LineageNode]bool{}
	for ref := range membership {
		for _, edge := range st.ActiveFrom(wire.LineageNode{Kind: lineage.KindIssue, Ref: ref}, lineage.RelBlockedBy) {
			if edge.To.Kind != lineage.KindIssue {
				continue
			}
			links[ref] = append(links[ref], edge)
			if _, ok := known[edge.To.Ref]; !ok {
				missing[edge.To] = true
			}
		}
	}
	unordered := map[string][]wire.LineageNode{}
	for _, lane := range lanes {
		for _, edge := range st.Reverse(wire.LineageNode{Kind: lineage.KindLane, Ref: lane.Ref}) {
			if edge.Rel == lineage.RelReferences && edge.EndedAt == nil && edge.From.Kind == lineage.KindIssue {
				if _, ok := known[edge.From.Ref]; !ok {
					missing[edge.From] = true
					unordered[lane.Ref] = append(unordered[lane.Ref], edge.From)
				}
			}
		}
	}
	graph := wire.LineageGraph{}
	for node := range missing {
		graph.Nodes = append(graph.Nodes, node)
	}
	slices.SortFunc(graph.Nodes, func(a, b wire.LineageNode) int { return cmp.Compare(a.Ref, b.Ref) })
	return links, unordered, d.resolvedGraph(graph)

}

func (lane *boardLane) noteUnordered(nodes []wire.LineageNode, resolved map[string]wire.LineageResolved) {
	for _, node := range nodes {
		ref, err := wire.ParseRef(node.Ref)
		if err != nil || ref.Provider != "github" || ref.Topic != lane.filter.topic {
			continue
		}
		r := resolved[node.Ref]
		match, _ := lane.filter.matches(deref(r.State), r.Labels, false)
		lane.Incomplete = lane.Incomplete || match || r.State == nil
	}
}

func (lane *boardLane) crossLaneBlockers(links []wire.LineageLink, known map[string]lineage.Snapshot,
	resolved map[string]wire.LineageResolved, membership map[string][]wire.WorkLaneName,
) []wire.WorkLaneBlocker {
	out := []wire.WorkLaneBlocker{}
	for _, edge := range links {
		ref := edge.To.Ref
		state := known[ref].State
		if state == "" {
			state = deref(resolved[ref].State)
		}
		if state != lineage.SnapshotOpen && state != "" {
			continue
		}
		blocker := wire.WorkLaneBlocker{Ref: ref, Lanes: []wire.WorkLaneName{}, Unresolved: state == ""}
		for _, other := range membership[ref] {
			if other.Ref != lane.Ref {
				blocker.Lanes = append(blocker.Lanes, other)
			}
		}
		if blocker.Unresolved || len(blocker.Lanes) > 0 {
			out = append(out, blocker)
		}
		lane.Incomplete = lane.Incomplete || blocker.Unresolved
	}
	slices.SortFunc(out, func(a, b wire.WorkLaneBlocker) int { return cmp.Compare(a.Ref, b.Ref) })
	return out
}

func resolvedLaneNames(rawRef string, issue wire.LineageResolved, lanes []boardLane) []wire.WorkLaneName {
	ref, err := wire.ParseRef(rawRef)
	if err != nil || ref.Provider != "github" {
		return nil
	}
	var names []wire.WorkLaneName
	for _, lane := range lanes {
		match, _ := lane.filter.matches(lineage.SnapshotOpen, issue.Labels, false)
		if ref.Topic == lane.filter.topic && match {
			names = append(names, wire.WorkLaneName{Ref: lane.Ref, Title: lane.Title})
		}
	}
	return names
}

func (f laneFilter) matches(state string, labels []string, truncated bool) (match, uncertain bool) {
	if state == lineage.SnapshotDeleted || (f.state != "" && state != f.state) {
		return false, false
	}
	for _, name := range f.labels {
		if !slices.ContainsFunc(labels, func(label string) bool { return strings.EqualFold(label, name) }) {
			return false, truncated
		}
	}
	return true, false
}
