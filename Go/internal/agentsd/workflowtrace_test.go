package agentsd

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The workflow traces of specs/008-agentic-workflows/model (#9310). Each drives the real
// daemon through one history of a held fire, an approval and Run Now, and logs the
// workflow's record after each step: the file's version as the daemon scanned it, the
// approved version, triggers on or off, its hours closed, whether it is labelled, the held
// fire, the queue, a run or a broadcast in progress, and whether that broadcast began with
// triggers off. validate-trace.sh replays the rows against WorkflowTrace.tla. The test calls
// each step itself (a tick, a scan, the off check), so no sleep orders them.

type workflowTrace struct {
	t        *testing.T
	scenario string
	// digests are the file's digests in the order the daemon scanned them: version 1, 2, ….
	digests []string
}

func (tr *workflowTrace) version(digest string) int {
	if i := slices.Index(tr.digests, digest); i >= 0 {
		return i + 1
	}
	tr.digests = append(tr.digests, digest)
	return len(tr.digests)
}

// record logs one row for workflow id in dir. It reads, and scans nothing.
func (tr *workflowTrace) record(d *Daemon, dir, id, op string) {
	tr.t.Helper()
	d.workflowMu.Lock()
	f := d.workflowFiles[dir][id]
	if f == nil {
		d.workflowMu.Unlock()
		tr.t.Fatalf("%s: no workflow %s", op, id)
	}
	version := tr.version(f.digest)
	approved := 0
	if st := d.stateLocked(approvalFolderOf(dir, f), id, false); st != nil && st.ApprovedDigest != nil {
		approved = tr.version(*st.ApprovedDigest)
	}
	held, queued := false, 0
	if st := d.stateLocked(dir, id, false); st != nil {
		held, queued = st.HeldFire != nil, len(st.QueuedFires)
	}
	enabled, labelled := !isOff(&f.wf), isLabelled(&f.wf)
	closed := !d.windowLocked(&f.wf).open(time.Now())
	running := d.runningLocked(dir, id)
	d.workflowMu.Unlock()
	offStart := false
	if d.broadcastFile != nil {
		at := nowFunc()
		d.broadcastMu.Lock()
		bs := d.broadcastsLocked()
		for k := range bs {
			if bs[k].Folder == dir && bs[k].WorkflowID == id {
				if b := bs[k]; b.active(at) {
					running, offStart = true, b.StartedWithTriggersOff
				}
			}
		}
		d.broadcastMu.Unlock()
	}
	tr.t.Log("TLC row " + tr.scenario + " [op |-> " + strconv.Quote(op) + ", version |-> " + strconv.Itoa(version) +
		", approved |-> " + strconv.Itoa(approved) + ", enabled |-> " + tlaBool(enabled) + ", closed |-> " + tlaBool(closed) +
		", labelled |-> " + tlaBool(labelled) + ", held |-> " + tlaBool(held) + ", queued |-> " + strconv.Itoa(queued) +
		", run |-> " + tlaBool(running) + ", offStart |-> " + tlaBool(offStart) + "]")
}

// TestWorkflowHeldApprovalTrace (#6035): the steps of TestAFireOutsideHoursIsHeld. An event
// outside the hours is held, Run now runs, the file changes so that the hours open, two ticks
// and a restart come before its approval, and the held fire runs once it is approved.
func TestWorkflowHeldApprovalTrace(t *testing.T) {
	fakeRuntimes(t)
	tr := &workflowTrace{t: t, scenario: "held"}
	root := t.TempDir()
	d, c := start(t, root)
	t.Cleanup(func() { d.Shutdown() })
	dir := folder(t, c, 1)
	url := store.FolderURL(dir)
	today := allWeekdays[time.Now().UTC().Weekday()]
	var others []string
	for _, x := range allWeekdays {
		if x != today {
			others = append(others, string(x))
		}
	}
	write := func(days string) {
		must(t, os.MkdirAll(workflowsFolder(dir), 0o755))                     //nolint:gosec // G301: the mode a workflow folder has
		must(t, os.WriteFile(filepath.Join(workflowsFolder(dir), "night.md"), //nolint:gosec // G306: the mode a workflow file has
			[]byte("---\non: server.online\nhours:\n  days: ["+days+"]\n  time-zone: UTC\n---\nLook.\n"), 0o644))
	}
	write(strings.Join(others, ", "))
	approveAll(t, c, url)

	e := d.raise(wire.EventDraft{Name: "server.online", At: now(), Scope: macScope(), Sentence: "ci came back.", Details: map[string]string{"server": "ci"}})
	waitFor(t, "the fire held", func() bool {
		got := d.event(e.Position)
		return got != nil && len(got.Consequences) == 1 && got.Consequences[0].Refused != nil && got.Consequences[0].Refused.Reason.OutsideHours != nil
	})
	tr.record(d, dir, "night", "held")

	var s wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 3, "workflows/run", map[string]any{"folder": url, "workflowID": "night"}), &s)
	if s.LastOutcome == nil || s.LastOutcome.Ran == nil {
		t.Fatalf("Run now: %+v", s)
	}
	tr.record(d, dir, "night", "runnow")
	c.call(t, 4, "agents/stop", map[string]any{"agentID": s.LastOutcome.Ran.AgentID})
	waitFor(t, "the run over", func() bool { return !d.runningOf(dir, "night") })
	tr.record(d, dir, "night", "end")

	// The hours open today, and the daemon scans the changed file: it awaits approval.
	write(string(today))
	d.workflowMu.Lock()
	d.scanLocked()
	d.workflowMu.Unlock()
	tr.record(d, dir, "night", "edit")
	// The first tick only notes its time; the second releases what is due. Each keeps the
	// fire held (#6035).
	for i := 1; i <= 2; i++ {
		d.workflowTickOnce(time.Now().Add(time.Duration(i) * time.Millisecond))
		tr.record(d, dir, "night", "tick")
	}

	// A restart before the approval keeps the held fire and the approval it waits for.
	d.Shutdown()
	d, c = start(t, root)
	d.workflowMu.Lock()
	d.scanLocked()
	d.workflowMu.Unlock()
	tr.record(d, dir, "night", "restart")

	approveAll(t, c, url)
	tr.record(d, dir, "night", "approve")
	waitFor(t, "the held fire ran", func() bool {
		d.workflowTickOnce(time.Now())
		return d.runningOf(dir, "night")
	})
	tr.record(d, dir, "night", "run")
	waitFor(t, "no run left", func() bool {
		d.workflowMu.Lock()
		var agent *wire.UUID
		if runs := d.recordsLocked().Runs; len(runs) > 0 {
			agent = runs[0].AgentID
		}
		n := len(d.workflowRecs.Runs)
		d.workflowMu.Unlock()
		if agent != nil {
			c.call(t, 5, "agents/stop", map[string]any{"agentID": *agent})
		}
		return n == 0
	})
}

