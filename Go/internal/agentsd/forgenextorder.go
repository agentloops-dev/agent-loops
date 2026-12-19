package agentsd

import (
	"cmp"
	"container/heap"
	"log/slog"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/forgenext"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type nextKey struct {
	hold, priority, size int
	created              *wire.Date
	number               int
	ref                  string
}

func makeNextKey(item *wire.ForgeItem, st lineage.Store) nextKey {
	hold, priority, created := onHold(item), item.Priority, item.CreatedAt
	var size int
	if s, ok := st.Snapshot(item.Node.Ref); ok {
		hold, priority, created = hold || s.OnHold, &s.Priority, s.CreatedAt
		size = forgenext.SizeRank(slices.Index(nextSizes, s.Size))
	} else {
		size = sizeRank(item)
	}
	return nextKey{boolRank(hold), standingRank(&wire.ForgeItem{Priority: priority}), size, created,
		refNumber(item.Node.Ref), item.Node.Ref}
}

// compare is the one order of nextCompare on the keys: forgenext.Compare (proved, #9311), then
// the ref.
func (a nextKey) compare(b nextKey) int {
	hasA, ageA, hasB, ageB := dateKeys(a.created, b.created)
	return cmp.Or(forgenext.Compare(a.hold, a.priority, a.size, hasA, ageA, a.number,
		b.hold, b.priority, b.size, hasB, ageB, b.number), cmp.Compare(a.ref, b.ref))
}

type nextVertex struct {
	item       wire.ForgeItem
	key        nextKey
	effective  *nextVertex
	dependents []*nextVertex
	blockers   []wire.LineageNode
	incoming   int
	outside    bool
	confirmed  bool
	lanePlace  int
	readyRank  int
}

func (d *Daemon) nextGraph(items []wire.ForgeItem) []*nextVertex {
	st := d.lineage()
	nodes := make(map[wire.LineageNode]*nextVertex, len(items))
	vertices := make([]*nextVertex, 0, len(items))
	for i := range items {
		item := &items[i]
		node := st.Canon(item.Node)
		if nodes[node] == nil {
			v := &nextVertex{item: *item, key: makeNextKey(item, st), readyRank: -1}
			nodes[node] = v
			vertices = append(vertices, v)
		}
	}

	for node, dependent := range nodes {
		for _, edge := range st.ActiveFrom(node, lineage.RelBlockedBy) {
			dependent.blockers = append(dependent.blockers, edge.To)
			if blocker := nodes[edge.To]; blocker != nil {
				blocker.dependents = append(blocker.dependents, dependent)
				dependent.incoming++
			} else if snapshot, ok := st.Snapshot(edge.To.Ref); ok && snapshot.State == lineage.SnapshotOpen {
				dependent.outside = true
			}
		}
	}
	return vertices
}

// nextBlockedOrder places every acyclic candidate after its candidate blockers. Cycles and
// their descendants have no topological first row; append them in key order for inspection.
func nextBlockedOrder(vertices []*nextVertex, ready []wire.ForgeItem, limit int) []*nextVertex {
	byNode := make(map[wire.LineageNode]*nextVertex, len(vertices))
	for _, v := range vertices {
		byNode[v.item.Node] = v
	}
	for rank := range ready {
		if v := byNode[ready[rank].Node]; v != nil {
			v.readyRank = rank
		}
	}
	topological := nextHeapOrder(vertices, false, len(vertices))
	seen := make(map[*nextVertex]bool, len(topological))
	for _, v := range topological {
		seen[v] = true
	}
	var rest []*nextVertex
	for _, v := range vertices {
		if !seen[v] {
			rest = append(rest, v)
		}
	}
	slices.SortFunc(rest, func(a, b *nextVertex) int { return a.key.compare(b.key) })
	topological = append(topological, rest...)
	return topological[:min(limit, len(topological))]
}

