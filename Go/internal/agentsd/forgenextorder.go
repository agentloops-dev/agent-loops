package agentsd

import (
	"cmp"
	"container/heap"
	"log/slog"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type nextKey struct {
	hold, priority, size int
	created              *wire.Date
	number               int
	ref                  string
}

func makeNextKey(item wire.ForgeItem, st lineage.Store) nextKey {
	hold, priority, created := onHold(item), item.Priority, item.CreatedAt
	var size int
	if s, ok := st.Snapshot(item.Node.Ref); ok {
		hold, priority, created = hold || s.OnHold, &s.Priority, s.CreatedAt
		size = slices.Index(nextSizes, s.Size)
		if size < 0 {
			size = len(nextSizes)
		}
	} else {
		size = sizeRank(item)
	}
	return nextKey{boolRank(hold), standingRank(wire.ForgeItem{Priority: priority}), size, created,
		refNumber(item.Node.Ref), item.Node.Ref}
}

func (a nextKey) compare(b nextKey) int {
	return cmp.Or(cmp.Compare(a.hold, b.hold), cmp.Compare(a.priority, b.priority),
		cmp.Compare(a.size, b.size), compareLast(a.created, b.created),
		cmp.Compare(a.number, b.number), cmp.Compare(a.ref, b.ref))
}

type nextVertex struct {
	item       wire.ForgeItem
	key        nextKey
	effective  *nextVertex
	dependents []*nextVertex
	incoming   int
	outside    bool
	lanePlace  int
}

func (d *Daemon) nextGraph(items []wire.ForgeItem) []*nextVertex {
	st := d.lineage()
	nodes := make(map[wire.LineageNode]*nextVertex, len(items))
	vertices := make([]*nextVertex, 0, len(items))
	for _, item := range items {
		node := st.Canon(item.Node)
		if nodes[node] == nil {
			v := &nextVertex{item: item, key: makeNextKey(item, st)}
			nodes[node] = v
			vertices = append(vertices, v)
		}
	}

	for node, dependent := range nodes {
		for _, edge := range st.ActiveFrom(node, lineage.RelBlockedBy) {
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
	return cmp.Or(cmp.Compare(a.effective.key.hold, b.effective.key.hold),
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
		if v.incoming == 0 && (!readyOnly || !v.outside) {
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

func (d *Daemon) nextReady(candidates []wire.ForgeItem, epics bool, confirmedBlocked map[wire.LineageNode]bool) ([]wire.ForgeItem, map[wire.LineageNode]nextLane) {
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
			for i, item := range candidates[:len(vertices)] {
				places[item.Node].lanePlace = i
			}
		}
	}
	// Plans and the epic tree may already know about blockers absent from the index.
	for _, v := range vertices {
		v.outside = v.outside || confirmedBlocked[v.item.Node]
	}
	ready := nextHeapOrder(vertices, true, nextMost)
	items := make([]wire.ForgeItem, 0, len(ready))
	for _, v := range ready {
		items = append(items, v.item)
	}
	return items, lanes
}
