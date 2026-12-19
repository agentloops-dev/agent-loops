package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// legacyLead saves an old lead session: labelled lead, working on the target's issue, in state.
func legacyLead(t *testing.T, d *Daemon, dir string, target wire.LeadTarget, state wire.AgentState, created wire.Date) wire.UUID {
	t.Helper()
	item := wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: target.Ref}}
	refs := forgeWorkRefs(&item)
	if len(refs) != 1 {
		t.Fatalf("%s: work refs %+v", target.Ref, refs)
	}
	id := store.NewUUID()
	var ended *wire.EndedReason
	if state == wire.AgentStateFinished {
		ended = reason(wire.EndedReasonEndTurn)
	}
	must(t, d.Store.Save(wire.Agent{ID: id, RuntimeID: "claude", Cwd: store.FolderURL(dir), State: state,
		CreatedAt: created, LastActivityAt: created, EndedReason: ended,
		Labels:  []wire.SessionLabel{{Value: "lead", Owner: wire.SessionLabelOwnerPerson, AddedAt: created}},
		WorksOn: []wire.SessionWorkRef{{Ref: refs[0], Owner: wire.SessionLabelOwnerPerson, AddedAt: created}}}))
	return id
}

func leadRecord(t *testing.T, d *Daemon, dir string) leadtargets.Record {
	t.Helper()
	var r leadtargets.Record
	data, err := os.ReadFile(filepath.Join(d.leadTargetsDir(), d.admissionScope(dir).key+".json"))
	must(t, err)
	must(t, json.Unmarshal(data, &r))
	return r
}

func nextRow(target wire.LeadTarget) wire.ForgeNextRow {
	return wire.ForgeNextRow{Item: wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: target.Ref}}, Place: 1}
}

// A running, a queued and a waiting old lead come in with their session IDs: Work (work/lead)
// and Autopilot find the same sessions, the sessions hold their targets, and a second run
// changes nothing (#8108).
func TestLegacyLeadsImportAndWorkAndAutopilotAgree(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	at := now()
	states := map[int]wire.AgentState{70: wire.AgentStateRunning, 71: wire.AgentStateQueued, 72: wire.AgentStateWaitingOnUser}
	want := map[int]wire.UUID{}
	targets := map[int]wire.LeadTarget{}
	rows := make([]wire.ForgeNextRow, 0, len(states))
	for n, state := range states {
		targets[n] = leadTargetIssue(t, d, n, []string{"epic"})
		want[n] = legacyLead(t, d, dir, targets[n], state, at)
		rows = append(rows, nextRow(targets[n]))
	}

	for n, target := range targets {
		got, err := d.workLead(wire.WorkLeadRequest{Target: target, Folder: store.FolderURL(dir)})
		must(t, err)
		if got.Lead == nil || got.Lead.Session != want[n] || got.Cutover == nil || !*got.Cutover {
			t.Fatalf("%s: work/lead %+v, want %s", target.Ref, got, want[n])
		}
		if a := d.Store.Agent(want[n]); a.LeadTarget == nil || *a.LeadTarget != target {
			t.Fatalf("%s: the session does not hold its target: %+v", target.Ref, a.LeadTarget)
		}
	}
	if rev := leadRecord(t, d, dir).Revision; rev != 2 {
		t.Fatalf("import and cutover made %d writes, want 2", rev)
	}
	wantState := map[int]wire.WorkLeadState{70: wire.WorkLeadStateActive, 71: wire.WorkLeadStateQueued, 72: wire.WorkLeadStateActive}
	for n, target := range targets {
		if got := readLead(t, d, dir, target); got.State != wantState[n] {
			t.Fatalf("%s: state %s, want %s", target.Ref, got.State, wantState[n])
		}
	}

	// Autopilot reads the same leads, and the old scheduler's work comes in enrolled.
	byRef, cut, err := d.autopilotTargets(dir, rows)
	must(t, err)
	if !cut {
		t.Fatal("Autopilot does not see the cutover")
	}
	for n, target := range targets {
		rec := byRef[target.Ref]
		if rec.Session != string(want[n]) || !rec.Autopilot {
			t.Fatalf("%s: Autopilot reads %+v, want %s", target.Ref, rec, want[n])
		}
		e := d.autopilotTargetEpicOf(dir, nextRow(target), rec, nil, nil, now())
		if !e.led || e.lead == nil || e.lead.Session != want[n] {
			t.Fatalf("%s: Autopilot's epic %+v", target.Ref, e)
		}
	}

	scope := d.admissionScope(dir)
	before := leadRecord(t, d, dir).Revision
	if before != 4 {
		t.Fatalf("import, cutover, enrollment and scheduling made %d writes, want 4", before)
	}
	d.leads.mu.Lock()
	cutAgain := d.importLegacyLeads(scope)
	d.leads.mu.Unlock()
	if _, _, err := d.autopilotTargets(dir, rows); err != nil {
		t.Fatal(err)
	}
	if after := leadRecord(t, d, dir).Revision; !cutAgain || after != before {
		t.Fatalf("a second run changed the record: revision %d, then %d", before, after)
	}
}