// nextCycleVertices identifies vertices left after Kahn's traversal. These cannot be placed
// because they are in, or depend on, a blocker cycle.
func nextCycleVertices(vertices []*nextVertex) map[wire.LineageNode]bool {
	remaining := make(map[*nextVertex]int, len(vertices))
	queue := make([]*nextVertex, 0, len(vertices))
	for _, v := range vertices {
		remaining[v] = v.incoming
		if v.incoming == 0 {
			queue = append(queue, v)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, d := range queue[i].dependents {
			remaining[d]--
			if remaining[d] == 0 {
				queue = append(queue, d)
			}
		}
	}
	cyclic := map[wire.LineageNode]bool{}
	for _, v := range vertices {
		if remaining[v] > 0 {
			cyclic[v.item.Node] = true
		}
	}
	return cyclic
}

func (d *Daemon) nextWaitsFor(v *nextVertex, cyclic map[wire.LineageNode]bool) []wire.ForgeNextWait {
	st := d.lineage()
	waits := make([]wire.ForgeNextWait, 0, len(v.blockers))
	for _, node := range v.blockers {
		if wait, ok := d.nextWait(st, node, cyclic); ok {
			waits = append(waits, wait)
		}
	}
	slices.SortFunc(waits, func(a, b wire.ForgeNextWait) int { return strings.Compare(a.Ref, b.Ref) })
	return waits
}

func (d *Daemon) nextWait(st lineage.Store, node wire.LineageNode, cyclic map[wire.LineageNode]bool) (wire.ForgeNextWait, bool) {
	snapshot, exists := st.Snapshot(node.Ref)
	if exists && snapshot.State != lineage.SnapshotOpen {
		return wire.ForgeNextWait{}, false
	}
	why, title := "open", node.Ref
	if exists {
		title = snapshot.Title
		if snapshot.OnHold {
			why = "onHold"
		}
	}
	if cyclic[node] {
		why = "cycle"
	}
	if title == "" {
		title = node.Ref
	}
	return wire.ForgeNextWait{Ref: node.Ref, Title: title, Why: why, WorkedOn: d.nextWaitWorkers(st, node)}, true
}

func (d *Daemon) nextWaitWorkers(st lineage.Store, node wire.LineageNode) []wire.ForgeNextWorker {
	workers := []wire.ForgeNextWorker{}
	for _, edge := range st.Reverse(node) {
		if worker, ok := d.nextWaitWorker(st, &edge); ok {
			workers = append(workers, worker)
		}
	}
	return workers
}

func (d *Daemon) nextWaitWorker(st lineage.Store, edge *wire.LineageLink) (wire.ForgeNextWorker, bool) {
	kind := ""
	if edge.From.Kind == lineage.KindSession && edge.Rel == lineage.RelWorksOn {
		kind = "session"
	}
	if edge.From.Kind == lineage.KindPR && (edge.Rel == lineage.RelFixes || edge.Rel == lineage.RelCloses) {
		kind = "pr"
	}
	if kind == "" {
		return wire.ForgeNextWorker{}, false
	}
	snapshot, exists := st.Snapshot(edge.From.Ref)
	if kind == "pr" && (!exists || snapshot.State != lineage.SnapshotOpen) {
		return wire.ForgeNextWorker{}, false
	}
	name := edge.From.Ref
	if exists && snapshot.Title != "" {
		name = snapshot.Title
	}
	if kind == "session" {
		name = d.nextSessionName(edge.From)
	}
	return wire.ForgeNextWorker{Kind: kind, Ref: edge.From.Ref, Name: name}, true
}

func (d *Daemon) nextSessionName(node wire.LineageNode) string {
	list := d.Store.Agents()
	for i := range list {
		agent := &list[i]
		if d.sessionNode(agent.ID) != node || agent.State == wire.AgentStateArchived {
			continue
		}
		if agent.Title != nil && *agent.Title != "" {
			return *agent.Title
		}
		return string(agent.ID)
	}
	return node.Ref
}

// nextEffectiveKeys visits the acyclic part of the graph in reverse dependency order.
// Kahn's traversal leaves cycles and their descendants out of key inheritance.
func nextEffectiveKeys(vertices []*nextVertex) {
	remaining := make(map[*nextVertex]int, len(vertices))
	order := make([]*nextVertex, 0, len(vertices))
	for _, v := range vertices {
		v.effective = v
		remaining[v] = v.incoming
		if v.incoming == 0 {
			order = append(order, v)
		}
	}
	for i := 0; i < len(order); i++ {
		for _, dependent := range order[i].dependents {
			remaining[dependent]--
			if remaining[dependent] == 0 {
				order = append(order, dependent)
			}
		}
	}
	if len(order) < len(vertices) {
		slog.Warn("forge/next: blocker cycle", "unplaced", len(vertices)-len(order))
	}
	for i := len(order) - 1; i >= 0; i-- {
		v := order[i]
		if v.outside || v.key.hold != 0 {
			continue
		}
		for _, dependent := range v.dependents {
			if remaining[dependent] == 0 && !dependent.outside && dependent.key.hold == 0 &&
				dependent.effective.key.compare(v.effective.key) < 0 {
				v.effective = dependent.effective
			}
		}
	}
}

type nextHeap []*nextVertex

func (h nextHeap) Len() int      { return len(h) }
func (h nextHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h nextHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	ready := cmp.Compare(a.readyRank, b.readyRank)
	if a.readyRank < 0 || b.readyRank < 0 {
		ready = cmp.Compare(boolRank(b.readyRank >= 0), boolRank(a.readyRank >= 0))
	}
	return cmp.Or(ready, cmp.Compare(a.effective.key.hold, b.effective.key.hold),
		cmp.Compare(min(a.lanePlace, a.effective.lanePlace), min(b.lanePlace, b.effective.lanePlace)),
		a.effective.key.compare(b.effective.key), a.key.compare(b.key)) < 0
}
func (h *nextHeap) Push(v any) { *h = append(*h, v.(*nextVertex)) }
func (h *nextHeap) Pop() any {
	last := len(*h) - 1
	v := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	return v
}

// nextHeapOrder runs Kahn's heap traversal. The ready view needs only its roots:
// placing a blocked vertex cannot change the relative order of the initial roots.
func nextHeapOrder(vertices []*nextVertex, readyOnly bool, limit int) []*nextVertex {
	queue := make(nextHeap, 0, len(vertices))
	remaining := make(map[*nextVertex]int)
	for _, v := range vertices {
		admit := v.incoming == 0
		if readyOnly {
			admit = forgenext.Admit(v.incoming, v.outside, v.confirmed)
		}
		if admit {
			queue = append(queue, v)
		}
		if !readyOnly {
			remaining[v] = v.incoming
		}
	}
	heap.Init(&queue)
	order := make([]*nextVertex, 0, min(limit, len(vertices)))
	for queue.Len() > 0 && len(order) < limit {
		v := heap.Pop(&queue).(*nextVertex)
		order = append(order, v)
		if !readyOnly {
			for _, dependent := range v.dependents {
				remaining[dependent]--
				if remaining[dependent] == 0 {
					heap.Push(&queue, dependent)
				}
			}
		}
	}
	return order
}

func (d *Daemon) nextReady(candidates []wire.ForgeItem, epics bool, confirmedBlocked map[wire.LineageNode]bool) ([]*nextVertex, map[wire.LineageNode]nextLane) {
	vertices := d.nextGraph(candidates)
	nextEffectiveKeys(vertices)
	var lanes map[wire.LineageNode]nextLane
	if !epics {
		lanes = d.nextIssueLanes(candidates)
		if len(lanes) > 0 {
			slices.SortFunc(vertices, func(a, b *nextVertex) int { return a.key.compare(b.key) })
			places := make(map[wire.LineageNode]*nextVertex, len(vertices))
			for i, v := range vertices {
				candidates[i] = v.item
				places[v.item.Node] = v
			}
			nextLaneSlots(candidates[:len(vertices)], lanes)
			list := candidates[:len(vertices)]
			for i := range list {
				item := &list[i]
				places[item.Node].lanePlace = i
			}
		}
	}
	// Plans and the epic tree may already know about blockers absent from the index.
	for _, v := range vertices {
		v.confirmed = confirmedBlocked[v.item.Node]
	}
	return nextHeapOrder(vertices, true, nextMost), lanes
}
