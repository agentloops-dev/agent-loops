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
		if r.Page != nil && *r.Page < 1 || r.PageSize != nil && (*r.PageSize < 1 || *r.PageSize > laneMostPageSize) {
			return wire.WorkLaneBoard{}, Invalid("work/lane-board: page is from 1, and pageSize from 1 to %d", laneMostPageSize)
		}
		return d.workLaneBoardFor(r), nil
	})
}

// workLaneBoardFor is the board as the request asks (#8106): one lane, a page of each column's
// members, and their leads; with none of them, the board as before.
func (d *Daemon) workLaneBoardFor(r wire.WorkLaneBoardRequest) wire.WorkLaneBoard {
	out := d.workLaneBoard(r.Project)
	if lane := deref(r.Lane); lane != "" {
		out.Lanes = slices.DeleteFunc(out.Lanes, func(c wire.WorkLaneColumn) bool { return c.Ref != lane })
	}
	for i := range out.Lanes {
		lane := &out.Lanes[i]
		if refs := r.CheckMembers[lane.Ref]; len(refs) > 0 {
			lane.MissingMembers = missingLaneMembers(lane.Issues, refs)
		}
	}
	if r.Page != nil {
		for i := range out.Lanes {
			pageLane(&out.Lanes[i], r)
		}
	}
	if r.Leads != nil && *r.Leads && len(out.Lanes) > 0 && !d.joinLaneLeads(r.Project, d.lineage(), out.Lanes) {
		out.LeadsUnavailable = new(true)
	}
	return out
}

func missingLaneMembers(issues []wire.WorkLaneIssue, refs []string) []string {
	current := make(map[string]bool, len(issues))
	for _, issue := range issues {
		current[issue.Ref] = true
	}
	missing := make([]string, 0)
	for _, ref := range refs {
		if !current[ref] {
			missing = append(missing, ref)
		}
	}
	return missing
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
	known, membership := matchBoardIssues(st, lanes, snapshots)
	links, unordered, graph := d.boardLinks(st, lanes, known, membership)
	out.Resolving = graph.Resolving != nil && *graph.Resolving
	for ref, issue := range graph.Resolved {
		if deref(issue.State) == lineage.SnapshotOpen {
			membership[ref] = resolvedLaneNames(ref, issue, lanes)
		}
	}
	var docs []lineage.Snapshot
	for i := range lanes {
		if s, ok := st.Snapshot(lanes[i].Ref); ok {
			docs = append(docs, s)
		}
	}
	texts := d.planningTexts(project, lineage.KindLane, st, docs)
	sessions := d.issueSessions()
	for _, lane := range lanes { //nolint:gocritic // rangeValCopy: the body changes its own copy
		lane.Description, lane.Document, lane.DocRef = texts[lane.Ref].fields()
		lane.noteUnordered(unordered[lane.Ref], graph.Resolved)
		var ready int64
		for i := range lane.Issues {
			row := &lane.Issues[i]
			row.Blockers = lane.crossLaneBlockers(links[row.Ref], known, graph.Resolved, membership)
			if openBlocker(links[row.Ref], known, graph.Resolved) {
				row.Blocked = new(true)
			}
			if known[row.Ref].State == lineage.SnapshotOpen && canCountAsReady(*row) {
				ready++
			}
		}
		if !lane.Incomplete {
			lane.ReadyCount = &ready
		}
		lane.Issues = withSessions(lane.Issues, sessions)
		out.Lanes = append(out.Lanes, lane.WorkLaneColumn)
	}
	return out
}

// canCountAsReady checks the common readiness flags of an open issue.
func canCountAsReady(row wire.WorkLaneIssue) bool {
	return (row.OnHold == nil || !*row.OnHold) && (row.Blocked == nil || !*row.Blocked)
}

func (d *Daemon) boardLanes(snapshots []lineage.Snapshot, scopes map[string]bool) []boardLane {
	var lanes []boardLane
	for i := range snapshots {
		s := &snapshots[i]
		if s.Type != lineage.KindLane || s.State != lineage.SnapshotOpen || !scopes[planningScope(s.Ref)] {
			continue
		}
		filter, err := d.laneFilters.filter(*s)
		if err == nil {
			lanes = append(lanes, boardLane{wire.WorkLaneColumn{Ref: s.Ref, Title: s.Title, Issues: []wire.WorkLaneIssue{}}, filter})
		}
	}
	slices.SortFunc(lanes, func(a, b boardLane) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Ref, b.Ref))
	})
	return lanes
}

