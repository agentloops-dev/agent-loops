package agentsd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8772: usage/project counts only the project's folders, and spend charged to the project,
// never another project's; the filters narrow the range and Today (#9501), not All time.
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

	got, err := d.projectUsage(&wire.ProjectUsageRequest{Project: "shop", Folders: []string{"web"}, Range: wire.ReportRangeWeek}, now)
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

	filtered, err := d.projectUsage(&wire.ProjectUsageRequest{Project: "shop", Folders: []string{"web"},
		Range: wire.ReportRangeDay, Runtime: new("codex"), ExportCSV: new(true)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Periods) != 1 || filtered.Periods[0].Cost["USD"] != 2 || filtered.Today.Cost["USD"] != 2 ||
		filtered.AllTime["USD"] != 5 {
		t.Fatalf("filtered: %+v", filtered)
	}
	if filtered.Csv == nil || strings.Contains(*filtered.Csv, "ops") || !strings.Contains(*filtered.Csv, "api,codex") {
		t.Fatalf("csv: %v", filtered.Csv)
	}

	empty, err := d.projectUsage(&wire.ProjectUsageRequest{Project: "none", Range: wire.ReportRangeWeek}, now)
	if err != nil || empty.Folders == nil || empty.Runtimes == nil || empty.ByFolder == nil || empty.Periods == nil {
		t.Fatalf("an empty answer has lists, not null: %+v, %v", empty, err)
	}

	if _, err := d.projectUsage(&wire.ProjectUsageRequest{Range: wire.ReportRangeWeek}, now); err == nil {
		t.Fatal("no project: want an error")
	}
}

// #9460: two folders named shop10 in two projects. Each project's Cost shows only its own
// spend and tokens; spend charged to another project is that project's; a row from before
// #9460 (no project) under the shared name counts for neither.
func TestProjectUsageKeepsFoldersWithOneNameApart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	d, _ := start(t, filepath.Join(root, "agents"))
	defer d.Shutdown()
	one, two := filepath.Join(root, "a", "shop10"), filepath.Join(root, "b", "shop10")
	writeFolderProject(t, one, "proj-1")
	writeFolderProject(t, two, "proj-2")
	agent := func(dir string) *wire.Agent {
		a := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(dir), State: wire.AgentStateFinished,
			EndedReason: new(wire.EndedReasonEndTurn), CreatedAt: now(), LastActivityAt: now()}
		must(t, d.Store.Save(a))
		return &a
	}
	a1, a2 := agent(one), agent(two)
	at := time.Now()
	charged := func(project string, usd float64) wire.UsageRollupRow {
		return wire.UsageRollupRow{Cost: map[string]float64{"USD": usd},
			Charge: &wire.ChargeWork{Project: project, Method: wire.ChargeMethodUnassigned}}
	}
	d.addReport(a1, "claude", at, wire.UsageRollupRow{InputTokens: 100, Turns: 1})
	d.addReport(a2, "claude", at, wire.UsageRollupRow{InputTokens: 7000, Turns: 3})
	d.addReport(a1, "claude", at, charged("proj-1", 3))
	d.addReport(a2, "claude", at, charged("proj-2", 40))
	// Spend of the proj-1 folder that was charged to proj-2.
	d.addReport(a1, "claude", at, charged("proj-2", 7))
	// A row from before #9460: the shared name, no project, no charge.
	d.reportMu.Lock()
	d.addReportLocked("shop10", "claude", "", "", utcHour(at), wire.UsageRollupRow{InputTokens: 5})
	d.reportMu.Unlock()

	for _, c := range []struct {
		project string
		usd     float64
		tokens  int64
	}{{"proj-1", 3, 100}, {"proj-2", 47, 7000}} {
		got, err := d.projectUsage(&wire.ProjectUsageRequest{Project: c.project, Range: wire.ReportRangeWeek}, at)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Periods) != 1 || got.Periods[0].Cost["USD"] != c.usd || got.Periods[0].InputTokens != c.tokens ||
			got.AllTime["USD"] != c.usd || got.Today.InputTokens != c.tokens {
			t.Fatalf("%s: want USD %v and %d tokens, got periods %+v, all time %v, today %+v",
				c.project, c.usd, c.tokens, got.Periods, got.AllTime, got.Today)
		}
	}
}

// #10459: a turn's time goes into the ledger by kind, and usage/project sends each kind: the
// agent's own (working less tools and others), its tools, waiting on others and waiting for
// the person.
func TestProjectUsageSendsTimeByKind(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, filepath.Join(t.TempDir(), "kinds"), nil)
	now := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Minute)
	d.reportTime(a.ID, "claude", []timeSegment{
		{kind: "agent", start: now.Add(-10 * time.Minute), end: now.Add(-8 * time.Minute)},
		{kind: "tools", start: now.Add(-8 * time.Minute), end: now.Add(-5 * time.Minute)},
		{kind: "others", start: now.Add(-5 * time.Minute), end: now.Add(-4 * time.Minute)},
		{kind: "person", start: now.Add(-4 * time.Minute), end: now},
	})

	got, err := d.projectUsage(&wire.ProjectUsageRequest{Project: "p", Folders: []string{"kinds"}, Range: wire.ReportRangeDay}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Periods) != 1 {
		t.Fatalf("periods: %+v", got.Periods)
	}
	p := got.Periods[0]
	if p.WorkingSeconds != 360 || seconds(p.ToolSeconds) != 180 || seconds(p.OthersSeconds) != 60 || seconds(p.WaitingSeconds) != 240 {
		t.Fatalf("working %v, tools %v, others %v, waiting %v", p.WorkingSeconds, p.ToolSeconds, p.OthersSeconds, p.WaitingSeconds)
	}
}

func seconds(n *float64) float64 {
	if n == nil {
		return 0
	}
	return *n
}
