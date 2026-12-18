package agentsd

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #4596: two merged PRs and a merged revert on two days, in two repositories, go in their
// hours and days; a PR no session worked on, one still open, one closed without a merge and
// one older than the 90 days count nothing.
func TestVelocityHistoryCountsTheLandedPRs(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	now := time.Now()
	yesterday := now.Add(-24 * time.Hour)
	str := func(s string) *string { return &s }
	pr := func(ref, repo string, outcome *string, at time.Time, sessions ...string) wire.LineageCostNode {
		end := wire.DateOf(at)
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindPR, Ref: ref}, Repo: str(repo),
			Banked: wire.LineageCost{Cost: map[string]float64{}}, Outcome: outcome, EndedAt: &end, Sessions: sessions}
	}
	merged, reverted, closed := str(lineage.OutcomeMerged), str(lineage.OutcomeReverted), str(lineage.OutcomeClosed)
	d.workMu.Lock()
	f := d.costLedgerLocked()
	nodes := make([]wire.LineageCostNode, 0, 8)
	for _, n := range []wire.LineageCostNode{
		pr("github:issue:alexec/agents#1", "github:alexec/agents", merged, yesterday, "s1"),
		pr("github:issue:alexec/agents#2", "github:alexec/agents", merged, now, "s2"),
		pr("github:issue:alexec/agents#3", "github:alexec/agents", reverted, now, "s3"),
		pr("github:issue:alexec/other#4", "github:alexec/other", merged, now, "s4"),
		pr("github:issue:alexec/agents#5", "github:alexec/agents", merged, now),                           // no session
		pr("github:issue:alexec/agents#6", "github:alexec/agents", nil, now, "s6"),                        // still open
		pr("github:issue:alexec/agents#7", "github:alexec/agents", closed, now, "s7"),                     // closed
		pr("github:issue:alexec/agents#8", "github:alexec/agents", merged, now.AddDate(0, 0, -120), "s8"), // too old
	} {
		f.Nodes[costKey(n.Node)] = n
		nodes = append(nodes, n)
	}
	// As noteMergeLocked keeps it when each PR's outcome changes: the sessions are its
	// lineage links, which a refresh would read again and this test has none of.
	d.multiplierMerges = lineage.Merges(nodes, lineage.AllMerges)
	d.workMu.Unlock()

	var h wire.VelocityHistory
	if err := json.Unmarshal(c.call(t, 1, "velocity/history", map[string]any{}), &h); err != nil {
		t.Fatal(err)
	}
	if h.Now != hourStamp(now) || h.TimeZone == nil {
		t.Fatalf("now %q, zone %v", h.Now, h.TimeZone)
	}
	agents, other := "github:alexec/agents", "github:alexec/other"
	today := map[string]wire.VelocityBucket{agents: {Merged: 2, Reverted: 1}, other: {Merged: 1}}
	if dayStamp(yesterday) == dayStamp(now) {
		t.Skip("yesterday is today")
	}
	if got := h.Days[dayStamp(now)]; len(got) != 2 || got[agents] != today[agents] || got[other] != today[other] {
		t.Fatalf("today: %+v", got)
	}
	if got := h.Days[dayStamp(yesterday)]; len(got) != 1 || got[agents] != (wire.VelocityBucket{Merged: 1}) {
		t.Fatalf("yesterday: %+v", got)
	}
	if len(h.Days) != 2 {
		t.Fatalf("days: %+v", h.Days)
	}
	if got := h.Hours[hourStamp(now)]; got[agents] != today[agents] || got[other] != today[other] {
		t.Fatalf("this hour: %+v", got)
	}
	if got := h.Hours[hourStamp(yesterday)]; got[agents] != (wire.VelocityBucket{Merged: 1}) {
		t.Fatalf("yesterday's hour: %+v", got)
	}
}