func matchBoardIssues(st lineage.Store, lanes []boardLane, snapshots []lineage.Snapshot) (map[string]lineage.Snapshot, map[string][]wire.WorkLaneName) {
	issues := map[string][]lineage.Snapshot{}
	for i := range lanes {
		issues[lanes[i].filter.topic] = nil
	}
	known := map[string]lineage.Snapshot{}
	for i := range snapshots {
		s := &snapshots[i]
		if s.Type != lineage.KindIssue {
			continue
		}
		known[s.Ref] = *s
		ref, err := wire.ParseRef(s.Ref)
		if err == nil && ref.Provider == "github" && s.State != lineage.SnapshotDeleted {
			if _, relevant := issues[ref.Topic]; relevant {
				issues[ref.Topic] = append(issues[ref.Topic], *s)
			}
		}
	}

	membership := map[string][]wire.WorkLaneName{}
	for i := range lanes {
		lane := &lanes[i]
		lane.collectIssues(st, issues[lane.filter.topic], membership)
	}

	return known, membership
}

func (lane *boardLane) collectIssues(st lineage.Store, issues []lineage.Snapshot, membership map[string][]wire.WorkLaneName) {
	var matches []lineage.Snapshot
	for i := range issues {
		issue := &issues[i]
		var hasParent *bool
		if lane.filter.parentless {
			node := wire.LineageNode{Kind: lineage.KindIssue, Ref: issue.Ref}
			hasParent = new(slices.ContainsFunc(st.ActiveFrom(node, lineage.RelPartOf), func(edge wire.LineageLink) bool {
				return edge.Source == lineage.SourceForge && edge.To.Kind == lineage.KindIssue
			}))
		}
		match, uncertain := lane.filter.matches(issue.State, issue.Labels, len(issue.Labels) >= lineage.SnapshotLabelsMost, hasParent)
		lane.Incomplete = lane.Incomplete || uncertain
		if match {
			matches = append(matches, *issue)
			membership[issue.Ref] = append(membership[issue.Ref], wire.WorkLaneName{Ref: lane.Ref, Title: lane.Title})
		}
	}
	// The forge's order, whatever the lane's own (Alex, 2026-12-01, #8027): the page reads as Work ▸ Next does.
	lane.collectForgeNextIssues(matches)
}

func (lane *boardLane) collectForgeNextIssues(matches []lineage.Snapshot) {
	items := make([]wire.ForgeItem, 0, len(matches))
	for i := range matches {
		issue := &matches[i]
		item := wire.ForgeItem{Node: wire.LineageNode{Kind: issue.Type, Ref: issue.Ref}, Title: issue.Title,
			CreatedAt: issue.CreatedAt}
		if issue.CreatedAt == nil {
			// Older snapshots contain labels but no work order fields.
			item.Labels = forgeLabelsOf(issue.Labels, nil)
			withPlanLabels(&item, forgeOwn{})
			lane.Incomplete = true
		} else {
			item.Priority, item.OnHold = optional(issue.Priority), new(issue.OnHold)
			if issue.Size != "" {
				item.Labels = []wire.ForgeLabel{{Name: "size:" + issue.Size}}
			}
		}
		items = append(items, item)
	}
	nextOrder(items)
	for i := range items {
		item := &items[i]
		lane.Issues = append(lane.Issues, laneIssueOf(*item))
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
	for i := range lanes {
		lane := &lanes[i]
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
		match, uncertain := lane.filter.matches(deref(r.State), r.Labels, false, nil)
		lane.Incomplete = lane.Incomplete || match || uncertain || r.State == nil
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

// openBlocker says an issue it is blocked by is still open, as this host's copy or the forge says (#8027).
func openBlocker(links []wire.LineageLink, known map[string]lineage.Snapshot, resolved map[string]wire.LineageResolved) bool {
	return slices.ContainsFunc(links, func(edge wire.LineageLink) bool {
		state := known[edge.To.Ref].State
		if state == "" {
			state = deref(resolved[edge.To.Ref].State)
		}
		return state == lineage.SnapshotOpen
	})
}

func resolvedLaneNames(rawRef string, issue wire.LineageResolved, lanes []boardLane) []wire.WorkLaneName {
	ref, err := wire.ParseRef(rawRef)
	if err != nil || ref.Provider != "github" {
		return nil
	}
	var names []wire.WorkLaneName
	for i := range lanes {
		lane := &lanes[i]
		match, _ := lane.filter.matches(lineage.SnapshotOpen, issue.Labels, false, nil)
		if ref.Topic == lane.filter.topic && match {
			names = append(names, wire.WorkLaneName{Ref: lane.Ref, Title: lane.Title})
		}
	}
	return names
}

func (f laneFilter) matches(state string, labels []string, truncated bool, hasParent *bool) (match, uncertain bool) {
	if state == lineage.SnapshotDeleted || (f.state != "" && state != f.state) {
		return false, false
	}
	if f.parentless && hasParent != nil && *hasParent {
		return false, false
	}
	hasLabel := func(name string) bool {
		return slices.ContainsFunc(labels, func(label string) bool { return strings.EqualFold(label, name) })
	}
	uncertain = f.parentless && hasParent == nil
	for _, name := range f.labels {
		if !hasLabel(name) {
			if !truncated {
				return false, false
			}
			uncertain = true
		}
	}
	for _, name := range f.excluded {
		if hasLabel(name) {
			return false, false
		}
		uncertain = uncertain || truncated
	}
	return !uncertain, uncertain
}
