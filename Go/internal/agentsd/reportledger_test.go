package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Reports (#1811): a turn's cost, tokens and time go into its UTC hour by folder and
// runtime, and the hours that changed go to the control plane with their days, once; a
// send that fails is tried again.
func TestUsageGoesToTheControlPlaneByTheHour(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, _ := start(t, root)
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	folder := filepath.Join(t.TempDir(), "shop")
	a := seeded(t, d, folder, nil)

	d.bankSessionCost(a.ID, wire.Cost{Amount: 0.5, Currency: "USD"})
	d.bankTurnUsage(a.ID, wire.TurnUsage{TotalTokens: 1300, InputTokens: 1000, OutputTokens: 300})
	now := time.Now()
	d.reportTime(a.ID, "claude", []timeSegment{{kind: "agent", start: now.Add(-90 * time.Second), end: now},
		{kind: "person", start: now.Add(-30 * time.Second), end: now}})

	var sent []wire.UsageRollup
	fail := true
	ask := askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == wire.CallUserSetPolicy.Name {
			// The keeper tells a newly connected control plane your layer (#2957).
			return json.RawMessage(`{}`), nil
		}
		if method != wire.CallUsageRollup.Name {
			t.Fatal(method)
		}
		if fail {
			return nil, errors.New("offline")
		}
		sent = append(sent, params.(wire.UsageRollup))
		return json.RawMessage(`{}`), nil
	})
	d.SetControlAsk(ask)
	d.sendReport()
	if len(sent) != 0 || len(d.report.Unsent) == 0 {
		t.Fatalf("%v %v", sent, d.report.Unsent)
	}
	fail = false
	d.sendReport()
	if len(sent) != 1 || len(d.report.Unsent) != 0 {
		t.Fatalf("%+v %v", sent, d.report.Unsent)
	}
	r := sent[0]
	if len(r.Days) == 0 || r.Days[len(r.Days)-1].At != now.UTC().Format("2006-01-02") {
		t.Fatalf("%+v", r.Days)
	}
	var cost, working, waiting float64
	var tokens, turns int64
	for _, h := range r.Hours {
		for _, row := range h.Rows {
			if row.Folder != "shop" || row.Runtime != "claude" {
				t.Fatalf("%+v", row)
			}
			cost += row.Cost["USD"]
			tokens += row.InputTokens + row.OutputTokens
			turns += row.Turns
			working += row.WorkingSeconds
			waiting += row.WaitingSeconds
		}
	}
	if cost != 0.5 || tokens != 1300 || turns != 1 || working != 90 || waiting != 30 {
		t.Fatalf("%v %v %v %v %v", cost, tokens, turns, working, waiting)
	}

	// Nothing new, nothing sent; the file keeps what was sent.
	d.sendReport()
	if len(sent) != 1 {
		t.Fatal(len(sent))
	}
	var file reportFile
	readStore(filepath.Join(root, "report-hours.json"), &file, "")
	if len(file.Hours) == 0 || len(file.Unsent) != 0 {
		t.Fatalf("%+v", file)
	}
}

// Hours older than 8 days go, and their days are not sent short.
func TestOldReportHoursGo(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	r := &reportFile{Hours: map[string]map[string]wire.UsageRollupRow{
		utcHour(now.Add(-9 * 24 * time.Hour)): {"a\tclaude": {}},
		utcHour(now.Add(-time.Hour)):          {"a\tclaude": {}},
	}, Unsent: map[string]int64{utcHour(now.Add(-9 * 24 * time.Hour)): 1}}
	pruneReport(r, now)
	if len(r.Hours) != 1 || len(r.Unsent) != 0 {
		t.Fatalf("%+v", r)
	}
}