// #8773: a project's window reads Velocity, Cycle time and the Multiplier of its own repos
// only: a PR in another project's repo, or in a repo no folder of the project pushes to,
// counts nothing there; with no project every repo counts, as before.
func TestReportsCountOnlyTheProjectsRepos(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	ours, theirs := forgeRepo{"github", "alexec/ours"}, forgeRepo{"github", "alexec/theirs"}
	one := inProjectFolder(t, d, c, 1, "p-one", ours)
	two := inProjectFolder(t, d, c, 2, "p-two", theirs)
	setRepos(d, map[string]forgeRepo{one: ours, two: theirs})

	now := time.Now()
	str := func(s string) *string { return &s }
	date := func(at time.Time) *wire.Date { v := wire.DateOf(at); return &v }
	// Each repo's issue n, started 10 h ago, and its PR 10+n, merged an hour ago by a session.
	work := func(r forgeRepo, n int, repo string) []wire.LineageCostNode {
		issue := r.issue(n)
		return []wire.LineageCostNode{
			{Node: issue, Repo: str(repo), Banked: wire.LineageCost{Cost: map[string]float64{}},
				StartedAt: date(now.Add(-10 * time.Hour)), Level: str("story"),
				Resolved: &wire.LineageResolved{Title: "Work", State: str("closed"), Labels: []string{"story"}}},
			{Node: r.pr(10 + n), Repo: str(repo), Banked: wire.LineageCost{Cost: map[string]float64{}},
				Fixes: []string{issue.Ref}, Outcome: str(lineage.OutcomeMerged),
				EndedAt: date(now.Add(-time.Hour)), OpenedAt: date(now.Add(-5 * time.Hour)),
				Sessions: []string{"s" + strconv.Itoa(n)}},
		}
	}
	d.workMu.Lock()
	f := d.costLedgerLocked()
	var nodes []wire.LineageCostNode
	// The old short form and the full form of a repo are the same repo.
	for _, w := range [][]wire.LineageCostNode{
		work(ours, 1, "github:alexec/ours"), work(ours, 2, "github:repo:#alexec/ours"),
		work(theirs, 3, "github:alexec/theirs"), work(forgeRepo{"github", "alexec/nobody"}, 4, "github:alexec/nobody"),
	} {
		for _, n := range w {
			f.Nodes[costKey(n.Node)] = n
			nodes = append(nodes, n)
		}
	}
	d.multiplierMerges = lineage.Merges(nodes, lineage.AllMerges)
	d.workMu.Unlock()

	merged := func(h wire.VelocityHistory) int64 {
		var total int64
		for _, byRepo := range h.Days {
			for _, b := range byRepo {
				total += b.Merged
			}
		}
		return total
	}
	velocity := func(id int, params map[string]any) wire.VelocityHistory {
		var h wire.VelocityHistory
		must(t, json.Unmarshal(c.call(t, id, "velocity/history", params), &h))
		return h
	}
	if got := merged(velocity(3, map[string]any{"project": "p-one"})); got != 2 {
		t.Fatalf("p-one's velocity: %d PRs, want its 2", got)
	}
	if got := merged(velocity(4, map[string]any{"project": "p-two"})); got != 1 {
		t.Fatalf("p-two's velocity: %d PRs, want its 1", got)
	}
	if got := merged(velocity(5, map[string]any{})); got != 4 {
		t.Fatalf("no project: %d PRs, want all 4", got)
	}
	// #9501: a window of folders in no project sends its folders: their repos alone count, and a
	// path that is not a folder here counts nothing.
	if got := merged(velocity(8, map[string]any{"folders": []string{two}})); got != 1 {
		t.Fatalf("folder two: %d PRs, want its 1", got)
	}
	if got := merged(velocity(9, map[string]any{"folders": []string{"/no/such/folder"}})); got != 0 {
		t.Fatalf("an unknown folder: %d PRs, want none", got)
	}

	if got := merged(velocity(10, map[string]any{"folders": []string{}})); got != 0 {
		t.Fatalf("no local folders: %d PRs, want none", got)
	}

	var cycle wire.CycleTimeHistory
	must(t, json.Unmarshal(c.call(t, 6, "cycletime/history", map[string]any{"project": "p-two"}), &cycle))
	var samples int
	for _, b := range cycle.Days {
		for _, s := range b.Samples {
			if lineage.FullRepoText(s.Repo) != "github:repo:#alexec/theirs" {
				t.Fatalf("p-two's cycle time has %s", s.Repo)
			}
			samples++
		}
	}
	if samples != 1 {
		t.Fatalf("p-two's cycle time: %d samples, want 1", samples)
	}

	var m wire.Multiplier
	must(t, json.Unmarshal(c.call(t, 7, "multiplier/state", map[string]any{"project": "p-one"}), &m))
	if m.PrsMerged != 2 || m.MostAtOnce != nil {
		t.Fatalf("p-one's multiplier: %d PRs, most at once %v; want 2 and none", m.PrsMerged, m.MostAtOnce)
	}

	// #9493: a merge tells only the projects of its repo, so only their windows read again.
	if got := d.projectsOfRepo(lineage.RepoOf(ours.pr(11))); !slices.Equal(got, []string{"p-one"}) {
		t.Fatalf("projects of ours: %v, want [p-one]", got)
	}
	if got := d.projectsOfRepo(lineage.RepoOf(forgeRepo{"github", "alexec/nobody"}.pr(14))); len(got) != 0 {
		t.Fatalf("projects of nobody's repo: %v, want none", got)
	}
}
