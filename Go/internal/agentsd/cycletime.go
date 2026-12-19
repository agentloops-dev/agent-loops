package agentsd

import (
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type cycleTimeBounds struct {
	firstHour, lastHour string
	firstDay, lastDay   string
}

type cycleFixerIndex struct {
	byRef        map[string]wire.LineageCostNode
	allFixers    map[string][]wire.LineageCostNode
	mergedFixers map[string][]wire.LineageCostNode
}

// cycletimeHistory is cycletime/history at now, of the PRs in repos (nil: every repo; #8773,
// #9501).
func (d *Daemon) cycletimeHistory(now time.Time, repos repoSet) wire.CycleTimeHistory {
	h := wire.CycleTimeHistory{Hours: map[string]wire.CycleTimeBucket{},
		Days: map[string]wire.CycleTimeBucket{}, Now: hourStamp(now), TimeZone: zoneName()}
	bounds := cycleTimeBounds{
		firstHour: oldestHour(now, usageHoursKept), lastHour: hourStamp(now),
		firstDay: oldestDay(now, usageDaysKept), lastDay: dayStamp(now),
	}

	d.workMu.Lock()
	defer d.workMu.Unlock()
	nodes, noStart := cycleNodes(d.costLedgerLocked().Nodes, repos, wire.DateOf(now.AddDate(0, 0, -usageDaysKept)))
	index := cycleFixerIndexFrom(nodes)
	covered := map[string]bool{}
	list := lineage.Landings(nodes)
	for i := range list {
		l := &list[i]
		if l.Cycle == nil {
			continue
		}
		covered[l.Ref] = true
		bounds.addSample(&h, l.At, index.sample(*l))
	}

	for i := range noStart {
		n := &noStart[i]
		if !cycleCovered(n.Fixes, covered) {
			bounds.addNoStart(&h, n.EndedAt.Time())
		}
	}
	return h
}

// cycleNodes is what cycletime/history reads of the ledger (#9493), in three passes and with
// no sort, so the work after it is O(k log k) in this project's last usageDaysKept days, not
// the ledger: the issues in repos that a PR merged or reverted since since fixes (none of
// them an epic by parent), and all the PRs that fix them; and the merged or reverted PRs in
// repos that ended since since. An issue lands when its last fixer merged, so one that lands
// in the days has a fixer here; one whose last fixer was reverted in the days is here too,
// so that revert is still covered by its landing.
func cycleNodes(ledger map[string]wire.LineageCostNode, repos repoSet, since wire.Date) (nodes, noStart []wire.LineageCostNode) {
	issues := map[string]bool{}
	parents := map[string]bool{}
	for _, n := range ledger { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if n.Parent != nil {
			parents[*n.Parent] = true
		}
		if !cycleNoStart(&n) || *n.EndedAt < since {
			continue
		}
		for _, f := range n.Fixes {
			issues[f] = true
		}
		if repos.has(deref(n.Repo)) {
			noStart = append(noStart, n)
		}
	}
	kept := map[string]bool{}
	for _, n := range ledger { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if n.Node.Kind != lineage.KindIssue || !issues[n.Node.Ref] || parents[n.Node.Ref] {
			continue
		}
		// The repo field may be missing. Use the issue ref before applying the scope (#9501).
		repo := deref(n.Repo)
		if repo == "" {
			repo = lineage.RepoOf(n.Node)
		}
		if repos.has(repo) {
			kept[n.Node.Ref] = true
			nodes = append(nodes, n)
		}
	}
	for _, n := range ledger { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if n.Node.Kind == lineage.KindPR && slices.ContainsFunc(n.Fixes, func(f string) bool { return kept[f] }) {
			nodes = append(nodes, n)
		}
	}
	return nodes, noStart
}

func cycleFixerIndexFrom(nodes []wire.LineageCostNode) cycleFixerIndex {
	index := cycleFixerIndex{
		byRef:        map[string]wire.LineageCostNode{},
		allFixers:    map[string][]wire.LineageCostNode{},
		mergedFixers: map[string][]wire.LineageCostNode{},
	}
	for i := range nodes {
		n := &nodes[i]
		index.byRef[n.Node.Ref] = *n
		if n.Node.Kind != lineage.KindPR {
			continue
		}
		for _, f := range n.Fixes {
			index.allFixers[f] = append(index.allFixers[f], *n)
			if n.Outcome != nil && *n.Outcome == lineage.OutcomeMerged && n.EndedAt != nil {
				index.mergedFixers[f] = append(index.mergedFixers[f], *n)
			}
		}
	}
	return index
}

func (index cycleFixerIndex) sample(l lineage.Landing) wire.CycleTimeSample {
	s := wire.CycleTimeSample{Cycle: *l.Cycle, Level: l.Level, Repo: l.Repo}
	if s.Repo == "" {
		s.Repo = lineage.RepoOf(index.byRef[l.Ref].Node)
	}
	fixers := index.allFixers[l.Ref]
	starts := make([]*wire.Date, 0, 1+len(fixers))
	starts = append(starts, index.byRef[l.Ref].StartedAt)
	for i := range fixers {
		starts = append(starts, fixers[i].StartedAt)
	}
	if start := earliestDate(starts...); start != nil {
		opened := index.opened(l.Ref)
		if opened != nil && *opened >= *start && *opened <= l.Merged {
			coding, prTime := float64(*opened-*start), float64(l.Merged-*opened)
			s.Coding, s.Pr = &coding, &prTime
		}
	}
	return s
}

func (index cycleFixerIndex) opened(ref string) *wire.Date {
	var opened *wire.Date
	merged := index.mergedFixers[ref]
	for i := range merged {
		opened = earliestDate(opened, merged[i].OpenedAt)
	}
	return opened
}

func (bounds cycleTimeBounds) addSample(h *wire.CycleTimeHistory, at time.Time, s wire.CycleTimeSample) {
	if hour := hourStamp(at); hour >= bounds.firstHour && hour <= bounds.lastHour {
		addCycleSample(h.Hours, hour, s)
	}
	if day := dayStamp(at); day >= bounds.firstDay && day <= bounds.lastDay {
		addCycleSample(h.Days, day, s)
	}
}

func (bounds cycleTimeBounds) addNoStart(h *wire.CycleTimeHistory, at time.Time) {
	if hour := hourStamp(at); hour >= bounds.firstHour && hour <= bounds.lastHour {
		addCycleNoStart(h.Hours, hour)
	}
	if day := dayStamp(at); day >= bounds.firstDay && day <= bounds.lastDay {
		addCycleNoStart(h.Days, day)
	}
}

func cycleNoStart(n *wire.LineageCostNode) bool {
	return n.Node.Kind == lineage.KindPR && n.Outcome != nil && n.EndedAt != nil &&
		(*n.Outcome == lineage.OutcomeMerged || *n.Outcome == lineage.OutcomeReverted)
}

func earliestDate(dates ...*wire.Date) *wire.Date {
	var out *wire.Date
	for _, d := range dates {
		if d != nil && (out == nil || *d < *out) {
			out = d
		}
	}
	return out
}

func cycleCovered(fixes []string, covered map[string]bool) bool {
	for _, f := range fixes {
		if covered[f] {
			return true
		}
	}
	return false
}

func addCycleSample(buckets map[string]wire.CycleTimeBucket, stamp string, s wire.CycleTimeSample) {
	b := buckets[stamp]
	b.Samples = append(b.Samples, s)
	buckets[stamp] = b
}

func addCycleNoStart(buckets map[string]wire.CycleTimeBucket, stamp string) {
	b := buckets[stamp]
	if b.Samples == nil {
		b.Samples = []wire.CycleTimeSample{}
	}
	b.NoStart++
	buckets[stamp] = b
}
