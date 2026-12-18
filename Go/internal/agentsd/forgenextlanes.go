package agentsd

import (
	"cmp"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type nextLane struct {
	ref, title string
	filter     laneFilter
}

func (d *Daemon) nextIssueOrder(items []wire.ForgeItem) {
	nextOrder(items)
	if lanes := d.nextIssueLanes(items); len(lanes) > 0 {
		nextLaneSlots(items, lanes)
	}
}

// nextIssueLanes finds the first matching lane for each issue.
func (d *Daemon) nextIssueLanes(items []wire.ForgeItem) map[wire.LineageNode]nextLane {
	st := d.lineage()
	byRepo := map[forgeRepo][]nextLane{}
	membership := map[wire.LineageNode]nextLane{}
	for j := range items {
		item := &items[j]
		repo, _, ok := nodeOfRepo(item.Node)
		if !ok || repo.forge != "github" {
			continue
		}
		lanes, loaded := byRepo[repo]
		if !loaded {
			_, docs := d.issuePlanningDocs(repo, st)
			for i := range docs {
				doc := &docs[i]
				if filter, err := d.laneFilters.filter(*doc); err == nil {
					lanes = append(lanes, nextLane{doc.Ref, doc.Title, filter})
				}
			}
			slices.SortFunc(lanes, func(a, b nextLane) int { return cmp.Compare(a.ref, b.ref) })
			byRepo[repo] = lanes
		}
		if lane := nextLaneOf(st, item, repo, lanes); lane.ref != "" {
			membership[item.Node] = lane
		}
	}
	return membership
}

// nextLaneSlots preserves the configured order within each lane's slots.
func nextLaneSlots(items []wire.ForgeItem, membership map[wire.LineageNode]nextLane) {
	// Start with the legacy slot order, with unassigned issues last among
	// issues with the same hold status.
	slices.SortStableFunc(items, func(a, b wire.ForgeItem) int {
		return cmp.Or(cmp.Compare(boolRank(onHold(&a)), boolRank(onHold(&b))),
			cmp.Compare(boolRank(membership[a.Node].ref == ""), boolRank(membership[b.Node].ref == "")))
	})
	type laneSlots struct {
		ref  string
		held bool
	}
	slots := map[laneSlots][]int{}
	for i := range items {
		item := &items[i]
		if lane, ok := membership[item.Node]; ok && !lane.filter.forgeNext {
			key := laneSlots{lane.ref, onHold(item)}
			slots[key] = append(slots[key], i)
		}
	}
	for _, indices := range slots {
		if len(indices) < 2 {
			continue
		}
		members := make([]wire.ForgeItem, 0, len(indices))
		for _, i := range indices {
			members = append(members, items[i])
		}
		newestFirst := membership[members[0].Node].filter.newestFirst
		slices.SortStableFunc(members, func(a, b wire.ForgeItem) int {
			if newestFirst {
				return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			return cmp.Compare(a.UpdatedAt, b.UpdatedAt)
		})
		for i, slot := range indices {
			items[slot] = members[i]
		}
	}
}

func nextLaneOf(st lineage.Store, item *wire.ForgeItem, repo forgeRepo, lanes []nextLane) nextLane {
	if len(lanes) == 0 {
		return nextLane{}
	}
	refs := st.ActiveFrom(st.Canon(item.Node), lineage.RelReferences)
	for _, lane := range lanes {
		if slices.ContainsFunc(refs, func(edge wire.LineageLink) bool {
			return edge.To.Kind == lineage.KindLane && edge.To.Ref == lane.ref
		}) {
			return lane
		}
	}
	labels := make([]string, 0, len(item.Labels))
	for _, label := range item.Labels {
		labels = append(labels, label.Name)
	}
	hasParent := item.Parent != nil
	for _, lane := range lanes {
		if match, _ := lane.filter.matches(item.State, labels, false, &hasParent); lane.filter.topic == repo.path && match {
			return lane
		}
	}
	return nextLane{}
}
