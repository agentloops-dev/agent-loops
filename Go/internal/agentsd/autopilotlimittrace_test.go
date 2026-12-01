package agentsd

import (
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestAutopilotLaneLimitTrace records what Autopilot's lane runs do against the folder's
// helper limits (#8039, specs/5897-autopilot/model). Each run is one pass of the model's
// Wake, Choose, StartSession and Note actions. The test logs one "TLC row" for each run, and
// specs/5897-autopilot/model/validate-trace.sh replays the rows against the model.
//
// It records today's behaviour, which breaks the limit: a lane that Autopilot starts has no
// StartedByAgent, so helpersIn and runningHelpers do not count it, and the room never fills
// (the model's CountsOwnLanes = FALSE). The bug filed with the model fixes that; this test
// then fails, and the fix flips the assertions and sets CountsOwnLanes in Trace.cfg.
func TestAutopilotLaneLimitTrace(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()

	_, notArchived, _ := d.helperLimitsIn(folder)
	runs := int(notArchived) + 1
	gh.mu.Lock()
	for n := 0; n < runs; n++ {
		gh.open = append(gh.open, planIssue(500+n, "open", "priority:high"))
	}
	gh.mu.Unlock()

	for run := 1; run <= runs; run++ {
		d.autopilotLanes(t.Context(), folder, wire.AutopilotModeHigh)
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
		t.Log("TLC row [run |-> " + strconv.Itoa(run) + ", lanes |-> " + strconv.Itoa(len(lanes)) +
			", counted |-> " + strconv.Itoa(counted) + ", limit |-> " + strconv.FormatInt(notArchived, 10) + "]")
		if len(lanes) != run || counted != 0 || refused {
			t.Fatalf("run %d: %d lanes, %d counted, refused %t; want %d lanes, none counted, no refusal (the bug this records)",
				run, len(lanes), counted, refused, run)
		}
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
