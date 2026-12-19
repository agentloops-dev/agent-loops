package agentsd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// leadTargetIssue puts an open issue in the lineage, with labels, and children part of it.
func leadTargetIssue(t *testing.T, d *Daemon, n int, labels []string, children ...int) wire.LeadTarget {
	t.Helper()
	at := time.Now().UTC()
	ref := fmt.Sprintf("github:issue:acme/app#%d", n)
	st := d.lineage()
	must(t, st.PutSnapshot(lineage.Snapshot{Ref: ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen, Labels: labels, UpdatedAt: wire.DateOf(at)}))
	parent := wire.LineageNode{Kind: lineage.KindIssue, Ref: ref}
	for _, c := range children {
		child := wire.LineageNode{Kind: lineage.KindIssue, Ref: fmt.Sprintf("github:issue:acme/app#%d", c)}
		_, err := st.MergeSnapshot(lineage.Snapshot{Ref: child.Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen, UpdatedAt: wire.DateOf(at)},
			[]wire.LineageLinkRequest{{From: child, To: parent, Rel: lineage.RelPartOf, Source: "test"}}, at)
		must(t, err)
	}
	return wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: ref}
}

func addFolder(t *testing.T, c *conn, n int, dir string) string {
	t.Helper()
	c.call(t, n, "folders/add", map[string]any{"folder": store.FolderURL(dir)})
	return dir
}

func startLead(t *testing.T, d *Daemon, dir string, target wire.LeadTarget, request wire.UUID) wire.WorkStartLead {
	t.Helper()
	out, err := d.workStartLead(&wire.WorkStartLeadRequest{Target: target, Folder: store.FolderURL(dir), RequestId: request, RuntimeId: new("claude")}, nil)
	must(t, err)
	return out
}

func readLead(t *testing.T, d *Daemon, dir string, target wire.LeadTarget) *wire.WorkLead {
	t.Helper()
	out, err := d.workLead(wire.WorkLeadRequest{Target: target, Folder: store.FolderURL(dir)})
	must(t, err)
	return out.Lead
}

// An open issue can have a lead with no planning label, with sub-issues or none; a label change
// keeps the same lead, and the session holds its target (#8105).
func TestStartLeadOnAnIssueNeedsNoLabelOrPlan(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	// Issue 10 has sub-issues; issue 20 has none. Neither has a planning label.
	targets := map[int]wire.LeadTarget{10: leadTargetIssue(t, d, 10, nil, 11, 12), 20: leadTargetIssue(t, d, 20, nil)}
	for _, n := range []int{10, 20} {
		target := targets[n]
		out := startLead(t, d, dir, target, store.NewUUID())
		if out.Refusal != nil || out.Lead == nil || out.Started == nil || !*out.Started {
			t.Fatalf("%s: %+v", target.Ref, out)
		}
		a := d.Store.Agent(out.Lead.Session)
		if a == nil || a.LeadTarget == nil || *a.LeadTarget != target {
			t.Fatalf("%s: the session does not hold its target: %+v", target.Ref, a)
		}
		if out.Lead.State != wire.WorkLeadStateActive || out.Lead.Machine != d.Store.RootID {
			t.Fatalf("%s: %+v", target.Ref, out.Lead)
		}
		// A label on the issue, and one off the session, change nothing.
		leadTargetIssue(t, d, n, []string{"epic", "priority:high"})
		d.change(a.ID, func(a *wire.Agent) { a.Labels = nil })
		if got := readLead(t, d, dir, target); got == nil || got.Session != a.ID {
			t.Fatalf("%s: after the label changes: %+v", target.Ref, got)
		}
		again := startLead(t, d, dir, target, store.NewUUID())
		if again.Lead == nil || again.Lead.Session != a.ID || again.Started != nil {
			t.Fatalf("%s: a second start: %+v", target.Ref, again)
		}
	}
}

// A retry with the same request ID is the same session; a closed issue or a lane not there gets
// no lead.
func TestStartLeadRetryAndRefusals(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	target := leadTargetIssue(t, d, 30, nil)
	request := store.NewUUID()
	first := startLead(t, d, dir, target, request)
	retry := startLead(t, d, dir, target, request)
	if first.Lead == nil || retry.Lead == nil || retry.Lead.Session != first.Lead.Session {
		t.Fatalf("a retry: %+v, then %+v", first, retry)
	}

	closed := wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: "github:issue:acme/app#31"}
	must(t, d.lineage().PutSnapshot(lineage.Snapshot{Ref: closed.Ref, Type: lineage.KindIssue, State: lineage.SnapshotClosed, UpdatedAt: now()}))
	if out := startLead(t, d, dir, closed, store.NewUUID()); out.Refusal == nil || out.Refusal.Code != "closed" {
		t.Fatalf("a closed issue: %+v", out)
	}
	lane := wire.LeadTarget{Kind: leadtargets.KindLane, Ref: "github:lane:acme/app#gone"}
	if out := startLead(t, d, dir, lane, store.NewUUID()); out.Refusal == nil || out.Refusal.Code != "closed" {
		t.Fatalf("a lane not there: %+v", out)
	}
	wrong := wire.LeadTarget{Kind: leadtargets.KindLane, Ref: target.Ref}
	if out := startLead(t, d, dir, wrong, store.NewUUID()); out.Refusal == nil || out.Refusal.Code != "invalid" {
		t.Fatalf("an issue named as a lane: %+v", out)
	}
}