// A usage update writes no file (#2052): the hours are saved once, by the timer or at
// shutdown, however many updates came.
func TestReportHoursAreSavedOnceNotPerUpdate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, c := start(t, root)
	d.SettingsDir = t.TempDir()
	a := seeded(t, d, filepath.Join(t.TempDir(), "shop"), nil)
	path := filepath.Join(root, "report-hours.json")
	// Each update tells the cost to the client: read it, or the updates wait on it.
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-c.out:
			case <-done:
				return
			}
		}
	}()

	// A session's cost is its running total.
	for i := 1; i <= 100; i++ {
		d.bankSessionCost(a.ID, wire.Cost{Amount: float64(i) / 100, Currency: "USD"})
	}
	var file reportFile
	if readStore(path, &file, ""); len(file.Hours) != 0 {
		t.Fatalf("saved on an update: %+v", file)
	}
	d.lineageSettle(2 * time.Second)
	d.flushReport()
	if readStore(path, &file, ""); len(file.Hours) == 0 {
		t.Fatal("not saved by the flush")
	}

	d.bankSessionCost(a.ID, wire.Cost{Amount: 2, Currency: "USD"})
	d.Shutdown()
	file = reportFile{}
	readStore(path, &file, "")
	var cost float64
	for _, h := range file.Hours {
		for _, row := range h {
			cost += row.Cost["USD"]
		}
	}
	if cost < 1.99 || cost > 2.01 {
		t.Fatalf("not saved at shutdown: %v", cost)
	}
}

func TestSpendKeepsBankedInitiatives(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	repo := forgeRepo{"github", "example/project"}
	setRepos(d, map[string]forgeRepo{folder: repo})
	d.issueLookup = func(context.Context, string, forgeRepo, int) (issueOnForge, error) {
		return issueOnForge{}, nil
	}
	issue, pr, epic := repo.issue(1), repo.pr(2), repo.issue(3)
	remember := func(feature string) {
		d.resolvedFromForge([]wire.ForgeItem{
			{Node: issue, Parent: &epic},
			{Node: epic, Labels: []wire.ForgeLabel{{Name: "epic"}, {Name: "feature:" + feature}}},
		})
	}
	remember("first")
	a := seeded(t, d, folder, nil)
	d.lineageDo(func() {
		d.link(d.sessionNode(a.ID), issue, lineage.RelWorksOn, lineage.SourceStart)
		d.link(d.sessionNode(a.ID), pr, lineage.RelReviews, lineage.SourceStart)
		d.link(pr, issue, lineage.RelFixes, lineage.SourcePRBody)
	})
	d.bankSessionCost(a.ID, wire.Cost{Amount: 4, Currency: "USD"})
	d.lineageSettle(2 * time.Second)
	remember("second")
	d.bankSessionCost(a.ID, wire.Cost{Amount: 5, Currency: "USD"})
	unlinked := seeded(t, d, folder, func(a *wire.Agent) { a.StartedByWorkflow = new("daily-review") })
	d.bankSessionCost(unlinked.ID, wire.Cost{Amount: 2, Currency: "USD"})

	first := d.lineageCost(wire.LineageNode{Kind: lineage.KindFeature, Ref: "first"})
	if usd(first.Total) != 4 || len(first.Parts) != 2 {
		t.Fatalf("the first feature must keep both shares: %+v", first)
	}
	if got := d.lineageCost(wire.LineageNode{Kind: lineage.KindEpic, Ref: epic.Ref}); usd(got.Total) != 5 {
		t.Fatalf("epic total: %+v", got)
	}
	spend, err := d.localSpend(wire.SpendRequest{Range: wire.ReportRangeWeek}, time.Now())
	if err != nil || len(spend.ByFeature) != 3 || spend.ByFeature[0].Key != ":overhead" ||
		spend.ByFeature[0].Cost["USD"] != 2 || spend.ByFeature[1].Cost["USD"] != 4 ||
		spend.ByFeature[2].Cost["USD"] != 1 || spend.ByProject[0].Cost["USD"] != 7 {
		t.Fatalf("spend: %+v, %v", spend, err)
	}
}
