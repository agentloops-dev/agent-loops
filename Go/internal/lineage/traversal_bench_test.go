package lineage

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	benchGoalCount = 100
	benchNodeCount = 10_000
	benchEdgeCount = 50_000
)

func traversalFixture() (*Files, wire.LineageNode) {
	graph := &Files{
		links:     make([]wire.LineageLink, 0, benchEdgeCount),
		snapshots: make(map[string]Snapshot, benchNodeCount),
	}
	goals := make([]wire.LineageNode, benchGoalCount)
	issues := make([]wire.LineageNode, benchNodeCount-benchGoalCount)
	at := wire.DateOf(time.Date(2026, time.November, 28, 0, 0, 0, 0, time.UTC))
	for i := range goals {
		goals[i] = wire.LineageNode{Kind: KindDoc, Ref: fmt.Sprintf("agents:doc:bench/work#goals/%d.md", i)}
		graph.snapshots[goals[i].Ref] = Snapshot{Ref: goals[i].Ref, Type: KindDoc, State: SnapshotOpen, UpdatedAt: at}
	}
	for i := range issues {
		issue := wire.LineageNode{Kind: KindIssue, Ref: fmt.Sprintf("github:issue:bench/work#%d", i+1)}
		issues[i] = issue
		state := SnapshotOpen
		if (i/benchGoalCount)%2 != 0 {
			state = SnapshotClosed
		}
		graph.snapshots[issue.Ref] = Snapshot{
			Ref: issue.Ref, Type: KindIssue, State: state, UpdatedAt: at,
			Labels: []string{"feature:planning", fmt.Sprintf("lane:%d", i%10)},
		}
	}
	add := func(from, to wire.LineageNode, rel string) {
		graph.links = append(graph.links, wire.LineageLink{From: from, To: to, Rel: rel, Source: SourceForge, At: at})
	}
	for i, issue := range issues {
		add(issue, goals[i%len(goals)], RelReferences)
		for offset := 1; offset <= 4; offset++ {
			add(issue, issues[(i+offset)%len(issues)], RelBlockedBy)
		}
	}
	for i, goal := range goals {
		for offset := 1; offset <= 5; offset++ {
			add(goal, goals[(i+offset)%len(goals)], RelReferences)
		}
	}
	graph.index()
	return graph, goals[0]
}

// scanTraversalEdges models the edge lookup before the adjacency index, at the same
// scale and without a response cap. It returns edges in the same order as the index.
func (f *Files) scanTraversalEdges(node wire.LineageNode, incoming bool) []wire.LineageLink {
	f.mu.Lock()
	defer f.mu.Unlock()
	node = f.canonLocked(node)
	var edges []wire.LineageLink
	for i := len(f.links) - 1; i >= 0; i-- {
		edge := f.links[i]
		endpoint := edge.From
		if incoming {
			endpoint = edge.To
		}
		if endpoint == node {
			edges = append(edges, edge)
		}
	}
	return edges
}

func goalIssues(edges []wire.LineageLink) []wire.LineageNode {
	var issues []wire.LineageNode
	for _, edge := range edges {
		if edge.Rel == RelReferences && edge.EndedAt == nil && edge.From.Kind == KindIssue {
			issues = append(issues, edge.From)
		}
	}
	return issues
}

func laneIssues(graph *Files) []wire.LineageNode {
	var issues []wire.LineageNode
	nodes := graph.Snapshots()
	for ix := range nodes {
		node := &nodes[ix]
		if node.Type == KindIssue && node.State == SnapshotOpen &&
			slices.Contains(node.Labels, "feature:planning") && slices.Contains(node.Labels, "lane:0") {
			issues = append(issues, wire.LineageNode{Kind: node.Type, Ref: node.Ref})
		}
	}
	return issues
}

type traversalLookup func(wire.LineageNode) []wire.LineageLink

func laneBlockers(lane []wire.LineageNode, forward traversalLookup) []wire.LineageLink {
	var blockers []wire.LineageLink
	for _, issue := range lane {
		for _, edge := range forward(issue) {
			if edge.Rel == RelBlockedBy && edge.EndedAt == nil {
				blockers = append(blockers, edge)
			}
		}
	}
	return blockers
}

type traversalRollup struct {
	open, closed int
	cost         float64
}

func goalRollup(graph *Files, issues []wire.LineageNode, costs map[string]wire.LineageCost) traversalRollup {
	var result traversalRollup
	var total wire.LineageCost
	for _, issue := range issues {
		node, _ := graph.Snapshot(issue.Ref)
		switch node.State {
		case SnapshotOpen:
			result.open++
		case SnapshotClosed:
			result.closed++
		}
		AddCost(&total, costs[issue.Ref])
	}
	result.cost = total.Cost["USD"]
	return result
}

func measureTraversal[T comparable](b *testing.B, want T, run func() T) {
	b.Helper()
	b.ReportAllocs()
	var got T
	for b.Loop() {
		got = run()
	}
	if got != want {
		b.Fatalf("got %+v, want %+v", got, want)
	}
}

// BenchmarkLineageTraversals measures warm reads for goals and lanes (#7702).
// Run from the repo root:
//
//	Go/scripts/go.sh test ./internal/lineage -run '^$' -bench '^BenchmarkLineageTraversals$' -benchmem -count=5
func BenchmarkLineageTraversals(b *testing.B) {
	graph, goal := traversalFixture()
	if len(graph.snapshots) != benchNodeCount || len(graph.links) != benchEdgeCount {
		b.Fatalf("fixture has %d nodes and %d edges", len(graph.snapshots), len(graph.links))
	}
	lane := laneIssues(graph)
	costs := make(map[string]wire.LineageCost, benchNodeCount-benchGoalCount)
	for ref := range graph.snapshots {
		if graph.snapshots[ref].Type == KindIssue {
			costs[ref] = wire.LineageCost{Cost: map[string]float64{"USD": 0.25}}
		}
	}
	for _, mode := range []struct {
		name             string
		forward, reverse traversalLookup
	}{
		{"scan", func(n wire.LineageNode) []wire.LineageLink { return graph.scanTraversalEdges(n, false) },
			func(n wire.LineageNode) []wire.LineageLink { return graph.scanTraversalEdges(n, true) }},
		{"indexed", graph.Forward, graph.Reverse},
	} {
		b.Run(mode.name, func(b *testing.B) {
			b.Run("goal-references", func(b *testing.B) {
				measureTraversal(b, 99, func() int { return len(goalIssues(mode.reverse(goal))) })
			})
			b.Run("lane-query", func(b *testing.B) {
				measureTraversal(b, 500, func() int { return len(laneIssues(graph)) })
			})
			b.Run("lane-blockers", func(b *testing.B) {
				measureTraversal(b, 2_000, func() int { return len(laneBlockers(lane, mode.forward)) })
			})
			b.Run("goal-rollup", func(b *testing.B) {
				measureTraversal(b, traversalRollup{open: 50, closed: 49, cost: 24.75}, func() traversalRollup {
					return goalRollup(graph, goalIssues(mode.reverse(goal)), costs)
				})
			})
		})
	}
}
