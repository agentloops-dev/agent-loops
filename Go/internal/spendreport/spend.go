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

type Breakdown struct {
	runtime, project, epic, feature totals
	// centres is spend by cost centre (#5520): only the control plane has the rules.
	centres *centreSpend
}

func New() Breakdown {
	return Breakdown{runtime: totals{}, project: totals{}, epic: totals{}, feature: totals{}}
}

// NewWithCentres is New that adds up by cost centre too (AddCentre).
func NewWithCentres() Breakdown {
	b := New()
	b.centres = newCentreSpend()
	return b
}

func (b Breakdown) Add(runtime, project string, charge *wire.ChargeWork, cost map[string]float64) {
	if len(cost) == 0 {
		return
	}
	var epic, feature string
	if charge != nil {
		project, epic, feature = charge.Project, deref(charge.Epic), deref(charge.Feature)
		switch charge.Method {
		case wire.ChargeMethodOther:
			project, epic, feature = "other", "other", "other"
		case wire.ChargeMethodUnassigned:
			runtime, project, epic, feature = ":unassigned", ":unassigned", ":unassigned", ":unassigned"
		case wire.ChargeMethodOverhead:
			epic, feature = ":overhead", ":overhead"
		case wire.ChargeMethodDirect, wire.ChargeMethodIdle:
		}
	}
	b.runtime.add(runtime, cost)
	b.project.add(project, cost)
	b.epic.add(epic, cost)
	b.feature.add(feature, cost)
}

func (b Breakdown) Totals() wire.SpendBreakdown {
	out := wire.SpendBreakdown{ByRuntime: b.runtime.rows(), ByProject: b.project.rows(), ByEpic: b.epic.rows(), ByFeature: b.feature.rows()}
	if b.centres != nil {
		out.ByCostCentre = b.centres.rows()
	}
	return out
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
