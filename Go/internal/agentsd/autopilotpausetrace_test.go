package agentsd

import (
	"maps"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutopilotMainCIRecovery(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	holdHelperStarts(d, false)
	epic := planIssue(800, "open", "epic", "priority:high")
	issue := planIssue(500, "open", "priority:high")
	gh.mu.Lock()
	gh.epics = []githubmcp.Item{epic}
	gh.plan = githubmcp.Plan{Epic: epic}
	gh.open = append(gh.open, issue)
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
	refs := []string{forgeItemOf(&epic, "").Node.Ref, forgeItemOf(&issue, "").Node.Ref}
	for _, ref := range refs {
		if row := rows[ref]; row.State != wire.AutopilotRowStateWaiting || row.Reason != autopilotMainRedWait {
			t.Fatalf("%s: got %+v, want waiting for main", ref, row)
		}
	}

	must(t, d.ciTimings().Put(repo, ciRun("github:run:alexec/agents#2", at.Add(-10*time.Minute).Unix(), "success", 1)))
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
	if first, second := started(203), started(204); !maps.Equal(first, second) {
		t.Fatalf("the second pass replaced sessions: %v, then %v", first, second)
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
	epicRef := forgeItemOf(&epic, "").Node.Ref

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
