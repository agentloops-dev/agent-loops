package lineage

import (
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// lineage/forecast (#4526; the method is the #4523 spike's, specs/4533-forecasting/spec.md):
//
//   - A landing is an issue (not an epic) that landed with a merged PR: History's issues.
//   - When a milestone lands is method H (milestone.go): ThroughputDraws draws, each resampling
//     hours of the last ThroughputWindow and keeping each landing in an hour with the chance
//     share, counting hours until its open items are done. P50 and P85, no P10.
//   - A week's and a month's spend resample the window's days; service levels are each level's
//     P50 and P85 cycle time in the window.
//
// Forecasts per epic are gone (#10156).

const (
	// ThroughputWindow is how far back the throughput, the spend and the service levels look.
	ThroughputWindow = 14 * 24 * time.Hour
	// ThroughputMinHistory is the least history a forecast is made from.
	ThroughputMinHistory = 7 * 24 * time.Hour
	// ThroughputMinGroups is the fewest closed milestones a share is made from.
	ThroughputMinGroups = 5
	// ThroughputDraws is each simulation's draws.
	ThroughputDraws = 1000
	// ServiceLevelMin is the fewest issues of a level that make its service level.
	ServiceLevelMin = 5
	// throughputMaxHours stops a draw that would never finish: a year.
	throughputMaxHours = 365 * 24
)

// Why there is no landing date.
const (
	NoForecastHistory   = "less than 7 days of landings"
	NoForecastNoLanding = "no landings in the window"
	NoForecastTooSlow   = "more than a year at this pace"
)

// Landing is an issue that landed: History's, with its repo, epic, milestone and level.
type Landing struct {
	Past
	Repo, Parent, Milestone string
	At                      time.Time
}

// Landings is the issues in nodes that landed with a merged PR, no epic (labelled one, or
// another issue's parent), oldest first.
func Landings(nodes []wire.LineageCostNode) []Landing {
	byRef := map[string]wire.LineageCostNode{}
	parents := map[string]bool{}
	for ix := range nodes {
		n := &nodes[ix]
		byRef[n.Node.Ref] = *n
		if n.Parent != nil {
			parents[*n.Parent] = true
		}
	}
	var out []Landing
	history := History(nodes)
	for ix := range history {
		p := &history[ix]
		if parents[p.Ref] {
			continue
		}
		n := byRef[p.Ref]
		l := Landing{Past: *p, Repo: deref(n.Repo), At: p.Merged.Time()}
		if n.Parent != nil {
			l.Parent = *n.Parent
		}
		l.Milestone = deref(n.Milestone)
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(a, b Landing) int { return a.At.Compare(b.At) })
	return out
}

// inRepo is the landings in repo; all of them for "".
func inRepo(landings []Landing, repo string) []Landing {
	if repo == "" {
		return landings
	}
	var out []Landing
	for ix := range landings {
		l := &landings[ix]
		if SameRepo(l.Repo, repo) {
			out = append(out, *l)
		}
	}
	return out
}

// groupShare is a group's landings, mine, over all of its repo's landings from its start (the
// first work on one of starts, else its first landing) to its last landing, by the hour.
func groupShare(mine []Landing, starts []wire.LineageCostNode, landings []Landing) (float64, bool) {
	start, end := mine[0].At, mine[0].At
	for ix := range mine {
		l := &mine[ix]
		start, end = minTime(start, l.At), laterOf(end, l.At)
	}
	for ix := range starts {
		n := &starts[ix]
		if s := StartOf(*n); s != nil {
			start = minTime(start, s.Time())
		}
	}
	start, end = start.Truncate(time.Hour), end.Truncate(time.Hour).Add(time.Hour)
	all := 0
	inIt := inRepo(landings, mine[0].Repo)
	for ix := range inIt {
		l := &inIt[ix]
		if !l.At.Before(start) && l.At.Before(end) {
			all++
		}
	}
	if all == 0 {
		return 0, false
	}
	return float64(len(mine)) / float64(all), true
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// HourBins is the landings in each hour of the ThroughputWindow before now, oldest first. ok is
// false with less than ThroughputMinHistory of landings before now.
func HourBins(landings []Landing, now time.Time) ([]int, bool) {
	since := now.Add(-ThroughputWindow)
	bins := make([]int, int(ThroughputWindow/time.Hour))
	first := now
	for ix := range landings {
		l := &landings[ix]
		if !l.At.Before(now) {
			continue
		}
		first = minTime(first, l.At)
		if !l.At.Before(since) {
			bins[int(l.At.Sub(since)/time.Hour)]++
		}
	}
	return bins, now.Sub(first) >= ThroughputMinHistory
}

// LandsIn is how many hours from now open items take, P50 and P85, by method H: each draw
// resamples hours of bins and keeps each landing in one with the chance share, times keep's
// for the hour (a what-if's lanes, #4531; nil keeps them all). ok is false when P85 is past
// throughputMaxHours.
func LandsIn(bins []int, keep []float64, share float64, open int, rng *rand.Rand) (p50, p85 float64, ok bool) {
	hours := make([]float64, ThroughputDraws)
	for i := range hours {
		done, h := 0, 0
		for done < open && h < throughputMaxHours {
			b := rng.IntN(len(bins))
			chance := share * keepAt(keep, b)
			for range bins[b] {
				if rng.Float64() < chance {
					done++
				}
			}
			h++
		}
		hours[i] = float64(h)
	}
	slices.Sort(hours)
	p50, p85 = hours[ThroughputDraws/2], hours[ThroughputDraws*85/100]
	return p50, p85, p85 < throughputMaxHours
}

// ForecastOf is lineage/forecast from nodes at now with no milestone: the spend, the service
// levels and what the window assumes, over every repo. With a what-if (#4531), its lanes move
// the spend, and its mix the dollars. The burn is the allowances', not the store's: the daemon
// adds it. Forecasts per epic are gone (#10156).
func ForecastOf(nodes []wire.LineageCostNode, now time.Time, w WhatIf) wire.LineageForecast {
	f, _, _, _ := forecastIn(nodes, Landings(nodes), "", now, w)
	return f
}

// forecastIn is what every forecast says from landings (of nodes, in repo) at now: the
// window's landings, the service levels, what the window assumes (#4531) and, with enough
// history, the spend; and the window's hours. With a what-if, the spend is the what-if's, and
// wi is what the dates and the estimate to complete take from it.
func forecastIn(nodes []wire.LineageCostNode, landings []Landing, repo string, now time.Time, w WhatIf) (f wire.LineageForecast, bins []int, enough bool, wi whatIfIn) {
	f = wire.LineageForecast{At: wire.DateOf(now), WindowDays: int64(ThroughputWindow / (24 * time.Hour)),
		Burn: []wire.LineageForecastBurn{}, ServiceLevels: ServiceLevels(landings, now)}
	bins, enough = HourBins(landings, now)
	for _, n := range bins {
		f.Landings += int64(n)
	}
	inFlight := InFlight(nodes, landings, repo, now)
	lanes, peak := LanesOf(inFlight)
	f.Assumes = &wire.LineageForecastAssumes{Lanes: lanes, PeakLanes: int64(peak), Runtimes: w.Runtimes}
	if f.Assumes.Runtimes == nil {
		f.Assumes.Runtimes = []wire.LineageForecastRuntime{}
	}
	if w.Asked() {
		wi.keep = LaneKeep(inFlight, w.Lanes)
		f.WhatIf = &wire.LineageForecastWhatIfEffect{Pace: Pace(bins, wi.keep), Cost: 1}
		if wi.keep != nil {
			lanes := int64(w.Lanes)
			f.WhatIf.Lanes = &lanes
		}
		if mix, c, ok := Mix(w.Runtimes, w.Mix); ok {
			f.WhatIf.Mix, wi.cost, f.WhatIf.Cost = mix, c, costFactor(c)
		}
	}
	if enough {
		f.Spend = Spend(landings, now, wi.keep)
		if f.Spend != nil && wi.cost != nil {
			f.Spend.Week, f.Spend.Month = scaleRanges(f.Spend.Week, wi.cost), scaleRanges(f.Spend.Month, wi.cost)
		}
	}
	return f, bins, enough, wi
}

// whatIfIn is what a what-if gives the dates and the dollars: each hour's landings kept, and
// the cost by currency; nil for as the window ran.
type whatIfIn struct {
	keep []float64
	cost map[string]float64
}

// Spend is what 7 and 30 of the window's days cost, drawn ThroughputDraws times: a day's cost is
// what the issues that landed on it took, each times keep's for its hour (a what-if's lanes,
// #4531; nil keeps them all). Nil when no landing in the window had a cost.
func Spend(landings []Landing, now time.Time, keep []float64) *wire.LineageForecastSpend {
	since := now.Add(-ThroughputWindow)
	days := int(ThroughputWindow / (24 * time.Hour))
	byDay := map[string][]float64{}
	for ix := range landings {
		l := &landings[ix]
		if l.At.Before(since) || !l.At.Before(now) {
			continue
		}
		for currency, v := range l.Cost.Cost {
			if byDay[currency] == nil {
				byDay[currency] = make([]float64, days)
			}
			byDay[currency][int(l.At.Sub(since)/(24*time.Hour))] += v * keepAt(keep, int(l.At.Sub(since)/time.Hour))
		}
	}
	if len(byDay) == 0 {
		return nil
	}
	s := &wire.LineageForecastSpend{Week: map[string]wire.LineageEstimateRange{}, Month: map[string]wire.LineageEstimateRange{}}
	for currency, perDay := range byDay {
		draw := func(n int, into map[string]wire.LineageEstimateRange) {
			rng := Rng("spend:" + currency)
			sums := make([]float64, ThroughputDraws)
			for i := range sums {
				for range n {
					sums[i] += perDay[rng.IntN(len(perDay))]
				}
			}
			into[currency] = *rangeOf(sums)
		}
		draw(7, s.Week)
		draw(30, s.Month)
	}
	return s
}

// ServiceLevels is each level's P50 and P85 cycle time over its landings in the window, for each
// level with ServiceLevelMin of them, by level.
func ServiceLevels(landings []Landing, now time.Time) []wire.LineageForecastServiceLevel {
	since := now.Add(-ThroughputWindow)
	byLevel := map[string][]float64{}
	for ix := range landings {
		l := &landings[ix]
		if l.Level != "" && l.Cycle != nil && !l.At.Before(since) && l.At.Before(now) {
			byLevel[l.Level] = append(byLevel[l.Level], *l.Cycle)
		}
	}
	out := []wire.LineageForecastServiceLevel{}
	for level, v := range byLevel {
		if len(v) < ServiceLevelMin {
			continue
		}
		sort.Float64s(v)
		out = append(out, wire.LineageForecastServiceLevel{Level: level, Closed: int64(len(v)),
			P50Seconds: percentile(v, 0.5), P85Seconds: percentile(v, 0.85)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	return out
}
