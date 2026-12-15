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

func TestCycletimeHistorySplitsAndCountsMissingStarts(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	// A fixed clock at local noon (#6927): with the real clock, the merges an hour or two
	// before now are on yesterday from midnight to 02:00, and a slow run can cross the hour.
	y, m, day := time.Now().Date()
	now := time.Date(y, m, day, 12, 0, 0, 0, time.Local)
	repo := "github:alexec/agents"
	str := func(s string) *string { return &s }
	date := func(at time.Time) *wire.Date { v := wire.DateOf(at); return &v }
	ref := func(n int) string { return "github:issue:alexec/agents#" + strconv.Itoa(n) }
	closed, merged, level := str("closed"), str(lineage.OutcomeMerged), str("story")
	issue := func(n int, started *wire.Date) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: ref(n)},
			Repo: str(repo), Banked: wire.LineageCost{Cost: map[string]float64{}},
			StartedAt: started, Level: level,
			Resolved: &wire.LineageResolved{Title: "Work", State: closed, Labels: []string{"enhancement", "story"}}}
	}
	pr := func(n, fixes int, opened, ended *wire.Date) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindPR,
			Ref: "github:pull:alexec/agents#" + strconv.Itoa(n)},
			Repo: str(repo), Banked: wire.LineageCost{Cost: map[string]float64{}},
			Fixes: []string{ref(fixes)}, Outcome: merged, EndedAt: ended, OpenedAt: opened}
	}
	// #9501: issue 1 has no repo yet; its ref names it, and a repo filter keeps it.
	noRepo := issue(1, date(now.Add(-10*time.Hour)))
	noRepo.Repo = nil
	nodes := []wire.LineageCostNode{
		noRepo,
		pr(11, 1, date(now.Add(-8*time.Hour)), date(now.Add(-2*time.Hour))),
		issue(2, date(now.Add(-26*time.Hour))),
		pr(12, 2, nil, date(now.Add(-25*time.Hour))),
		issue(3, nil),
		pr(13, 3, nil, date(now.Add(-time.Hour))),
		pr(14, 0, nil, date(now.Add(-time.Hour))),
		pr(15, 0, nil, date(now.AddDate(0, 0, -100))),
	}

	d.workMu.Lock()
	f := d.costLedgerLocked()
	for _, n := range nodes {
		f.Nodes[costKey(n.Node)] = n
	}
	d.workMu.Unlock()

	var served wire.CycleTimeHistory
	if err := json.Unmarshal(c.call(t, 1, "cycletime/history", map[string]any{}), &served); err != nil {
		t.Fatal(err)
	}
	if served.Now == "" || served.Hours == nil || served.Days == nil {
		t.Fatalf("served: %+v", served)
	}

	h := d.cycletimeHistory(now, nil)
	answer, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Hours map[string]struct {
			Samples json.RawMessage `json:"samples"`
		} `json:"hours"`
	}
	if err := json.Unmarshal(answer, &raw); err != nil {
		t.Fatal(err)
	}
	if got := string(raw.Hours[hourStamp(now.Add(-time.Hour))].Samples); got != "[]" {
		t.Fatalf("no-start samples %s, want []", got)
	}
	if h.Now != hourStamp(now) || h.TimeZone == nil {
		t.Fatalf("now %q, zone %v", h.Now, h.TimeZone)
	}
	today := h.Days[dayStamp(now)]
	if len(today.Samples) != 1 || today.NoStart != 2 {
		t.Fatalf("today: %+v", today)
	}
	s := today.Samples[0]
	if s.Cycle != 8*3600 || s.Coding == nil || *s.Coding != 2*3600 || s.Pr == nil || *s.Pr != 6*3600 {
		t.Fatalf("sample: %+v", s)
	}
	if s.Level != "story" || lineage.FullRepoText(s.Repo) != lineage.FullRepoText(repo) {
		t.Fatalf("sample level %q repo %q", s.Level, s.Repo)
	}
	yesterday := h.Days[dayStamp(now.Add(-26*time.Hour))]
	if len(yesterday.Samples) != 1 || yesterday.NoStart != 0 {
		t.Fatalf("yesterday: %+v", yesterday)
	}
	if yesterday.Samples[0].Cycle != 3600 || yesterday.Samples[0].Coding != nil || yesterday.Samples[0].Pr != nil {
		t.Fatalf("yesterday's sample: %+v", yesterday.Samples[0])
	}
	if len(h.Days) != 2 {
		t.Fatalf("days: %+v", h.Days)
	}
	var samples, noStart int
	for _, b := range h.Hours {
		samples += len(b.Samples)
		noStart += int(b.NoStart)
	}
	if samples != 2 || noStart != 2 {
		t.Fatalf("hours: %d samples, %d no start", samples, noStart)
	}

	// The repo is worked out before the filter (#9501): the project's repo keeps issue 1, as
	// Velocity does; another repo keeps nothing.
	kept := d.cycletimeHistory(now, repoSet{lineage.FullRepoText(repo): true}).Days[dayStamp(now)]
	if len(kept.Samples) != 1 || kept.NoStart != 2 {
		t.Fatalf("the project's repo: %+v", kept)
	}
	if other := d.cycletimeHistory(now, repoSet{lineage.FullRepoText("github:alexec/web"): true}); len(other.Days) != 0 {
		t.Fatalf("another repo: %+v", other.Days)
	}
}

