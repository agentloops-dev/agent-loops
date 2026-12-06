package spendreport

import (
	"math"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A share takes the rule of its feature, else its project, else its person (spec #5519,
// question 2), each on its own day: a later rule does not move past spend (#5520).
func TestCostCentrePrecedence(t *testing.T) {
	t.Parallel()
	r := NewResolver([]wire.CostCentreRule{
		{From: "2026-11-01", Match: wire.CostCentreMatchPerson, Value: "bea", Centre: "people"},
		{From: "2026-11-01", Match: wire.CostCentreMatchProject, Value: "shop", Centre: "platform"},
		{From: "2026-11-01", Match: wire.CostCentreMatchFeature, Value: "feature:cost", Centre: "finance"},
		// The project moves on the 20th; a rule with no centre ends the feature's on the 25th.
		{From: "2026-11-20", Match: wire.CostCentreMatchProject, Value: "shop", Centre: "growth"},
		{From: "2026-11-25", Match: wire.CostCentreMatchFeature, Value: "feature:cost", Centre: ""},
	})
	for _, c := range []struct {
		at, feature, project, person, want string
	}{
		{"2026-11-10", "feature:cost", "shop", "bea", "finance"},
		{"2026-11-10", "", "shop", "bea", "platform"},
		{"2026-11-10", "", "", "bea", "people"},
		{"2026-11-10", "", "", "cy", ""},
		{"2026-11-10T13", "feature:other", "shop", "bea", "platform"},
		{"2026-10-31", "feature:cost", "shop", "bea", ""},
		{"2026-11-19T23", "", "shop", "bea", "platform"},
		{"2026-11-20T00", "", "shop", "bea", "growth"},
		{"2026-11-25", "feature:cost", "shop", "bea", "growth"},
		{"2026-11-25", "feature:cost", "", "bea", "people"},
	} {
		if got := r.Centre(c.at, c.feature, c.project, c.person); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
	// An Other share has no one work: only its person's rule.
	feature := "feature:cost"
	if got := r.ShareCentre("2026-11-10", "shop", "bea", &wire.ChargeWork{Method: wire.ChargeMethodOther, Feature: &feature}); got != "people" {
		t.Errorf("other: %q", got)
	}
}

// Overhead and idle of no centre spread over the centres by their direct spend in the same
// period; unassigned stays; cost plus shared adds up to the same total.
func TestCostCentreSharedSpend(t *testing.T) {
	t.Parallel()
	b := NewWithCentres()
	usd := func(n float64) map[string]float64 { return map[string]float64{"USD": n} }
	work := func(m wire.ChargeMethod) *wire.ChargeWork { return &wire.ChargeWork{Method: m} }
	b.AddCentre("2026-11-10", "a", work(wire.ChargeMethodDirect), usd(30))
	b.AddCentre("2026-11-10", "b", work(wire.ChargeMethodDirect), usd(10))
	b.AddCentre("2026-11-10", "", work(wire.ChargeMethodOverhead), usd(8))
	b.AddCentre("2026-11-10", "", work(wire.ChargeMethodUnassigned), usd(5))
	// Another day: only b has direct spend, so it takes the whole idle.
	b.AddCentre("2026-11-11", "b", nil, usd(1))
	b.AddCentre("2026-11-11", "", work(wire.ChargeMethodIdle), usd(2))
	// A day with no direct spend keeps its overhead on no centre.
	b.AddCentre("2026-11-12", "", work(wire.ChargeMethodOverhead), usd(4))
	rows := b.Totals().ByCostCentre
	got := map[string][2]float64{}
	sum := 0.0
	for _, row := range rows {
		got[row.Key] = [2]float64{row.Cost["USD"], row.Shared["USD"]}
		sum += row.Cost["USD"] + row.Shared["USD"]
	}
	want := map[string][2]float64{"": {19, -10}, "a": {30, 6}, "b": {11, 4}}
	for key, w := range want {
		g := got[key]
		if math.Abs(g[0]-w[0]) > 1e-9 || math.Abs(g[1]-w[1]) > 1e-9 {
			t.Errorf("%q: got %v, want %v", key, g, w)
		}
	}
	if len(got) != len(want) || math.Abs(sum-60) > 1e-9 {
		t.Errorf("%v, sum %v", got, sum)
	}
	// A machine's breakdown has no cost centres.
	if New().Totals().ByCostCentre != nil {
		t.Error("a machine's breakdown names cost centres")
	}
}
