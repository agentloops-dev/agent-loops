package agentsd

import (
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// autopilot/status says the room when Autopilot is on (#8278): places working and the limit,
// and capacity. Off says none.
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
	if r == nil || r.Working != 0 || r.MostWorking != int64(sessionadmission.DefaultLimits().Working) || r.MostOpenPRs != 0 || r.OpenPRs != nil ||
		r.Total == nil || *r.Total != 0 || r.MostTotal == nil || *r.MostTotal != d.helperTotalIn(dir) ||
		r.Capacity != wire.CapacityLevelOk || r.Places == nil || len(r.Places) != 0 {
		t.Fatalf("%+v", r)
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
	runs := append(make([]citimings.Run, 0, 6), run("a", 100, "failure", 1), run("b", 200, "timed_out", 1), run("b", 200, "failure", 2), run("c", 300, "success", 1))
	pr := run("d", 400, "failure", 1)
	pr.Event = "pull_request"
	other := run("e", 500, "failure", 1)
	other.Workflow = "other.yml"
	runs = append(runs, pr, other)
	if got := mainFailedRun(runs, "ci.yml"); got != "https://github.com/o/r/actions/runs/b/2" {
		t.Fatal(got)
	}
}
