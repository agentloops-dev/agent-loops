package agentsd

import (
	"maps"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutopilotMainCIRecovery(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	holdHelperStarts(d, false)
	first, second := planIssue(500, "open", "priority:high"), planIssue(501, "open", "priority:high")
	gh.mu.Lock()
	gh.open = append(gh.open, first, second)
	gh.mu.Unlock()
	must(t, d.editRecord(folder, func(p *wire.Folder) {
		p.Autopilot = &wire.FolderAutopilot{Mode: wire.AutopilotModeHigh}
	}))

	params := map[string]any{"folder": store.FolderURL(folder)}
	status := func(id int) map[string]wire.AutopilotRow {
		t.Helper()
		var st wire.AutopilotStatus
		mustUnmarshal(t, c.call(t, id, "autopilot/status", params), &st)
		rows := make(map[string]wire.AutopilotRow, len(st.Rows))
		for _, row := range st.Rows {
			rows[row.Ref] = row
		}
		return rows
	}
	// A status file from an older daemon can still contain this row.
	must(t, d.autopilotNote(folder, wire.AutopilotRow{
		Ref: autopilotMainRef, Kind: wire.AutopilotRowKindLead, State: wire.AutopilotRowStateWaiting, Reason: "main is green",
	}))
	if rows := status(201); len(rows) != 0 {
		t.Fatalf("status before the pause: %+v", rows)
	}

	repo := citimings.Repo{Forge: "github", Path: "alexec/agents"}
	at := nowFunc()
	must(t, d.ciTimings().Put(repo, ciRun("github:run:alexec/agents#1", at.Add(-2*time.Hour-10*time.Minute).Unix(), "failure", 1)))
	d.autopilotRun(t.Context())
	rows := status(202)
	if rows[autopilotMainRef].State != wire.AutopilotRowStatePaused || len(d.Store.AgentsIn(folder)) != 0 {
		t.Fatalf("red main must pause starts: %+v", rows)
	}
	refs := []string{forgeItemOf(&first, "").Node.Ref, forgeItemOf(&second, "").Node.Ref}
	for _, ref := range refs {
		if row := rows[ref]; row.State != wire.AutopilotRowStateWaiting || row.Reason != autopilotMainRedWait {
			t.Fatalf("%s: got %+v, want waiting for main", ref, row)
		}
	}

	must(t, d.ciTimings().Put(repo, ciRun("github:run:alexec/agents#2", at.Add(-10*time.Minute).Unix(), "success", 1)))
	// One lane a run: the first run starts #500, the second #501.
	d.autopilotRun(t.Context())
	if rows := status(206); rows[refs[0]].State != wire.AutopilotRowStateStarted || rows[refs[1]].Reason != autopilotOneARun {
		t.Fatalf("the first green run: %+v", rows)
	}
	started := func(id int) map[string]wire.UUID {
		t.Helper()
		d.autopilotRun(t.Context())
		rows := status(id)
		if len(rows) != 2 || len(d.Store.AgentsIn(folder)) != 2 {
			t.Fatalf("green main must show exactly two starts: %+v", rows)
		}
		sessions := make(map[string]wire.UUID, len(refs))
		for _, ref := range refs {
			row := rows[ref]
			if row.State != wire.AutopilotRowStateStarted || row.Session == nil {
				t.Fatalf("%s: got %+v, want a started session", ref, row)
			}
			sessions[ref] = *row.Session
		}
		return sessions
	}
	if a, b := started(203), started(204); !maps.Equal(a, b) {
		t.Fatalf("the next pass replaced sessions: %v, then %v", a, b)
	}
	if state := d.autopilotRowState(folder, autopilotMainRef); state != "" {
		t.Fatalf("the main row remains in the store: %s", state)
	}
	var activity wire.AutopilotLog
	mustUnmarshal(t, c.call(t, 205, "autopilot/log", params), &activity)
	resumes := 0
	for _, entry := range activity.Entries {
		if entry.Kind == wire.AutopilotLogKindResumed && entry.Ref != nil && *entry.Ref == autopilotMainRef {
			if entry.Reason != "main is green" {
				t.Fatalf("resume reason: %q", entry.Reason)
			}
			resumes++
		}
	}
	if resumes != 1 {
		t.Fatalf("got %d main resume entries, want 1", resumes)
	}
}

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
	d.autopilotPause(folder, autopilotMainRef, "main has been red since 09:00.")
	// Choose a, StartSession a.
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 0 {
		t.Fatalf("a lane started while main's pause stands: %d lanes", len(lanes))
	}
	if row := autopilotRowOf(t, d, folder, "#700"); row.State != wire.AutopilotRowStateWaiting || row.Reason != autopilotMainRedWait {
		t.Fatalf("the issue's row: %+v; want waiting, %q", row, autopilotMainRedWait)
	}

	// Main is green: the pause ends and the next run starts the lane.
	if _, err := d.autopilotClearPause(folder, autopilotMainRef); err != nil {
		t.Fatal(err)
	}
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)
	if lanes := d.Store.AgentsIn(folder); len(lanes) != 1 {
		t.Fatalf("after main is green: %d lanes, want 1", len(lanes))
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
