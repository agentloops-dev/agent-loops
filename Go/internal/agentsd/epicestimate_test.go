package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// lineage/setEpicEstimate keeps the estimate, on disk too. Autopilot no longer pauses an epic
// over budget (#10152).
func TestSetEpicEstimateKeepsTheEstimate(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	agentsFolder(t, d)
	epic := planIssue(800, "open", "epic")
	node := forgeItemOf(&epic, "").Node
	gh.mu.Lock()
	gh.epics = []githubmcp.Item{epic}
	gh.plan = githubmcp.Plan{Epic: epic}
	gh.mu.Unlock()

	d.workMu.Lock()
	d.noteCostLocked(node, nowFunc(), func(n *wire.LineageCostNode) {
		n.Level = new("epic")
		n.Banked.Cost["USD"] = 220
		n.Estimate = &wire.LineageEstimateKept{At: now(), Cost: map[string]float64{"USD": 100}}
	})
	d.workMu.Unlock()

	set := func(id int, dollars float64) {
		t.Helper()
		var kept wire.LineageEstimateKept
		request := wire.LineageSetEpicEstimateRequest{Node: node, Dollars: dollars, Hours: 1.5}
		mustUnmarshal(t, c.call(t, id, "lineage/setEpicEstimate", request), &kept)
		if kept.Cost["USD"] != dollars || kept.WorkingSeconds == nil || *kept.WorkingSeconds != 5400 ||
			kept.SetBy == nil || *kept.SetBy != "this machine" || kept.At == 0 {
			t.Fatalf("saved estimate: %+v", kept)
		}
	}
	set(1, 90)
	set(2, 120)
	var estimate wire.LineageEstimate
	mustUnmarshal(t, c.call(t, 3, "lineage/estimate", wire.LineageEstimateRequest{Node: node}), &estimate)
	if estimate.Kept == nil || estimate.Kept.Cost["USD"] != 120 {
		t.Fatalf("estimate read after override: %+v", estimate.Kept)
	}

	d.flushCost()
	var ledger costLedgerFile
	if problem := readStore(d.costLedgerPath(), &ledger, "the estimate is missing"); problem != "" {
		t.Fatal(problem)
	}
	if kept := ledger.Nodes[costKey(node)].Estimate; kept == nil || kept.Cost["USD"] != 120 || kept.SetBy == nil {
		t.Fatalf("estimate on disk: %+v", kept)
	}
}
