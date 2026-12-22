package lineage

import (
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func past(n int, typ, level string, usd, cycle float64) Past {
	return Past{Ref: "github:issue:o/r#" + strconv.Itoa(n), Type: typ, Level: level,
		Cost:  wire.LineageCost{Cost: map[string]float64{"USD": usd}, OutputTokens: int64(usd * 1000), WorkingSeconds: usd * 60},
		Cycle: &cycle}
}

// #3559: only issues closed with a merged PR that fixes them count, with that PR's cost; no epic.
func TestHistoryKeepsIssuesClosedByAMergedPR(t *testing.T) {
	cost := func(v float64) wire.LineageCost { return wire.LineageCost{Cost: map[string]float64{"USD": v}} }
	str := func(s string) *string { return &s }
	date := func(d wire.Date) *wire.Date { return &d }
	issue := func(n, state, level string) wire.LineageCostNode {
		c := wire.LineageCostNode{Node: wire.LineageNode{Kind: KindIssue, Ref: "github:issue:o/r#" + n}, Banked: cost(1), FirstAt: date(100),
			StartedAt: date(200), Resolved: &wire.LineageResolved{Title: n, State: str(state), Labels: []string{"bug"}}}
		if level != "" {
			c.Level = str(level)
		}
		return c
	}
	pr := func(n, outcome string, fixes ...string) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: KindPR, Ref: "github:pr:o/r#" + n}, Banked: cost(2), Fixes: fixes,
			Outcome: str(outcome), EndedAt: date(1000)}
	}
	h := History([]wire.LineageCostNode{
		issue("1", "closed", "bug"), pr("2", OutcomeMerged, "github:issue:o/r#1"), pr("3", OutcomeClosed, "github:issue:o/r#1"),
		issue("4", "open", ""), pr("5", OutcomeMerged, "github:issue:o/r#4"),
		issue("6", "closed", "epic"), pr("7", OutcomeMerged, "github:issue:o/r#6"),
		issue("8", "closed", ""), pr("9", OutcomeClosed, "github:issue:o/r#8"),
	})
	if len(h) != 1 {
		t.Fatalf("%+v", h)
	}
	p := h[0]
	if p.Ref != "github:issue:o/r#1" || p.Type != "bug" || p.Level != "bug" || p.Cost.Cost["USD"] != 5 || *p.Lead != 900 || *p.Cycle != 800 {
		t.Fatalf("%+v", p)
	}
}

// #3559: the same type and level, else the same type, else all, with at least 5; none with fewer.
func TestMatchesFallBack(t *testing.T) {
	var h []Past
	for i := range 5 {
		h = append(h, past(i, "enhancement", "story", 1, 1))
	}
	for i := 5; i < 8; i++ {
		h = append(h, past(i, "bug", "bug", 1, 1))
	}
	for _, c := range []struct {
		typ, level, by string
		n              int
	}{
		{"enhancement", "story", MatchedByLevel, 5},
		{"enhancement", "task", MatchedByType, 5},
		{"bug", "bug", MatchedByAll, 8},
	} {
		got, by := Matches(h, c.typ, c.level, "")
		if by != c.by || len(got) != c.n {
			t.Errorf("%s %s: %s %d, want %s %d", c.typ, c.level, by, len(got), c.by, c.n)
		}
	}
	// The issue itself is left out.
	if got, by := Matches(h[:5], "enhancement", "story", h[0].Ref); by != "" || got != nil {
		t.Fatalf("%s %d", by, len(got))
	}
}

// #3559: an issue's figures are the median and P10 to P90 of its matches; it lands at start
// plus its cycle time; too little history gives no figures.
func TestEstimateIssue(t *testing.T) {
	var h []Past
	for i := 1; i <= 10; i++ {
		h = append(h, past(i, "enhancement", "task", float64(i), float64(i*100)))
	}
	node := wire.LineageNode{Kind: KindIssue, Ref: "github:issue:o/r#99"}
	e := EstimateIssue(h, node, []string{"enhancement", "task"}, 1000)
	if e.MatchedBy == nil || *e.MatchedBy != MatchedByLevel || e.Matches != 10 || e.ClosedIssues != 10 || *e.Level != "task" || *e.Type != "enhancement" {
		t.Fatalf("%+v", e)
	}
	if want := (wire.LineageEstimateRange{Median: 5.5, P10: 1.9, P90: 9.1}); !near(e.Cost["USD"], want) {
		t.Fatalf("cost %+v", e.Cost)
	}
	if e.LeadTimeSeconds != nil || e.CycleTimeSeconds == nil || e.LandsAt == nil || e.LandsAt.Median != 1550 {
		t.Fatalf("times %+v %+v", e.CycleTimeSeconds, e.LandsAt)
	}
	few := EstimateIssue(h[:4], node, nil, 0)
	if few.ClosedIssues != 4 || few.MatchedBy != nil || few.Cost != nil || few.WorkingSeconds != nil {
		t.Fatalf("%+v", few)
	}
}

func near(a, b wire.LineageEstimateRange) bool {
	d := func(x, y float64) bool { return x-y < 1e-9 && y-x < 1e-9 }
	return d(a.Median, b.Median) && d(a.P10, b.P10) && d(a.P90, b.P90)
}

// #3561: an estimate kept for a start knows only the issues merged before it, and keeps its
// medians. #4525: it keeps the P10 to P90 of each figure,
// the cycle time and landsAt too.
func TestKeepAtTheStart(t *testing.T) {
	h := make([]Past, 0, 7)
	for i := range 6 {
		p := past(i, "enhancement", "task", float64(i+1), 1)
		p.Merged = 100
		h = append(h, p)
	}
	late := past(6, "enhancement", "task", 1000, 1)
	late.Merged = 300
	h = append(h, late)
	k := KeepIssue(h, wire.LineageNode{Kind: KindIssue, Ref: "github:issue:o/r#9"}, []string{"enhancement", "task"}, 200)
	if k.At != 200 || k.Matches != 6 || k.Cost["USD"] != 3.5 || *k.MatchedBy != MatchedByLevel || *k.WorkingSeconds != 210 {
		t.Fatalf("%+v", k)
	}
	if k.CostP10["USD"] != 1.5 || k.CostP90["USD"] != 5.5 || *k.WorkingSecondsP10 != 90 || *k.WorkingSecondsP90 != 330 {
		t.Fatalf("range %+v", k)
	}
	if k.CycleTimeSeconds == nil || k.CycleTimeSeconds.Median != 1 || k.LandsAt == nil || k.LandsAt.Median != 201 {
		t.Fatalf("cycle %+v", k)
	}
	if k := KeepIssue(h, wire.LineageNode{Kind: KindIssue, Ref: "github:issue:o/r#9"}, nil, 50); k.Matches != 0 || k.Cost != nil {
		t.Fatalf("%+v", k)
	}
}

// #3561: the error is how many times too high or too low, as the backtest measured it.
func TestErrorOf(t *testing.T) {
	if v, ok := ErrorOf(2, 3); !ok || v != 1.5 {
		t.Fatal(v)
	}
	if v, ok := ErrorOf(3, 2); !ok || v != 1.5 {
		t.Fatal(v)
	}
	if _, ok := ErrorOf(0, 2); ok {
		t.Fatal("zero")
	}
}
