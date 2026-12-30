// Package spendreport adds up stamped spend from machine and control plane reports.
package spendreport

import (
	"maps"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Span gives the report's first UTC period and whether to use hours.
func Span(r wire.ReportRange, now time.Time) (first string, hours bool, ok bool) {
	now = now.UTC()
	switch r {
	case wire.ReportRangeDay:
		return now.Add(-23 * time.Hour).Format("2006-01-02T15"), true, true
	case wire.ReportRangeWeek:
		return now.AddDate(0, 0, -6).Format(time.DateOnly), false, true
	case wire.ReportRangeMonth:
		return now.AddDate(0, 0, -29).Format(time.DateOnly), false, true
	case wire.ReportRangeThreeMonths:
		return now.AddDate(0, 0, -89).Format(time.DateOnly), false, true
	}
	return "", false, false
}

type totals map[string]map[string]float64

func (t totals) add(key string, cost map[string]float64) {
	if t[key] == nil {
		t[key] = map[string]float64{}
	}
	for currency, amount := range cost {
		t[key][currency] += amount
	}
}

func (t totals) rows() []wire.SpendTotal {
	out := make([]wire.SpendTotal, 0, len(t))
	for _, key := range slices.Sorted(maps.Keys(t)) {
		out = append(out, wire.SpendTotal{Key: key, Cost: t[key]})
	}
	return out
}

// Breakdown is spend by runtime.
type Breakdown struct {
	runtime totals
}

func New() Breakdown {
	return Breakdown{runtime: totals{}}
}

// Add adds a row's spend to its runtime's. A machine's compute (#5525) has no runtime.
func (b Breakdown) Add(runtime string, cost map[string]float64) {
	if len(cost) == 0 {
		return
	}
	b.runtime.add(runtime, cost)
}

func (b Breakdown) Totals() wire.SpendBreakdown {
	return wire.SpendBreakdown{ByRuntime: b.runtime.rows()}
}
