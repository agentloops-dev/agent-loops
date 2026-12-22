package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestAutopilotRepairsALostStartedRow replays the model's Status counterexample (#8113,
// specs/5897-autopilot/model, Status.cfg): Wake, Choose a, StartSession a, Crash before the
// note, Restart, then every run skips a, because its session takes it. With RepairRow = TRUE the
// next lane run writes a's started row, with its session, and a later run keeps it.
func TestAutopilotRepairsALostStartedRow(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	gh.mu.Lock()
	gh.open = append(gh.open, planIssue(900, "open", "priority:high"))
	gh.mu.Unlock()

	// Choose a, StartSession a: startFor saves the lane; the crash comes before autopilotNote.
	item := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#900"}, Title: "Issue"}
	id, _, err := d.autopilotStartLane(t.Context(), folder, item)
	if err != nil {
		t.Fatal(err)
	}
	if rows := autopilotRows(t, d, folder); len(rows) != 0 {
		t.Fatalf("rows before the restart: %+v", rows)
	}

	// Restart, Wake: the issue is taken, so no run starts it again; the row must still tell.
	for range 2 {
		d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)
		if lanes := d.Store.LiveAgentsIn(folder); len(lanes) != 1 {
			t.Fatalf("%d lanes, want 1: the issue started twice", len(lanes))
		}
		row := autopilotRowOf(t, d, folder, "#900")
		if row.State != wire.AutopilotRowStateStarted || row.Kind != wire.AutopilotRowKindLane || row.Session == nil || *row.Session != *id {
			t.Fatalf("the issue's row: %+v; want started with session %s", row, *id)
		}
	}
}
