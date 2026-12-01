package agentsd

import (
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestAutopilotLaneLimitTrace records what Autopilot's lane runs do against the folder's
// helper limits (#8039, specs/5897-autopilot/model). Each run is one pass of the model's
// Wake, Choose, StartSession and Note actions. The test logs one "TLC row" for each run, and
// specs/5897-autopilot/model/validate-trace.sh replays the rows against the model.
//
// A lane that Autopilot starts counts against the limits (#8110, the model's CountsOwnLanes
// = TRUE): with the default running limit of 3, the fourth run starts nothing.
func TestAutopilotLaneLimitTrace(t *testing.T) {
	flaky.UnderLoad(t, "#8181")
	t.Parallel()

	fakeRuntimes(t)
	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	d.SettingsDir = t.TempDir()

	running, notArchived, _ := d.helperLimitsIn(folder)
	notArchived = min(running, notArchived) // the loop stops at the first limit that is full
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
}

func autopilotRows(t *testing.T, d *Daemon, folder string) []wire.AutopilotRow {
	t.Helper()
	m, err := d.autopilotFile.Read()
	if err != nil {
		t.Fatal(err)
	}
	return m[folder].Rows
}