// TestWorkflowRunNowOffTrace (#7884, #7896): the steps of TestRunNowWithTriggersOff. Run Now
// on the Pause workflow with its triggers off starts a broadcast, the off check leaves it,
// Turn On keeps it, and Turn Off ends it.
func TestWorkflowRunNowOffTrace(t *testing.T) {
	fakeRuntimes(t)
	tr := &workflowTrace{t: t, scenario: "pause"}
	d, c, dir, _ := diskSetUp(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	url := store.FolderURL(dir)
	writeLabelledWorkflow(t, dir, "pause", "---\nname: Pause\non: manual\nenabled: false\nagent: labelled\nto:\n  runtime: claude\n"+
		"deliver: steer\nend-message: Carry on.\n---\nPause work.\n")
	approveAll(t, c, url)

	params := map[string]any{"folder": url, "workflowID": "pause"}
	var summary wire.WorkflowSummary
	mustUnmarshal(t, c.call(t, 3, "workflows/run", params), &summary)
	if summary.IsEnabled || len(summary.Broadcasts) != 1 {
		t.Fatalf("Run Now with triggers off: %+v", summary)
	}
	tr.record(d, dir, "pause", "runnow")
	d.endBroadcastsOfStoppedWorkflows()
	tr.record(d, dir, "pause", "offcheck")
	params["enabled"] = true
	mustUnmarshal(t, c.call(t, 4, "workflows/enable", params), &summary)
	tr.record(d, dir, "pause", "turnon")
	params["enabled"] = false
	mustUnmarshal(t, c.call(t, 5, "workflows/enable", params), &summary)
	tr.record(d, dir, "pause", "turnoff")
	if len(summary.Broadcasts) != 0 {
		t.Fatalf("Turn Off left %+v", summary.Broadcasts)
	}
}
