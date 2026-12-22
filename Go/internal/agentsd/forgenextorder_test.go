package agentsd

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func linkNextVertices(blocker, dependent *nextVertex) {
	blocker.dependents = append(blocker.dependents, dependent)
	dependent.incoming++
}

func TestNextEffectiveKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		edges   [][2]int
		held    []int
		outside []int
		want    []int
	}{
		{name: "chain", edges: [][2]int{{3, 2}, {2, 0}}, want: []int{3, 1}},
		{name: "shared witness", edges: [][2]int{{3, 0}, {2, 0}}, want: []int{2, 3, 1}},
		{name: "best of two", edges: [][2]int{{3, 1}, {3, 0}}, want: []int{3, 2}},
		{name: "held dependent", edges: [][2]int{{3, 0}}, held: []int{0}, want: []int{1, 2, 3}},
		{name: "held blocker", edges: [][2]int{{3, 0}}, held: []int{3}, want: []int{1, 2, 3}},
		{name: "outside blocker", edges: [][2]int{{3, 0}}, outside: []int{0}, want: []int{1, 2, 3}},
		{name: "cycle and descendant", edges: [][2]int{{2, 3}, {3, 2}, {2, 0}, {1, 0}}, want: []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vertices := make([]*nextVertex, 4)
			for i := range vertices {
				vertices[i] = &nextVertex{key: nextKey{number: i, hold: boolRank(slices.Contains(tc.held, i))},
					outside: slices.Contains(tc.outside, i)}
			}
			for _, edge := range tc.edges {
				linkNextVertices(vertices[edge[0]], vertices[edge[1]])
			}
			nextEffectiveKeys(vertices)
			got := nextNumbers(nextHeapOrder(vertices, true, nextMost))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ready order = %v, want %v", got, tc.want)
			}
		})
	}
}

func nextNumbers(vertices []*nextVertex) []int {
	numbers := make([]int, 0, len(vertices))
	for _, v := range vertices {
		numbers = append(numbers, v.key.number)
	}
	return numbers
}

func TestNextHeapDAG(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(8216, 1)) //nolint:gosec // G404: a fixed seed makes DAG test failures reproducible.
	for range 40 {
		nodes := randomNextDAG(rng, 40)
		nextEffectiveKeys(nodes)
		plan := nextHeapOrder(nodes, false, len(nodes))
		checkNextDAG(t, nodes, plan)

		rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
		nextEffectiveKeys(nodes)
		if !slices.Equal(plan, nextHeapOrder(nodes, false, len(nodes))) {
			t.Fatal("order changed after shuffling")
		}
	}
}

func TestNextBlockedOrderKeepsTheReadyOrder(t *testing.T) {
	first := &nextVertex{item: wire.ForgeItem{Node: wire.LineageNode{Ref: "first"}}, key: nextKey{number: 3}, readyRank: -1}
	second := &nextVertex{item: wire.ForgeItem{Node: wire.LineageNode{Ref: "second"}}, key: nextKey{number: 1}, readyRank: -1}
	blocker := &nextVertex{item: wire.ForgeItem{Node: wire.LineageNode{Ref: "blocker"}}, key: nextKey{number: 2}, readyRank: -1}
	dependent := &nextVertex{item: wire.ForgeItem{Node: wire.LineageNode{Ref: "dependent"}}, key: nextKey{number: 0}, readyRank: -1}
	for _, v := range []*nextVertex{first, second, blocker, dependent} {
		v.effective = v
	}
	linkNextVertices(blocker, dependent)
	ready := []wire.ForgeItem{first.item, second.item}
	got := nextBlockedOrder([]*nextVertex{first, second, blocker, dependent}, ready, 4)
	if !slices.Equal(got, []*nextVertex{first, second, blocker, dependent}) {
		t.Fatalf("order = %v", nextNumbers(got))
	}
}

func randomNextDAG(rng *rand.Rand, count int) []*nextVertex {
	nodes := make([]*nextVertex, count)
	for i := range nodes {
		nodes[i] = &nextVertex{key: nextKey{number: i, priority: rng.IntN(4)}, outside: rng.IntN(5) == 0}
	}
	for i, v := range nodes {
		for _, dependent := range nodes[:i] {
			if rng.IntN(8) == 0 {
				linkNextVertices(v, dependent)
			}
		}
	}
	return nodes
}

