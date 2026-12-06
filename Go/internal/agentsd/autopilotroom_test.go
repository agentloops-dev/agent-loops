package agentsd

import (
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// autopilot/status says the room when Autopilot is on (#8278): places working and the limit,
// the open-PR limit and capacity. Off says none.
func TestAutopilotStatusSaysTheRoom(t *testing.T) {
	t.Parallel()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)

	var st wire.AutopilotStatus
	mustUnmarshal(t, c.call(t, 2, "autopilot/status", map[string]any{"folder": url}), &st)
	if st.Room != nil {
		t.Fatalf("off has a room: %+v", st.Room)
	}
	mustUnmarshal(t, c.call(t, 3, "autopilot/set", map[string]any{"folder": url, "mode": "on"}), &st)
	mustUnmarshal(t, c.call(t, 4, "autopilot/status", map[string]any{"folder": url}), &st)
	r := st.Room
	if r == nil || r.Working != 0 || r.MostWorking != int64(sessionadmission.DefaultLimits().Working) || r.MostOpenPRs != defaultHelpersNotArchived ||
		r.Capacity != wire.CapacityLevelOk || r.Places == nil || len(r.Places) != 0 {
		t.Fatalf("%+v", r)
	}
	// A folder with no forge has no open pull requests.
	if r.OpenPRs != nil && *r.OpenPRs != 0 {
		t.Fatalf("open PRs %d", *r.OpenPRs)
	}
}

// An over-budget epic's budget is its spend, as the pause counts it, against its kept estimate,
// with the time at work of the epic and its children (#8278).
func TestAutopilotBudgetOf(t *testing.T) {
	t.Parallel()
	epic := wire.LineageNode{Kind: lineage.KindIssue, Ref: "github:issue:o/r#1"}
	child := wire.LineageNode{Kind: lineage.KindIssue, Ref: "github:issue:o/r#2"}
	cost := func(usd, seconds float64) wire.LineageCost {
		return wire.LineageCost{Cost: map[string]float64{"USD": usd}, WorkingSeconds: seconds}
	}
	level, parent, hours := "epic", epic.Ref, 3*3600.0
	nodes := []wire.LineageCostNode{
		{Node: epic, Level: &level, Banked: cost(8, 600),
			Estimate: &wire.LineageEstimateKept{Cost: map[string]float64{"USD": 20}, WorkingSeconds: &hours}},
		{Node: child, Parent: &parent, Banked: cost(40, 3000)},
	}
	b, ok := autopilotBudgetOf(nodes, epic)
	if !ok || b.Currency != "USD" || b.Spent != 48 || b.Estimate != 20 || b.PauseAt != autopilotOverAt {
		t.Fatalf("%+v %v", b, ok)
	}
	if b.SpentSeconds == nil || *b.SpentSeconds != 3600 || b.EstimateSeconds == nil || *b.EstimateSeconds != hours {
		t.Fatalf("seconds %+v", b)
	}
	if _, ok := autopilotBudgetOf(nodes, child); ok {
		t.Fatal("a child has no epic's estimate")
	}
}

// Main's failed run is the newest failed or timed-out run of the watched workflow on main, a
// re-run's attempt over its first; not a PR's run or another workflow's (#8278).
func TestMainFailedRun(t *testing.T) {
	t.Parallel()
	if got := mainFailedRun(nil, "ci.yml"); got != "" {
		t.Fatal(got)
	}
	run := func(ref string, made int64, conclusion string, attempt int) citimings.Run {
		r := ciRun(ref, made, conclusion, attempt)
		r.URL = "https://github.com/o/r/actions/runs/" + ref + "/" + strconv.Itoa(attempt)
		return r
	}
	runs := []citimings.Run{run("a", 100, "failure", 1), run("b", 200, "timed_out", 1), run("b", 200, "failure", 2), run("c", 300, "success", 1)}
	pr := run("d", 400, "failure", 1)
	pr.Event = "pull_request"
	other := run("e", 500, "failure", 1)
	other.Workflow = "other.yml"
	runs = append(runs, pr, other)
	if got := mainFailedRun(runs, "ci.yml"); got != "https://github.com/o/r/actions/runs/b/2" {
		t.Fatal(got)
	}
}
