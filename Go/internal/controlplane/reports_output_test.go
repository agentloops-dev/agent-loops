package controlplane

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestOutputUsesDatedSharesAndCountsEachNodeOnce(t *testing.T) {
	t.Parallel()
	pr := wire.LineageNode{Kind: "pr", Ref: "github:pr:demo/shop#21"}
	issue := wire.LineageNode{Kind: "issue", Ref: "github:issue:demo/shop#20"}
	older := wire.LineageNode{Kind: "pr", Ref: "github:pr:demo/shop#12"}
	open := wire.LineageNode{Kind: "issue", Ref: "github:issue:demo/shop#22"}
	day := func(s string) *wire.Date {
		at, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return new(wire.DateOf(at))
	}
	share := func(at string, node wire.LineageNode, usd float64) wire.ReportRow {
		return wire.ReportRow{At: at, Project: new("shop"), Cost: map[string]float64{"USD": usd},
			Charge: &wire.ChargeWork{Project: "shop", Method: wire.ChargeMethodDirect, Node: &node}}
	}
	rows := []wire.ReportRow{
		share("2026-10-20", older, 8),
		share("2026-11-30", pr, 2), share("2026-12-02", pr, 3), share("2026-12-03", pr, 5),
		share("2026-12-02", issue, 6), share("2026-12-02", open, 15),
	}
	rows[4].UnpricedTurns = 1
	nodes := []wire.LineageCostNode{
		{Node: pr, Outcome: new("merged"), EndedAt: day("2026-12-04")},
		{Node: issue, Resolved: &wire.LineageResolved{State: new("closed"), ClosedAt: day("2026-12-05")}},
		{Node: older, Outcome: new("merged"), EndedAt: day("2026-10-31")},
		{Node: open, Resolved: &wire.LineageResolved{State: new("open")}},
	}
	resolve := spendreport.NewResolver([]wire.CostCentreRule{
		{From: "2026-10-01", Value: "shop", Match: "project", Centre: "first"},
		{From: "2026-12-01", Value: "shop", Match: "project", Centre: "second"},
	})
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	query := wire.OutputQuery{Scope: wire.ReportScope{Kind: "org"}, Month: "2026-12", Months: 3, By: "centre"}
	centres := map[string]string{"first": "First", "second": "Second"}
	baselines := map[string]wire.OutputBaseline{"first": {From: "2026-10-01", Through: "2026-10-31"}}
	out := outputOf(query, month, rows, nodes, resolve, centres, nil, baselines)
	if got := out.Summary.Current; got.Merged != 2 || got.Closed != 1 || got.PrCost["USD"] != 18 || !got.IssueUnpriced {
		t.Fatalf("summary = %+v", got)
	}
	if got := out.Months[2].Current; got.Merged != 1 || got.PrCost["USD"] != 10 || got.IssueCost["USD"] != 6 {
		t.Fatalf("December = %+v", got)
	}
	if got := out.Groups[0]; got.Current.PrCost["USD"] != 10 || got.Baseline == nil || got.Baseline.PrCost["USD"] != 8 {
		t.Fatalf("first centre = %+v", got)
	}
	if out.Excluded["USD"] != 15 {
		t.Fatalf("excluded = %+v", out.Excluded)
	}
	query.Centre, query.Months = new("first"), 1
	out = outputOf(query, month, rows, nodes, resolve, centres, nil, baselines)
	if got := out.Summary; got.Current.Merged != 1 || got.Current.PrCost["USD"] != 2 || got.Current.Closed != 0 ||
		got.Baseline == nil || got.Baseline.Merged != 1 || got.Baseline.PrCost["USD"] != 8 {
		t.Fatalf("filtered summary = %+v", got)
	}
}
