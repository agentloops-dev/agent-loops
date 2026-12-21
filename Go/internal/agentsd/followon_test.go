package agentsd

import (
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestFollowonHistoryCountsMergedPRsWithACount(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	y, m, day := time.Now().Date()
	now := time.Date(y, m, day, 12, 0, 0, 0, time.Local)
	merged, reverted := lineage.OutcomeMerged, lineage.OutcomeReverted
	at := func(h time.Duration) *wire.Date { v := wire.DateOf(now.Add(h)); return &v }
	count := func(n int64) *int64 { return &n }
	repoA, repoB := "github:alexec/agents", "github:alexec/other"
	pr := func(n int, repo string, outcome *string, ended *wire.Date, c *int64) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindPR,
			Ref: "github:pull:" + repo[len("github:"):] + "#" + strconv.Itoa(n)},
			Repo: &repo, Banked: wire.LineageCost{Cost: map[string]float64{}},
			Outcome: outcome, EndedAt: ended, FollowOnCommits: c}
	}
	nodes := []wire.LineageCostNode{
		pr(1, repoA, &merged, at(-2*time.Hour), count(0)),
		pr(2, repoA, &merged, at(-time.Hour), count(3)),
		pr(3, repoB, &merged, at(-time.Hour), count(1)),
		pr(4, repoA, &merged, at(-time.Hour), nil),             // no count: no sample
		pr(5, repoA, &reverted, at(-time.Hour), count(2)),      // not merged
		pr(6, repoA, &merged, at(-100*24*time.Hour), count(5)), // out of the days kept
	}
	d.workMu.Lock()
	f := d.costLedgerLocked()
	for _, n := range nodes {
		f.Nodes[costKey(n.Node)] = n
	}
	d.workMu.Unlock()

	total := func(h wire.FollowOnHistory) (n, sum int) {
		for _, b := range h.Days {
			for _, s := range b.Samples {
				n++
				sum += int(s.Commits)
			}
		}
		return n, sum
	}
	if n, sum := total(d.followonHistory(now, nil)); n != 3 || sum != 4 {
		t.Fatalf("every repo: %d samples, %d commits; want 3, 4", n, sum)
	}
	if n, sum := total(d.followonHistory(now, repoSet{lineage.FullRepoText(repoA): true})); n != 2 || sum != 3 {
		t.Fatalf("one repo: %d samples, %d commits; want 2, 3", n, sum)
	}
}

func TestFollowOnAfterCountsCommitsAfterOpening(t *testing.T) {
	t.Parallel()

	created, _ := payloadTime("2026-12-20T10:00:00Z")
	got := followOnAfter(created, []string{"2026-12-20T09:00:00Z", "2026-12-20T10:00:00Z", "2026-12-20T11:00:00Z", "2026-12-20T12:00:00Z"})
	if got == nil || *got != 2 {
		t.Fatalf("followOnAfter = %v; want 2", got)
	}
	if followOnAfter(created, []string{"nope"}) != nil {
		t.Fatal("an unreadable date must give no count")
	}
	f, err := githubPRFactsOf([]byte(`{"body":"","createdAt":"2026-12-20T10:00:00Z","files":[],"commits":[{"committedDate":"2026-12-20T09:00:00Z"},{"committedDate":"2026-12-20T11:00:00Z"}]}`))
	if err != nil || f.followOn == nil || *f.followOn != 1 {
		t.Fatalf("github facts = %+v, %v; want 1 follow-on", f, err)
	}
	g := gitlabFollowOn([]byte(`{"created_at":"2026-12-20T10:00:00Z"}`), []byte(`[{"committed_date":"2026-12-20T09:00:00Z"},{"committed_date":"2026-12-20T11:00:00Z"},{"committed_date":"2026-12-20T12:00:00Z"}]`))
	if g == nil || *g != 2 {
		t.Fatalf("gitlab follow-on = %v; want 2", g)
	}
}