func checkNextDAG(t *testing.T, nodes, plan []*nextVertex) {
	t.Helper()
	if len(plan) != len(nodes) {
		t.Fatalf("placed %d of %d vertices", len(plan), len(nodes))
	}
	var ready []*nextVertex
	positions := make(map[*nextVertex]int, len(nodes))
	for i, v := range plan {
		positions[v] = i
		if v.incoming == 0 && !v.outside {
			ready = append(ready, v)
		}
		if v.effective.key.compare(v.key) > 0 {
			t.Fatal("effective key got worse")
		}
	}
	for _, v := range nodes {
		for _, dependent := range v.dependents {
			if positions[v] >= positions[dependent] {
				t.Fatal("dependent passed its blocker")
			}
		}
	}
	if !slices.Equal(ready, nextHeapOrder(nodes, true, len(nodes))) {
		t.Fatal("ready order differs from the plan projection")
	}
}

func TestForgeNextInheritsSnapshotKey(t *testing.T) {
	t.Parallel()
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	repo := forgeRepo{"github", "alexec/agents"}
	gh.open = []githubmcp.Item{
		planIssue(10, "open"), planIssue(11, "open", "priority:medium"),
		planIssue(12, "open", "priority:low"), planIssue(13, "open", "priority:high"),
	}
	gh.blockers = map[int][]githubmcp.Ref{
		10: {{Repo: repo.path, Number: 12, Open: true}},
		11: {{Repo: repo.path, Number: 14, Open: false}},
		13: {{Repo: repo.path, Number: 99, Open: true}},
	}
	st := d.lineage()
	_, err := st.MergeSnapshot(lineage.Snapshot{
		Ref: repo.issue(10).Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen, Priority: "high", Size: "S",
	}, []wire.LineageLinkRequest{{To: repo.issue(12), Rel: lineage.RelBlockedBy}}, time.Now())
	must(t, err)
	_, err = st.MergeSnapshot(lineage.Snapshot{
		Ref: repo.issue(11).Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen, Priority: "medium",
	}, []wire.LineageLinkRequest{{To: repo.issue(14), Rel: lineage.RelBlockedBy}}, time.Now())
	must(t, err)
	must(t, st.PutSnapshot(lineage.Snapshot{
		Ref: repo.issue(14).Ref, Type: lineage.KindIssue, State: lineage.SnapshotClosed,
	}))

	got, err := d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder})
	must(t, err)
	if len(got.Rows) != 2 || got.Rows[0].Item.Node != repo.issue(12) || got.Rows[1].Item.Node != repo.issue(11) {
		t.Fatalf("rows = %v", nextRows(t, got))
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if len(gh.blocked) != 1 || !slices.Equal(gh.blocked[0], []int{12, 13, 11}) {
		t.Fatalf("wanted one confirmation of the selected rows, got %v", gh.blocked)
	}
}