// #9493: cycletime/history reads only the window's repos and days of the ledger: an issue
// in another repo, one that landed before the days, and an epic by parent are not read; a
// fixer outside the days still is, for the start; a revert in the days keeps its old landing.
func TestCycleNodesKeepOnlyTheWindowsRecentWork(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.Local)
	since := wire.DateOf(now.AddDate(0, 0, -usageDaysKept))
	str := func(s string) *string { return &s }
	date := func(at time.Time) *wire.Date { v := wire.DateOf(at); return &v }
	issue := func(repo string, n int, parent *string) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindIssue,
			Ref: "github:issue:" + repo + "#" + strconv.Itoa(n)}, Repo: str("github:" + repo), Parent: parent}
	}
	pr := func(repo string, n int, fixes string, outcome string, ended time.Time) wire.LineageCostNode {
		return wire.LineageCostNode{Node: wire.LineageNode{Kind: lineage.KindPR,
			Ref: "github:pull:" + repo + "#" + strconv.Itoa(n)}, Repo: str("github:" + repo),
			Fixes: []string{fixes}, Outcome: str(outcome), EndedAt: date(ended)}
	}
	recent, old := now.Add(-time.Hour), now.AddDate(0, 0, -100)
	epic := issue("a/ours", 9, nil)
	nodes := []wire.LineageCostNode{
		issue("a/ours", 1, str(epic.Node.Ref)),
		pr("a/ours", 11, "github:issue:a/ours#1", lineage.OutcomeMerged, recent),
		pr("a/ours", 21, "github:issue:a/ours#1", lineage.OutcomeClosed, old),
		issue("a/ours", 2, nil),
		pr("a/ours", 12, "github:issue:a/ours#2", lineage.OutcomeMerged, old),
		issue("a/ours", 3, nil),
		pr("a/ours", 13, "github:issue:a/ours#3", lineage.OutcomeMerged, old),
		pr("a/ours", 23, "github:issue:a/ours#3", lineage.OutcomeReverted, recent),
		epic,
		pr("a/ours", 19, epic.Node.Ref, lineage.OutcomeMerged, recent),
		issue("b/theirs", 4, nil),
		pr("b/theirs", 14, "github:issue:b/theirs#4", lineage.OutcomeMerged, recent),
	}
	ledger := map[string]wire.LineageCostNode{}
	for _, n := range nodes {
		ledger[costKey(n.Node)] = n
	}
	repos := repoSet{lineage.FullRepoText("github:a/ours"): true}
	got, noStart := cycleNodes(ledger, repos, since)
	refs := func(ns []wire.LineageCostNode) []string {
		out := make([]string, 0, len(ns))
		for i := range ns {
			out = append(out, ns[i].Node.Ref)
		}
		slices.Sort(out)
		return out
	}
	want := []string{"github:issue:a/ours#1", "github:issue:a/ours#3",
		"github:pull:a/ours#11", "github:pull:a/ours#13", "github:pull:a/ours#21", "github:pull:a/ours#23"}
	if !slices.Equal(refs(got), want) {
		t.Fatalf("nodes %v, want %v", refs(got), want)
	}
	if want := []string{"github:pull:a/ours#11", "github:pull:a/ours#19", "github:pull:a/ours#23"}; !slices.Equal(refs(noStart), want) {
		t.Fatalf("no start %v, want %v", refs(noStart), want)
	}
}
