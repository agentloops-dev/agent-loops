package lineage

import (
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// landed is an issue of github:o/r that landed at with a merged PR costing usd, under parent
// (none for ""), with level and a cycle time of cycle.
type landed struct {
	n          int
	parent     string
	level      string
	at         time.Time
	usd, cycle float64
}

func landedNodes(ls ...landed) []wire.LineageCostNode {
	closed, merged := "closed", OutcomeMerged
	out := make([]wire.LineageCostNode, 0, 2*len(ls))
	for _, l := range ls {
		ref := "github:issue:o/r#" + strconv.Itoa(l.n)
		start, end := wire.DateOf(l.at.Add(-time.Duration(l.cycle*float64(time.Second)))), wire.DateOf(l.at)
		level := l.level
		c := wire.LineageCostNode{Node: wire.LineageNode{Kind: KindIssue, Ref: ref}, Repo: new("github:repo:#o/r"), Banked: blankCost(),
			StartedAt: &start, Level: &level, Resolved: &wire.LineageResolved{Title: ref, State: &closed, Labels: []string{"enhancement", level}}}
		if l.parent != "" {
			p := l.parent
			c.Parent = &p
		}
		pr := wire.LineageCostNode{Node: wire.LineageNode{Kind: KindPR, Ref: "github:pr:o/r#" + strconv.Itoa(100000+l.n)}, Repo: new("github:repo:#o/r"),
			Banked: wire.LineageCost{Cost: map[string]float64{"USD": l.usd}}, Fixes: []string{ref}, Outcome: &merged, EndedAt: &end}
		out = append(out, c, pr)
	}
	return out
}

// #4526: with one landing an hour, all of them the epic's, six open children take six hours.
func TestLandsInCountsHours(t *testing.T) {
	bins := make([]int, 24)
	for i := range bins {
		bins[i] = 1
	}
	p50, p85, ok := LandsIn(bins, nil, 1, 6, Rng("x"))
	if !ok || p50 != 6 || p85 != 6 {
		t.Fatalf("%v %v %v", p50, p85, ok)
	}
	// Half of them: about twelve hours, later at P85.
	p50, p85, ok = LandsIn(bins, nil, 0.5, 6, Rng("x"))
	if !ok || p50 < 9 || p50 > 15 || p85 < p50 {
		t.Fatalf("%v %v %v", p50, p85, ok)
	}
	if _, _, ok = LandsIn(make([]int, 24), nil, 1, 1, Rng("x")); ok {
		t.Fatal("no landings should never finish")
	}
}

// #4526: an epic's landing date is method H on the repo's last 14 days, with the share of the
// closed epics; without enough of them, or of history, it says why.
func TestForecastOfSaysSpendAndServiceLevels(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	var ls []landed
	n := 1
	// One task landing an hour for 20 days, and a story a day.
	for h := 1; h <= 20*24; h++ {
		ls = append(ls, landed{n: n, level: "task", at: now.Add(-time.Duration(h) * time.Hour), usd: 1, cycle: 3600})
		n++
	}
	for d := range 20 {
		ls = append(ls, landed{n: n, level: "story", at: now.Add(-time.Duration(24*d+1) * time.Hour).Add(time.Minute), usd: 2, cycle: 7200})
		n++
	}
	nodes := landedNodes(ls...)
	f := ForecastOf(nodes, now, WhatIf{})
	if f.Lands != nil || f.NoForecast != nil || f.Spend == nil || f.WindowDays != 14 || f.Landings < 14*24 {
		t.Fatalf("%+v", f)
	}
	// The service levels: tasks took an hour, stories two.
	if len(f.ServiceLevels) != 2 || f.ServiceLevels[0].Level != "story" || f.ServiceLevels[0].P85Seconds != 7200 ||
		f.ServiceLevels[1].Level != "task" || f.ServiceLevels[1].P50Seconds != 3600 {
		t.Fatalf("%+v", f.ServiceLevels)
	}
	// Six days of history are too little for the spend.
	if g := ForecastOf(nodes, now.Add(-15*24*time.Hour), WhatIf{}); g.Spend != nil {
		t.Fatalf("%+v", g)
	}
}

// #4526: a week and a month at the window's pace: $1 a day is $7 and $30.
func TestSpendDrawsDays(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	ls := make([]landed, 0, 20)
	for d := range 20 {
		ls = append(ls, landed{n: d + 1, level: "task", at: now.Add(-time.Duration(d)*24*time.Hour - time.Hour), usd: 1})
	}
	s := Spend(Landings(landedNodes(ls...)), now, nil)
	if s == nil || s.Week["USD"].Median != 7 || s.Week["USD"].P90 != 7 || s.Month["USD"].Median != 30 {
		t.Fatalf("%+v", s)
	}
}
