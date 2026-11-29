package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestStampIssuePlanning(t *testing.T) {
	const (
		ship    = "github:goal:alexec/agents#ship"
		speed   = "github:goal:alexec/agents#speed"
		bugs    = "github:lane:alexec/agents#bugs"
		urgent  = "github:lane:alexec/agents#urgent"
		review  = "folder:lane:mac/planning#review"
		foreign = "github:lane:elsewhere/agents#bugs"
	)
	lanes := []lineage.Snapshot{
		{Ref: bugs, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:alexec/agents is:issue is:open label:bug", Order: "updated-desc"},
		{Ref: urgent, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:alexec/agents is:issue is:open label:urgent", Order: "updated-desc"},
		{Ref: foreign, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:elsewhere/agents is:issue label:bug", Order: "updated-desc"},
	}
	var cache laneFilterCache
	for _, test := range []struct {
		name, explicit, lane, reason string
		labels                       []string
		truncated                    bool
	}{
		{name: "explicit wins over two matches", explicit: review, lane: review, labels: []string{"bug", "urgent"}},
		{name: "one match in the issue repo", lane: bugs, labels: []string{"Bug"}},
		{name: "two matches", reason: "More than one lane query matches the issue.", labels: []string{"bug", "urgent"}},
		{name: "no match", reason: "No lane query matches the issue."},
		{name: "another match is possible", reason: "The issue labels are incomplete, so the lane cannot be determined.", labels: []string{"bug"}, truncated: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			issue := issueLaneInput{repo: forgeRepo{"github", "alexec/agents"}, state: lineage.SnapshotOpen,
				labels: test.labels, labelsTruncated: test.truncated}
			body, reason, err := cache.stampIssuePlanning("Issue text.", []string{ship, speed, ship}, test.explicit, issue, lanes)
			if err != nil {
				t.Fatal(err)
			}
			want := "Issue text.\n\nGoal: " + ship + "\nGoal: " + speed
			if test.lane != "" {
				want += "\nLane: " + test.lane
			}
			if body != want || reason != test.reason {
				t.Fatalf("body = %q, want %q; reason = %q, want %q", body, want, reason, test.reason)
			}

			// The forge poll must read the stamped body as lineage references.
			item := wire.ForgeItem{Node: issue.repo.issue(1)}
			edges := lineageForgeEdges(item, wire.ForgeItemDetail{Body: body}, nil)
			wantRefs := []string{ship, speed}
			if test.lane != "" {
				wantRefs = append(wantRefs, test.lane)
			}
			if len(edges) != len(wantRefs) {
				t.Fatalf("edges = %+v, want refs %v", edges, wantRefs)
			}
			for i, ref := range wantRefs {
				if edges[i].Rel != lineage.RelReferences || edges[i].To.Ref != ref {
					t.Fatalf("edge %d = %+v, want reference to %s", i, edges[i], ref)
				}
			}
		})
	}
}

func TestStampIssuePlanningRejectsWrongRefKind(t *testing.T) {
	var cache laneFilterCache
	const body = "Issue text."
	stamped, _, err := cache.stampIssuePlanning(body, nil, "github:goal:alexec/agents#ship", issueLaneInput{}, nil)
	if err == nil || stamped != body {
		t.Fatalf("body = %q, error = %v", stamped, err)
	}
}