func TestForgeNextBlockedView(t *testing.T) {
	t.Parallel()
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	repo := forgeRepo{"github", "alexec/agents"}
	gh.open = []githubmcp.Item{planIssue(10, "open", "priority:high"), planIssue(12, "open", "priority:low")}
	gh.blockers = map[int][]githubmcp.Ref{10: {{Repo: repo.path, Number: 12, Open: true}}}
	st := d.lineage()
	_, err := st.MergeSnapshot(lineage.Snapshot{Ref: repo.issue(10).Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen,
		Title: "Dependent", Priority: "high"}, []wire.LineageLinkRequest{{To: repo.issue(12), Rel: lineage.RelBlockedBy}}, time.Now())
	must(t, err)
	must(t, st.PutSnapshot(lineage.Snapshot{Ref: repo.issue(12).Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen,
		Title: "Blocker", Priority: "low"}))

	got, err := d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder, Blocked: new(true)})
	must(t, err)
	if len(got.Rows) != 2 || got.Rows[0].Item.Node != repo.issue(12) || got.Rows[1].Item.Node != repo.issue(10) {
		t.Fatalf("blocked rows = %v", nextRows(t, got))
	}
	if !got.Rows[0].Ready || got.Rows[0].OwnKey[0] != "priority low" || got.Rows[0].WaitsFor == nil {
		t.Fatalf("ready blocker row = %+v", got.Rows[0])
	}
	dependent := got.Rows[1]
	if dependent.Ready || len(dependent.WaitsFor) != 1 || dependent.WaitsFor[0].Ref != repo.issue(12).Ref || dependent.WaitsFor[0].Why != "open" {
		t.Fatalf("blocked dependent row = %+v", dependent)
	}
	ranks := make(map[wire.LineageNode]int)
	defaultView, err := d.forgeNextWithRanks(t.Context(), wire.ForgeNextRequest{Folder: folder}, ranks)
	must(t, err)
	rank, ok := ranks[repo.issue(12)]
	if !ok || rank != itemPriorityRank(&wire.ForgeItem{Priority: new("high")}) || !autopilotAllows(wire.AutopilotModeHigh, rank) {
		t.Fatalf("ready blocker eligibility: rank = %d, present = %v", rank, ok)
	}
	var readyProjection []wire.LineageNode
	for _, row := range got.Rows {
		if row.Ready {
			readyProjection = append(readyProjection, row.Item.Node)
		}
	}
	defaultRows := make([]wire.LineageNode, 0, len(defaultView.Rows))
	for _, row := range defaultView.Rows {
		defaultRows = append(defaultRows, row.Item.Node)
	}
	if !slices.Equal(readyProjection, defaultRows) {
		t.Fatalf("ready projection %v != default rows %v", readyProjection, defaultRows)
	}
}

// #8276: a blocker that only the forge's read knows, with no lineage link yet, still makes the row
// wait in the blocked view, as the default view leaves it out.
func TestForgeNextBlockedViewKeepsAForgeBlocker(t *testing.T) {
	t.Parallel()
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	repo := forgeRepo{"github", "alexec/agents"}
	gh.open = []githubmcp.Item{planIssue(10, "open", "priority:high"), planIssue(11, "open")}
	gh.blockers = map[int][]githubmcp.Ref{10: {{Repo: repo.path, Number: 99, Open: true}}}

	got, err := d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder, Blocked: new(true)})
	must(t, err)
	ready := map[wire.LineageNode]bool{}
	for _, row := range got.Rows {
		ready[row.Item.Node] = row.Ready
	}
	if len(got.Rows) != 2 || ready[repo.issue(10)] || !ready[repo.issue(11)] {
		t.Fatalf("blocked rows = %v, ready = %v", nextRows(t, got), ready)
	}
	defaultView, err := d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder})
	must(t, err)
	if len(defaultView.Rows) != 1 || defaultView.Rows[0].Item.Node != repo.issue(11) {
		t.Fatalf("default rows = %v", nextRows(t, defaultView))
	}
}

func TestNextHeapCut(t *testing.T) {
	t.Parallel()
	nodes := make([]*nextVertex, nextMost+2)
	for i := range nodes {
		nodes[i] = &nextVertex{key: nextKey{number: i}}
	}
	linkNextVertices(nodes[nextMost+1], nodes[0])
	nextEffectiveKeys(nodes)
	got := nextNumbers(nextHeapOrder(nodes, true, nextMost))
	if len(got) != nextMost || got[0] != nextMost+1 || got[nextMost-1] != nextMost-1 {
		t.Fatalf("ready order = %v", got)
	}
}

func BenchmarkNextHeap5000(b *testing.B) {
	const count = 5000
	nodes := make([]*nextVertex, count)
	for i := range nodes {
		nodes[i] = &nextVertex{key: nextKey{number: i, priority: i % 4}}
	}
	for i := range count / 2 {
		linkNextVertices(nodes[count/2+i], nodes[i])
		linkNextVertices(nodes[count/2+i], nodes[(i+1)%(count/2)])
	}
	b.ReportAllocs()
	for b.Loop() {
		nextEffectiveKeys(nodes)
		nextHeapOrder(nodes, true, nextMost)
	}
}