// Two old leads that claim one issue: both sessions stay, every start of the issue (work/start-
// lead, an old Start lead, Autopilot) is deferred and makes no session, until a person confirms
// one; then the confirmed one is the lead (#8108).
func TestAnAmbiguousClaimDefersStartsUntilConfirmed(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	target := leadTargetIssue(t, d, 80, []string{"epic"})
	at := now()
	first := legacyLead(t, d, dir, target, wire.AgentStateFinished, at-60)
	second := legacyLead(t, d, dir, target, wire.AgentStateRunning, at)
	sessions := len(d.Store.Agents())

	got, err := d.workLead(wire.WorkLeadRequest{Target: target, Folder: store.FolderURL(dir)})
	must(t, err)
	if got.Lead == nil || got.Lead.Session != first || len(got.Conflicts) != 1 || got.Conflicts[0].Session != second {
		t.Fatalf("two claims: %+v", got)
	}
	if out := startLead(t, d, dir, target, store.NewUUID()); out.Refusal == nil || out.Refusal.Code != "conflict" {
		t.Fatalf("work/start-lead while two claim it: %+v", out)
	}
	old := leadStartOf(&wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: target.Ref}, Title: "Epic"})
	r := helperRequest("claude", dir, old.Prompt, "", nil, nil, old.Labels)
	r.WorksOn = old.WorksOn
	if _, err := d.start(&r); err == nil {
		t.Fatal("an old Start lead while two claim it started a session")
	}
	if _, started, err := d.autopilotStartTarget(dir, &wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: target.Ref}}, ""); err == nil || started {
		t.Fatalf("Autopilot started a lead while two claim it: %v", err)
	}
	if n := len(d.Store.Agents()); n != sessions {
		t.Fatalf("%d sessions, then %d: a deferred start made one", sessions, n)
	}
	if a, b := d.Store.Agent(first), d.Store.Agent(second); a == nil || b == nil || b.State != wire.AgentStateRunning {
		t.Fatal("a claim's session was changed")
	}

	confirmed, err := d.workConfirmLead(wire.WorkConfirmLeadRequest{Target: target, Folder: store.FolderURL(dir), Session: second})
	must(t, err)
	if confirmed.Lead == nil || confirmed.Lead.Session != second || len(confirmed.Conflicts) != 0 {
		t.Fatalf("confirmed: %+v", confirmed)
	}
	if a := d.Store.Agent(first); a.LeadTarget != nil {
		t.Fatalf("the session not confirmed still holds the target: %+v", a.LeadTarget)
	}
	if a := d.Store.Agent(second); a.LeadTarget == nil || *a.LeadTarget != target {
		t.Fatalf("the confirmed session does not hold the target: %+v", a.LeadTarget)
	}
	id, err := d.start(&r)
	must(t, err)
	if id != second {
		t.Fatalf("an old Start lead after the confirm got %s, want the lead %s", id, second)
	}
	if n := len(d.Store.Agents()); n != sessions {
		t.Fatalf("%d sessions, then %d: the old start made one", sessions, n)
	}
}

// Autopilot's start and a manual start race for one issue: they get the same session (#8108).
func TestAutopilotAndManualStartsRaceToOneLead(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	target := leadTargetIssue(t, d, 90, []string{"epic"})
	epic := wire.ForgeItem{Node: wire.LineageNode{Kind: lineage.KindIssue, Ref: target.Ref}, Title: "Epic"}
	var wg sync.WaitGroup
	var manual wire.WorkStartLead
	var auto wire.UUID
	var autoErr error
	wg.Go(func() { manual = startLead(t, d, dir, target, store.NewUUID()) })
	wg.Go(func() { auto, _, autoErr = d.autopilotStartTarget(dir, &epic, "") })
	wg.Wait()
	must(t, autoErr)
	if manual.Lead == nil || manual.Lead.Session != auto {
		t.Fatalf("manual %+v, Autopilot %s", manual, auto)
	}
	leads := 0
	for _, a := range d.Store.Agents() {
		if a.LeadTarget != nil && *a.LeadTarget == target {
			leads++
		}
	}
	if leads != 1 {
		t.Fatalf("%d sessions lead %s, want 1", leads, target.Ref)
	}
}

// The person's Autopilot choice is on the issue, not its labels: a label change neither enrolls
// nor removes it (#8108).
func TestIssueLeadAutopilotIsAChoiceNotALabel(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	target := leadTargetIssue(t, d, 95, nil)
	set := func(on bool) wire.WorkLeadAnswer {
		out, err := d.workSetIssueLeadAutopilot(wire.WorkSetIssueLeadAutopilotRequest{Target: target, Folder: store.FolderURL(dir), Autopilot: on})
		must(t, err)
		return out
	}
	if out := set(true); out.Autopilot == nil || !*out.Autopilot || out.Lead != nil {
		t.Fatalf("on: %+v", out)
	}
	leadTargetIssue(t, d, 95, []string{"epic"})
	byRef, _, err := d.autopilotTargets(dir, nil)
	must(t, err)
	if !byRef[target.Ref].Autopilot {
		t.Fatal("a label change took the choice off")
	}
	if out := set(false); out.Autopilot != nil {
		t.Fatalf("off: %+v", out)
	}
	// The import of the old scheduler's work ran with the first read: an epic label now
	// enrolls nothing.
	byRef, _, err = d.autopilotTargets(dir, []wire.ForgeNextRow{nextRow(target)})
	must(t, err)
	if byRef[target.Ref].Autopilot {
		t.Fatal("an epic label enrolled the issue after the cutover")
	}
	lane := wire.LeadTarget{Kind: leadtargets.KindLane, Ref: "github:lane:acme/app#x"}
	if _, err := d.workSetIssueLeadAutopilot(wire.WorkSetIssueLeadAutopilotRequest{Target: lane, Folder: store.FolderURL(dir), Autopilot: true}); err == nil {
		t.Fatal("a lane was enrolled")
	}
}
