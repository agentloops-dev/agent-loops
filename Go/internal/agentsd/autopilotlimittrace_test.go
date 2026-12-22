package agentsd

import (
	"strconv"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestAutopilotLaneLimitTrace records what Autopilot's lane runs do against the folder's
// helper limits (#8039, specs/5897-autopilot/model). Each run is one pass of the model's
// Wake, Choose, StartSession and Note actions. The test logs one "TLC row" for each run, and
// specs/5897-autopilot/model/validate-trace.sh replays the rows against the model.
//
// A lane that Autopilot starts counts against the limits (#8110, the model's CountsOwnLanes
// = TRUE): with the default total of 5, the sixth run starts nothing. Nothing limits how
// many run (#8542).
func TestAutopilotLaneLimitTrace(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()

	notArchived := d.helperTotalIn(folder)
	runs := int(notArchived) + 1
	gh.mu.Lock()
	for n := 0; n < runs; n++ {
		gh.open = append(gh.open, planIssue(500+n, "open", "priority:high"))
	}
	gh.mu.Unlock()

	for run := 1; run <= runs; run++ {
		d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)
		lanes := d.Store.AgentsIn(folder)
		counted := len(d.helpersIn(folder))
		refused := d.helperLimitRefusal(folder) != ""
		started := 0
		for _, row := range autopilotRows(t, d, folder) {
			if row.State == wire.AutopilotRowStateStarted {
				started++
			}
		}
		t.Logf("run %d: lanes=%d counted=%d limit=%d refused=%t started rows=%d", run, len(lanes), counted, notArchived, refused, started)
		if len(lanes) > run-1 {
			// Only a run that started a lane is a step of the model; the refused run is not.
			t.Log("TLC row [run |-> " + strconv.Itoa(run) + ", lanes |-> " + strconv.Itoa(len(lanes)) +
				", counted |-> " + strconv.Itoa(counted) + ", limit |-> " + strconv.FormatInt(notArchived, 10) + "]")
		}
		wantLanes := min(run, int(notArchived))
		if len(lanes) != wantLanes || counted != wantLanes || refused != (wantLanes == int(notArchived)) {
			t.Fatalf("run %d: %d lanes, %d counted, refused %t; want %d lanes counted, refused once the limit is reached",
				run, len(lanes), counted, refused, wantLanes)
		}
	}

	// A lane that ends its turn keeps its place: only the total of sessions not archived
	// refuses (#8542, #8543). Under the old running limit, a lane that ended its turn freed a
	// place, so run 4 saw no refusal under load (#8181). Wait for that state, then ask again.
	waitFor(t, "a lane ended its turn", func() bool {
		for _, a := range d.Store.AgentsIn(folder) {
			if a.State != wire.AgentStateStarting && a.State != wire.AgentStateRunning {
				return true
			}
		}
		return false
	})
	if why := d.helperLimitRefusal(folder); !strings.Contains(why, "helpers.mostNotArchived") {
		t.Fatalf("after a lane ended its turn, refusal %q; want the total's", why)
	}
	d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh, nil)
	if got := len(d.Store.AgentsIn(folder)); got != int(notArchived) {
		t.Fatalf("after a lane ended its turn: %d lanes, want %d", got, notArchived)
	}
}

func autopilotRows(t *testing.T, d *Daemon, folder string) []wire.AutopilotRow {
	t.Helper()
	m, err := d.autopilotFile.Read()
	if err != nil {
		t.Fatal(err)
	}
	return m[folder].Rows
}

// TestAutopilotStartRechecksLimit is the model's Race.cfg counterexample (#8112): the loop finds
// room, another starter's start_session takes the last place, and the loop's own start then
// must be refused, not go one over the limit.
func TestAutopilotStartRechecksLimit(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()
	gh.mu.Lock()
	gh.open = append(gh.open, planIssue(600, "open", "priority:high"))
	gh.mu.Unlock()

	if why := d.helperLimitRefusal(folder); why != "" {
		t.Fatalf("the folder starts with room, got %q", why)
	}
	// Another starter takes every place between the check and the start.
	notArchived := d.helperTotalIn(folder)
	d.queueMu.Lock()
	d.reservedHelpers = map[string]int{limitScope(folder): int(notArchived)}
	d.queueMu.Unlock()

	before := len(d.Store.AgentsIn(folder))
	item := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#600"}, Title: "Issue"}
	if _, _, err := d.autopilotStartLane(t.Context(), folder, item); err == nil {
		t.Fatal("the lane started over the limit")
	}
	if got := len(d.Store.AgentsIn(folder)); got != before {
		t.Fatalf("%d sessions, want %d", got, before)
	}
}
