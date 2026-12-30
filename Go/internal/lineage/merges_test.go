package lineage

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Only a PR an agent worked on, that merged or was a merged revert at or after since, counts.
func TestMergesLeavesOut(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	since := wire.DateOf(now.Add(-7 * 24 * time.Hour))
	merged, closed, reverted := OutcomeMerged, OutcomeClosed, OutcomeReverted
	old, recent := wire.DateOf(now.Add(-8*24*time.Hour)), wire.DateOf(now.Add(-time.Hour))
	pr := func(ref string) wire.LineageNode { return wire.LineageNode{Kind: KindPR, Ref: ref} }
	nodes := []wire.LineageCostNode{
		{Node: pr("github:issue:o/r#1"), Outcome: &merged, EndedAt: &recent, Sessions: []string{"s"}},
		{Node: pr("github:issue:o/r#2"), Outcome: &merged, EndedAt: &recent},
		{Node: pr("github:issue:o/r#3"), Outcome: &merged, EndedAt: &old, Sessions: []string{"s"}},
		{Node: pr("github:issue:o/r#4"), Outcome: &closed, EndedAt: &recent, Sessions: []string{"s"}},
		{Node: pr("github:issue:o/r#5"), Sessions: []string{"s"}},
		{Node: wire.LineageNode{Kind: KindIssue, Ref: "github:issue:o/r#6"}, Outcome: &merged, EndedAt: &recent, Sessions: []string{"s"}},
		{Node: pr("github:issue:o/r#7"), Outcome: &reverted, EndedAt: &recent, Sessions: []string{"s"}},
	}
	got := Merges(nodes, since)
	if len(got) != 2 || got[pr("github:issue:o/r#1")] != (Merge{At: recent}) ||
		got[pr("github:issue:o/r#7")] != (Merge{At: recent, Reverted: true}) {
		t.Fatalf("merges %v", got)
	}
	if all := Merges(nodes, AllMerges); len(all) != 3 {
		t.Fatalf("every merge: %v", all)
	}
}
