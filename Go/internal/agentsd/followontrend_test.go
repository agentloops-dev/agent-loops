package agentsd

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestFollowOnCrossingNeedsEnoughPRsAndHysteresis(t *testing.T) {
	t.Parallel()

	tr := defaultFollowOnTrend()
	w := func(prs int, mean float64) followOnWindow { return followOnWindow{prs: prs, mean: mean} }
	cases := []struct {
		name             string
		rising           bool
		recent, baseline followOnWindow
		want             string
	}{
		{"over the rise line", false, w(20, 1.3), w(20, 1.0), followOnRisingName},
		{"at the rise line", false, w(20, 1.25), w(20, 1.0), ""},
		{"too few recent PRs", false, w(19, 3), w(20, 1.0), ""},
		{"too few baseline PRs", false, w(20, 3), w(19, 1.0), ""},
		{"already rising", true, w(20, 3), w(20, 1.0), ""},
		{"rising, still above steady", true, w(20, 1.11), w(20, 1.0), ""},
		{"rising, back within steady", true, w(20, 1.1), w(20, 1.0), followOnSteadyName},
		{"steady, no change", false, w(20, 1.0), w(20, 1.0), ""},
		{"baseline zero, recent zero", false, w(20, 0), w(20, 0), ""},
		{"baseline zero, recent rises", false, w(20, 0.5), w(20, 0), followOnRisingName},
	}
	for _, c := range cases {
		if got := followOnCrossing(c.rising, &tr, c.recent, c.baseline); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFollowOnTrendInTakesDefaultsForBadValues(t *testing.T) {
	t.Parallel()

	if got := followOnTrendIn(map[string]any{}); got != defaultFollowOnTrend() {
		t.Fatalf("no key: %+v", got)
	}
	got := followOnTrendIn(map[string]any{"followOnTrend": map[string]any{
		"risePercent": 50, "steadyPercent": -1, "recentDays": 14, "minPRs": 5}})
	want := followOnTrend{RisePercent: 50, SteadyPercent: 10, RecentDays: 14, BaselineDays: 28, MinPRs: 5}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A steady line at or over the rise line would flap: it is kept under it.
	if got := followOnTrendIn(map[string]any{"followOnTrend": map[string]any{"risePercent": 8}}); got.SteadyPercent != 4 {
		t.Fatalf("steady %v, want 4", got.SteadyPercent)
	}
	// Windows past the days the ledger keeps fall back.
	if got := followOnTrendIn(map[string]any{"followOnTrend": map[string]any{"baselineDays": 200}}); got.RecentDays+got.BaselineDays > usageDaysKept {
		t.Fatalf("windows %d + %d over %d", got.RecentDays, got.BaselineDays, usageDaysKept)
	}
}

func TestFollowOnLookRaisesOncePerCrossing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	d, _ := start(t, dir)
	defer d.Shutdown()
	now := time.Now()
	merged := lineage.OutcomeMerged
	repo := forgeRepo{forge: "github", path: "alexec/agents"}
	repoText := "github:alexec/agents"
	next := 0
	add := func(days float64, commits int64) {
		next++
		at := wire.DateOf(now.Add(-time.Duration(days * float64(24*time.Hour))))
		n := wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindPR,
			Ref: "github:pull:alexec/agents#" + strconv.Itoa(next)},
			Repo: &repoText, Banked: wire.LineageCost{Cost: map[string]float64{}},
			Outcome: &merged, EndedAt: &at, FollowOnCommits: &commits}
		d.workMu.Lock()
		d.costLedgerLocked().Nodes[costKey(n.Node)] = n
		d.workMu.Unlock()
	}
	// Baseline: 20 PRs, 8 to 34 days ago, a mean of 1.
	for i := range 20 {
		add(8+float64(i), 1)
	}
	// Recent: 20 PRs in the last 7 days, a mean of 2.
	for i := range 20 {
		add(0.1+float64(i)*0.3, 2)
	}
	folder := dir
	looks := []followOnFolder{{folder: folder, repo: repo, trend: defaultFollowOnTrend()}}
	count := func(name string) int {
		n := 0
		for _, e := range d.eventsPage(&wire.EventsListRequest{}).Events {
			if e.Name == name {
				n++
				if e.Details["repo"] != "alexec/agents" || e.Details["prs"] != "20" || e.Details["baseline_prs"] != "20" {
					t.Fatalf("details %v", e.Details)
				}
			}
		}
		return n
	}

	d.lookAtFollowOn(now, looks, []string{folder})
	if n := count(followOnRisingName); n != 1 {
		t.Fatalf("first look: %d rising, want 1", n)
	}
	d.lookAtFollowOn(now, looks, []string{folder})
	if n := count(followOnRisingName); n != 1 {
		t.Fatalf("second look: %d rising, want still 1", n)
	}
	if _, err := os.Stat(d.followOnStatePath()); err != nil {
		t.Fatalf("state not saved: %v", err)
	}

	// The recent PRs come back to the baseline: steady, once.
	d.workMu.Lock()
	for k, n := range d.costLedgerLocked().Nodes {
		if n.EndedAt != nil && now.Sub(n.EndedAt.Time()) < 7*24*time.Hour {
			one := int64(1)
			n.FollowOnCommits = &one
			d.costLedgerLocked().Nodes[k] = n
		}
	}
	d.workMu.Unlock()
	d.lookAtFollowOn(now, looks, []string{folder})
	d.lookAtFollowOn(now, looks, []string{folder})
	if n := count(followOnSteadyName); n != 1 {
		t.Fatalf("steady %d, want 1", n)
	}
}
