package agentsd

import (
	"maps"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// bankSpend adds spend to the report row of the agent's folder, runtime and project, and to
// the lineage ledger of its work. An estimate (#5524) is marked as one.
func (d *Daemon) bankSpend(a *wire.Agent, runtime string, at time.Time, cost wire.LineageCost, estimated bool) {
	row := wire.UsageRollupRow{Cost: cost.Cost}
	if estimated {
		row.EstimatedCost = cost.Cost
	}
	d.addReport(a, runtime, at, row)
	d.bankWork(a, cost)
}

// localSpend is usage/spend: this machine's spend in the range, by runtime.
func (d *Daemon) localSpend(r wire.SpendRequest, now time.Time) (wire.SpendBreakdown, error) {
	first, hours, ok := spendreport.Span(r.Range, now)
	if !ok {
		return wire.SpendBreakdown{}, Invalid("usage/spend: unknown range.")
	}
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	f := d.reportLocked()
	periods, last := f.Days, now.UTC().Format(time.DateOnly)
	if hours {
		periods, last = f.Hours, utcHour(now)
	}
	b := spendreport.New()
	for _, at := range slices.Sorted(maps.Keys(periods)) {
		if at < first || at > last {
			continue
		}
		list := rows(periods[at])
		for i := range list {
			b.Add(list[i].Runtime, list[i].Cost)
		}
	}
	return b.Totals(), nil
}
