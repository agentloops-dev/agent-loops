package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestAutopilotLanesHonourMainPause replays the model's Pause counterexample (#8111,
// specs/5897-autopilot/model, Pause.cfg): main goes red, Wake writes the paused "main" row,
// then Choose a and StartSession a. With LanesHonourPause = TRUE the lane run starts nothing
// while the row stands, and its row waits with "main red". The row is read, not CI, so the
// pause holds after a restart too. When main is green again, the lane starts.
func TestAutopilotLanesHonourMainPause(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	gh.mu.Lock()
	gh.open = append(gh.open, planIssue(700, "open", "priority:high"))
	gh.mu.Unlock()

	// FlipRed, Wake: the main check records the pause.
	d.autopilotPause(folder, autopilotMainRef, wire.AutopilotRowKindLead, "main has been red since 09:00.", nil)
	// Choose a, StartSession a.
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 0 {
		t.Fatalf("a lane started while main's pause stands: %d lanes", len(lanes))
	}
	if row := autopilotRowOf(t, d, folder, "#700"); row.State != wire.AutopilotRowStateWaiting || row.Reason != autopilotMainRedWait {
		t.Fatalf("the issue's row: %+v; want waiting, %q", row, autopilotMainRedWait)
	}

	// Main is green: the pause ends and the next run starts the lane.
	d.autopilotResume(folder, autopilotMainRef, wire.AutopilotRowKindLead, "main is green")
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 1 {
		t.Fatalf("after main is green: %d lanes, want 1", len(lanes))
	}
}

// TestAutopilotStrayHonoursEpicPause: a ready child of an epic with no lead gets a lane (#5944),
// but not while the epic's row is paused, over budget or because its lead keeps stopping (#8111).
func TestAutopilotStrayHonoursEpicPause(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	epic := planIssue(800, "open", "epic")
	child := planIssue(801, "open", "priority:high")
	child.ParentRepo, child.ParentNumber = epic.Repo, epic.Number
	gh.mu.Lock()
	gh.open = append(gh.open, child)
	gh.plan = githubmcp.Plan{Epic: epic, Children: []githubmcp.PlanChild{{Item: child}}}
	gh.mu.Unlock()
	epicRef := forgeItemOf(epic, "").Node.Ref

	d.autopilotPause(folder, epicRef, wire.AutopilotRowKindLead, autopilotLeadStopping, nil)
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 0 {
		t.Fatalf("a lane started for a child of a paused epic: %d lanes", len(lanes))
	}

	d.autopilotResume(folder, epicRef, wire.AutopilotRowKindLead, "back under its estimate")
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 1 {
		t.Fatalf("after the epic resumed: %d lanes, want 1 (the stray child)", len(lanes))
	}
}

func autopilotRowOf(t *testing.T, d *Daemon, folder, suffix string) wire.AutopilotRow {
	t.Helper()
	for _, r := range autopilotRows(t, d, folder) {
		if len(r.Ref) >= len(suffix) && r.Ref[len(r.Ref)-len(suffix):] == suffix {
			return r
		}
	}
	t.Fatalf("no row for %s in %+v", suffix, autopilotRows(t, d, folder))
	return wire.AutopilotRow{}
}
