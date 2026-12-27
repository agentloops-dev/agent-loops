package controlplane

import (
	"math"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var dropletPrice = wire.MachinePrice{Amount: 0.036, Currency: "USD", Per: "hour", While: "exists"}


// An hour is split over the work by working time; the rest is idle, with the project when
// all the work was in one (#5525).
func TestAComputeHourIsSplitByWorkingTimeAndTheRestIsIdle(t *testing.T) {
	charged := &wire.ChargeWork{Project: "p-a", Method: wire.ChargeMethodDirect, Epic: new("github:issue:o/r#1"),
		Account: new("work"), Model: new("opus")}
	rows := computeRows(dropletPrice, []wire.UsageRollupRow{
		{Folder: "agents", Runtime: "claude", Charge: charged, WorkingSeconds: 900},
		{Folder: "agents", Runtime: "codex", Charge: charged, WorkingSeconds: 900},
		{Folder: "agents", Runtime: "claude", WorkingSeconds: 0},
	}, func(string) string { return "p-a" })
	if len(rows) != 2 {
		t.Fatalf("%+v", rows)
	}
	var work, idle wire.UsageRollupRow
	for _, r := range rows {
		if r.Charge.Method == wire.ChargeMethodIdle {
			idle = r
		} else {
			work = r
		}
	}
	if !near(work.Cost["USD"], 0.018) || work.Charge.Account != nil || work.Charge.Model != nil || *work.Charge.Epic != "github:issue:o/r#1" ||
		!isCompute(work.Charge) || work.Turns != 0 || work.WorkingSeconds != 0 {
		t.Errorf("work %+v %+v", work, work.Charge)
	}
	if !near(idle.Cost["USD"], 0.018) || idle.Charge.Project != "p-a" || !isCompute(idle.Charge) {
		t.Errorf("idle %+v %+v", idle, idle.Charge)
	}

	// Parallel agents that worked more than the hour share all of it, with no idle; work
	// in two projects; a row from before #5531 is direct work of its folder's project.
	rows = computeRows(wire.MachinePrice{Amount: 73, Currency: "EUR", Per: "month", While: "running"}, []wire.UsageRollupRow{
		{Folder: "agents", Charge: charged, WorkingSeconds: 3600},
		{Folder: "site", WorkingSeconds: 3600},
	}, func(folder string) string { return "p-" + folder })
	if len(rows) != 2 || !near(rows[0].Cost["EUR"]+rows[1].Cost["EUR"], 0.1) {
		t.Fatalf("%+v", rows)
	}
	for _, r := range rows {
		if r.Charge.Method != wire.ChargeMethodDirect || (r.Folder == "site") != (r.Charge.Project == "p-site") {
			t.Errorf("%+v %+v", r, r.Charge)
		}
	}

	// No work: the whole hour is idle, of no project.
	rows = computeRows(dropletPrice, nil, func(string) string { return "" })
	if len(rows) != 1 || rows[0].Charge.Method != wire.ChargeMethodIdle || rows[0].Charge.Project != "" || !near(rows[0].Cost["USD"], 0.036) {
		t.Fatalf("%+v", rows)
	}
}

// A stopped droplet's hour is banked at its list price beside the AI spend, split over the
// machine's usage when it comes in, and the day adds up its hours (#5525). Reports read it
// as the machine's, with kind compute.
func TestTheControlPlaneBanksAMachinesComputeHourBesideItsAISpend(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("DEVBOX")
	_, admin := p.client("Owner's window")
	ctx := t.Context()

	now := time.Now().UTC()
	hour := now.Truncate(time.Hour).Add(-time.Hour)
	at, day := hour.Format(usageHourLayout), hour.Format(usageDayLayout)
	priced := []providers.PricedMachine{{Provider: "do", Workspace: "123", Host: box.member.Host, Price: dropletPrice}}
	must(t, p.s.meterCompute(ctx, at, priced, now))
	// Metered once: a second look keeps the first meter.
	again := priced
	again[0].Price.Amount = 99
	must(t, p.s.meterCompute(ctx, at, again, now))
	// A price billed only while running is not metered for a stopped machine.
	stopped := []providers.PricedMachine{{Provider: "do", Workspace: "9", Host: p.host("OTHER").member.Host,
		Price: wire.MachinePrice{Amount: 1, Currency: "USD", Per: "hour", While: "running"}}}
	must(t, p.s.meterCompute(ctx, at, stopped, now))

	// Before the machine's usage comes in, the hour is all idle.
	if _, err := p.s.splitComputeHour(ctx, at, now); err != nil {
		t.Fatal(err)
	}
	work := wire.UsageRollupRow{Folder: "agents", Runtime: "claude", Cost: map[string]float64{"USD": 2}, Turns: 1, WorkingSeconds: 1800,
		Charge: &wire.ChargeWork{Project: "p-a", Method: wire.ChargeMethodDirect}}
	rollup := wire.UsageRollup{Hours: []wire.UsageRollupPeriod{{At: at, Rows: []wire.UsageRollupRow{work}}},
		Days: []wire.UsageRollupPeriod{{At: day, Rows: []wire.UsageRollupRow{work}}}}
	params, _ := json.Marshal(rollup)
	if _, err := p.s.methods.HostSaid(box.member.Host, "usage/rollup", params); err != nil {
		t.Fatal(err)
	}
	changed, err := p.s.splitComputeHour(ctx, at, now)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	if changed, _ := p.s.splitComputeHour(ctx, at, now); changed {
		t.Error("a second split with nothing new changed the hour")
	}
	must(t, p.s.rollComputeDay(ctx, day, now))

	for _, r := range []wire.ReportRange{wire.ReportRangeDay, wire.ReportRangeWeek} {
		var report wire.UsageReport
		must(t, json.Unmarshal(call(t, admin, "", "reports/usage", wire.ReportQuery{Range: r}), &report))
		ai, compute, idle := 0.0, 0.0, 0.0
		for _, row := range report.Rows {
			if row.Host != wire.MachineRef(box.member.Host) {
				t.Errorf("%s: %+v", r, row)
			}
			switch {
			case !isCompute(row.Charge):
				ai += row.Cost["USD"]
			case row.Charge.Method == wire.ChargeMethodIdle:
				idle += row.Cost["USD"]
			default:
				compute += row.Cost["USD"]
			}
		}
		if ai != 2 || !near(compute, 0.018) || !near(idle, 0.018) {
			t.Errorf("%s: ai %v compute %v idle %v: %+v", r, ai, compute, idle, report.Rows)
		}
		if b := report.Spend; b == nil || len(b.ByProject) != 1 || b.ByProject[0].Key != "p-a" || !near(b.ByProject[0].Cost["USD"], 2.036) {
			t.Errorf("%s: spend %+v", r, b)
		}
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
