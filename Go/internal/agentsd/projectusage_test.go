package agentsd

import (
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8772: usage/project counts only the project's folders, and spend charged to the project,
// never another project's; the filters narrow the range, not Today or All time.
func TestProjectUsageCountsOnlyTheProject(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	now := time.Now()
	hour := utcHour(now)
	d.reportMu.Lock()
	d.addReportLocked("web", "claude", "", "", hour, wire.UsageRollupRow{InputTokens: 100, OutputTokens: 20,
		CachedReadTokens: 900, CachedWriteTokens: 5, Turns: 2, WorkingSeconds: 60})
	d.addReportLocked("web", "claude", "", "", hour, wire.UsageRollupRow{Cost: map[string]float64{"USD": 3},
		Charge: &wire.ChargeWork{Project: "shop", Method: wire.ChargeMethodUnassigned}})
	d.addReportLocked("api", "codex", "", "", hour, wire.UsageRollupRow{Cost: map[string]float64{"USD": 2},
		Charge: &wire.ChargeWork{Project: "shop", Method: wire.ChargeMethodOverhead}})
	d.addReportLocked("ops", "claude", "", "", hour, wire.UsageRollupRow{InputTokens: 7000, Cost: map[string]float64{"USD": 40},
		Charge: &wire.ChargeWork{Project: "ops", Method: wire.ChargeMethodOverhead}})
	d.reportMu.Unlock()

	got, err := d.projectUsage(wire.ProjectUsageRequest{Project: "shop", Folders: []string{"web"}, Range: wire.ReportRangeWeek}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Periods) != 1 || got.Periods[0].Cost["USD"] != 5 || got.Periods[0].InputTokens != 100 ||
		got.Periods[0].CachedReadTokens != 900 || got.Periods[0].WorkingSeconds != 60 {
		t.Fatalf("periods: %+v", got.Periods)
	}
	if got.AllTime["USD"] != 5 || got.Today.Cost["USD"] != 5 || got.Since == nil {
		t.Fatalf("all time %v, today %+v, since %v", got.AllTime, got.Today, got.Since)
	}
	if strings.Join(got.Folders, ",") != "api,web" || strings.Join(got.Runtimes, ",") != "claude,codex" {
		t.Fatalf("folders %v, runtimes %v", got.Folders, got.Runtimes)
	}
	if len(got.ByFolder) != 2 || got.ByFolder[0].Key != "api" || got.ByFolder[1].Cost["USD"] != 3 {
		t.Fatalf("by folder: %+v", got.ByFolder)
	}

	filtered, err := d.projectUsage(wire.ProjectUsageRequest{Project: "shop", Folders: []string{"web"},
		Range: wire.ReportRangeDay, Runtime: new("codex"), ExportCSV: new(true)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Periods) != 1 || filtered.Periods[0].Cost["USD"] != 2 || filtered.Today.Cost["USD"] != 5 {
		t.Fatalf("filtered: %+v", filtered)
	}
	if filtered.Csv == nil || strings.Contains(*filtered.Csv, "ops") || !strings.Contains(*filtered.Csv, "api,codex") {
		t.Fatalf("csv: %v", filtered.Csv)
	}

	empty, err := d.projectUsage(wire.ProjectUsageRequest{Project: "none", Range: wire.ReportRangeWeek}, now)
	if err != nil || empty.Folders == nil || empty.Runtimes == nil || empty.ByFolder == nil || empty.Periods == nil {
		t.Fatalf("an empty answer has lists, not null: %+v, %v", empty, err)
	}

	if _, err := d.projectUsage(wire.ProjectUsageRequest{Range: wire.ReportRangeWeek}, now); err == nil {
		t.Fatal("no project: want an error")
	}
}