// Manual and lane-directed starts race, from two folders of one project: they get one session
// (#8105).
func TestStartLeadRaceAcrossTheProjectsFolders(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	mine := addFolder(t, c, 1, projectFolder(t, "p-agents"))
	clone := addFolder(t, c, 2, projectFolder(t, "p-agents"))
	other := addFolder(t, c, 3, projectFolder(t, "p-other"))
	target := leadTargetIssue(t, d, 40, nil)

	var wg sync.WaitGroup
	outs := make([]wire.WorkStartLead, 8)
	for n := range outs {
		dir := mine
		if n%2 == 1 {
			dir = clone
		}
		wg.Go(func() { outs[n] = startLead(t, d, dir, target, store.NewUUID()) })
	}
	wg.Wait()
	started := 0
	for n, out := range outs {
		if out.Lead == nil || out.Lead.Session != outs[0].Lead.Session {
			t.Fatalf("start %d: %+v, start 0: %+v", n, out, outs[0])
		}
		if out.Started != nil && *out.Started {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("%d starts made a lead, want 1", started)
	}
	if got := readLead(t, d, clone, target); got == nil || got.Session != outs[0].Lead.Session {
		t.Fatalf("the clone reads %+v", got)
	}
	// Another project is another scope: it has no lead of the target yet.
	if got := readLead(t, d, other, target); got != nil {
		t.Fatalf("another project reads %+v", got)
	}
}

// A pending reservation whose start was never made is let go from what the queue and the
// session store say, not by a timeout; one being made is kept.
func TestPendingLeadReservationIsRecovered(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	target := leadTargetIssue(t, d, 50, nil)
	scope := d.admissionScope(dir)
	t1 := leadtargets.Target{Kind: target.Kind, Ref: target.Ref}
	lost, inFlight := store.NewUUID(), store.NewUUID()
	// The first read brings the old leads in and cuts the scope over (#8108).
	if got := readLead(t, d, dir, target); got != nil {
		t.Fatalf("a lead before any start: %+v", got)
	}
	answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpReserve, Target: t1, Session: string(lost)})
	must(t, err)
	if !answer.Made {
		t.Fatalf("reserve: %+v", answer)
	}
	// The daemon stopped before the start: a new start finds no session and no queued start.
	out := startLead(t, d, dir, target, store.NewUUID())
	if out.Lead == nil || out.Lead.Session == lost || out.Started == nil {
		t.Fatalf("after a lost start: %+v", out)
	}

	second := leadTargetIssue(t, d, 51, nil)
	t2 := leadtargets.Target{Kind: second.Kind, Ref: second.Ref}
	_, err = d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpReserve, Target: t2, Session: string(inFlight)})
	must(t, err)
	d.leads.setStarting(inFlight, true)
	if got := startLead(t, d, dir, second, store.NewUUID()); got.Lead == nil || got.Lead.Session != inFlight || got.Started != nil {
		t.Fatalf("a start being made: %+v", got)
	}
}

// At the cap a new start is refused and the leads there stay.
func TestStartLeadAtTheCap(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	held := leadTargetIssue(t, d, 60, nil)
	first := startLead(t, d, dir, held, store.NewUUID())
	if first.Lead == nil {
		t.Fatalf("the first: %+v", first)
	}
	scope := d.admissionScope(dir)
	path := filepath.Join(d.leadTargetsDir(), scope.key+".json")
	var r leadtargets.Record
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, json.Unmarshal(data, &r))
	for n := len(r.Leads); n < leadtargets.MaxLeads; n++ {
		target := leadtargets.Target{Kind: leadtargets.KindIssue, Ref: fmt.Sprintf("github:issue:acme/other#%d", n)}
		r.Leads[target.Kind+" "+target.Ref] = leadtargets.Lead{Target: target, Session: string(store.NewUUID()), Machine: "elsewhere",
			State: leadtargets.Active, Version: 1, At: time.Now().UTC()}
	}
	data, err = json.Marshal(r)
	must(t, err)
	must(t, os.WriteFile(path, data, 0o600))

	if out := startLead(t, d, dir, leadTargetIssue(t, d, 61, nil), store.NewUUID()); out.Refusal == nil || out.Refusal.Code != "full" {
		t.Fatalf("over the cap: %+v", out)
	}
	if got := readLead(t, d, dir, held); got == nil || got.Session != first.Lead.Session {
		t.Fatalf("the lead there: %+v", got)
	}
	if again := startLead(t, d, dir, held, store.NewUUID()); again.Lead == nil || again.Lead.Session != first.Lead.Session {
		t.Fatalf("the lead there, started again: %+v", again)
	}
}
