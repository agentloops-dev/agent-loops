package agentsd

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #8555: Autopilot starts nothing while the machine is near or at capacity, or while the project
// is at its total limit, for leads and lanes, also under project admission, and says why.

// The run's room says the capacity and the limit, for a lead and for a lane: each waits with the
// reason and nothing starts. The leads count in the total.
func TestAutopilotWaitsAtCapacityAndAtTheTotal(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	epic := planIssue(800, "open", "epic", "priority:high")
	gh.mu.Lock()
	gh.epics = []githubmcp.Item{epic}
	gh.plan = githubmcp.Plan{Epic: epic}
	gh.open = append(gh.open, planIssue(500, "open", "priority:high"))
	gh.mu.Unlock()

	run := func() (lead, lane wire.AutopilotRow) {
		t.Helper()
		d.autopilotBegin(folder)
		d.autopilotLeads(t.Context(), folder, wire.AutopilotModeHigh)
		d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
		return autopilotRowOf(t, d, folder, "#800"), autopilotRowOf(t, d, folder, "#500")
	}
	before := len(d.Store.AgentsIn(folder))
	for _, level := range []wire.CapacityLevel{wire.CapacityLevelNear, wire.CapacityLevelFull} {
		d.capMu.Lock()
		d.capLevel = level
		d.capMu.Unlock()
		lead, lane := run()
		want := "capacity " + string(level)
		if lead.State != wire.AutopilotRowStateWaiting || lead.Reason != want || lane.State != wire.AutopilotRowStateWaiting || lane.Reason != want {
			t.Fatalf("%s: lead %+v, lane %+v", level, lead, lane)
		}
	}
	if n := len(d.Store.AgentsIn(folder)); n != before {
		t.Fatalf("%d sessions started at capacity", n-before)
	}

	// Room on the machine, and the total full of leads: no lead and no lane start.
	holdHelperStarts(d, false)
	for range d.helperTotalIn(folder) {
		seededLead(t, d, folder, "a lead")
	}
	before = len(d.Store.AgentsIn(folder))
	if why := d.autopilotLimitRefusal(folder); !strings.Contains(why, "sessions not yet archived (helpers.mostNotArchived)") {
		t.Fatalf("refusal %q", why)
	}
	lead, lane := run()
	if lead.Reason != autopilotLimitRunning || lane.Reason != autopilotLimitRunning {
		t.Fatalf("at the total: lead %+v, lane %+v", lead, lane)
	}
	if n := len(d.Store.AgentsIn(folder)); n != before {
		t.Fatalf("%d sessions started at the total", n-before)
	}
}

// The start reads the room again: a machine that went near capacity, or a total that filled,
// since the run read it refuses the start, with the reason.
func TestAutopilotStartRechecksCapacityAndLeads(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, _, _, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	item := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#600"}, Title: "Issue"}
	before := len(d.Store.AgentsIn(folder))

	holdHelperStarts(d, true)
	if _, _, err := d.autopilotStartLane(t.Context(), folder, item); err == nil || !strings.Contains(err.Error(), "capacity near") {
		t.Fatalf("near capacity: %v", err)
	}
	holdHelperStarts(d, false)
	for range d.helperTotalIn(folder) {
		seededLead(t, d, folder, "a lead")
	}
	before += int(d.helperTotalIn(folder))
	if _, _, err := d.autopilotStartLane(t.Context(), folder, item); err == nil || !strings.Contains(err.Error(), "sessions not yet archived") {
		t.Fatalf("at the total: %v", err)
	}
	if n := len(d.Store.AgentsIn(folder)); n != before {
		t.Fatalf("%d sessions, want %d", n, before)
	}
}

// Under project admission the ledger counts the total, and a start near capacity is refused
// rather than left pending until the machine has room.
func TestAutopilotStartUnderProjectAdmission(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 1},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	item := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:o/r#600"}, Title: "Issue"}

	holdMachine(t, d, set)
	if _, _, err := d.autopilotStartLane(t.Context(), dir, item); err == nil || !strings.Contains(err.Error(), "capacity near") {
		t.Fatalf("near capacity: %v", err)
	}
	if n := len(d.admissionPendingStarts()); n != 0 {
		t.Fatalf("%d pending starts near capacity", n)
	}
	freeMachine(t, d, set)

	if why := d.autopilotLimitRefusal(dir); why != "" {
		t.Fatalf("an empty project has no place: %q", why)
	}
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the person's session running", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	why := d.autopilotLimitRefusal(dir)
	if !strings.Contains(why, "already has 1 of 1 sessions not yet archived (helpers.mostNotArchived)") {
		t.Fatalf("refusal %q", why)
	}
	room := d.autopilotRoomOf(dir)
	if room.Total == nil || *room.Total != 1 || room.MostTotal == nil || *room.MostTotal != 1 {
		t.Fatalf("room does not match admission: %+v", room)
	}
	if _, _, err := d.autopilotStartLane(t.Context(), dir, item); err == nil || !strings.Contains(err.Error(), "1 of 1 sessions") {
		t.Fatalf("at the total: %v", err)
	}
	if n := len(d.admissionPendingStarts()); n != 0 {
		t.Fatalf("%d pending starts at the total", n)
	}
}
