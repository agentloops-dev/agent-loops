package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// holdMachine puts this machine near capacity, so a helper's start waits (#4580); a
// person's never does (#8341). The session limits never make a start wait (#8542).
func holdMachine(t *testing.T, d *Daemon, set func(capacitySample)) {
	t.Helper()
	set(capacitySample{load1: 2.4})
	d.checkCapacity(context.Background())
}

// freeMachine brings this machine back to ok, and has the pending starts try again.
func freeMachine(t *testing.T, d *Daemon, set func(capacitySample)) {
	t.Helper()
	set(capacitySample{load1: 0.4})
	d.checkCapacity(context.Background())
	d.checkCapacity(context.Background())
	d.syncAdmission()
}

// queueHelperStart has the session parent start a helper with start_session, and gives its
// ID. A helper's start waits while the machine is held; a person's never does (#8341).
func queueHelperStart(t *testing.T, d *Daemon, parent wire.UUID, prompt string) wire.UUID {
	t.Helper()
	m := appClient(t, d, parent)
	m.post("initialize", map[string]any{}, 1)
	text := m.mustTool(t, 2, "start_session", map[string]any{"prompt": prompt})
	if !strings.HasPrefix(text, "Queued a start (id ") {
		t.Fatal(text)
	}
	return helperID(text)
}

// A session that a person starts always starts, also at the project's total (#8341,
// #8542). A helper's start at the total is refused, never queued, and the refusal names
// the limit and the count. The person's places count.
func TestAPersonsStartStartsAtCapacity(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 1},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	m := appClient(t, d, first)
	m.post("initialize", map[string]any{}, 1)
	text, isErr, err := m.tryTool(3, "start_session", map[string]any{"prompt": "answer"})
	if err != nil || !isErr || !strings.Contains(text, "has 1 sessions that are not archived, and its limit is 1 (helpers.mostNotArchived)") {
		t.Fatalf("a helper's start at the total must be refused, with the limit and the count: %s, %v", text, err)
	}
	if len(d.admissionPendingStarts()) != 0 {
		t.Fatal("a refused start must not wait")
	}

	person := startAgent(t, c, 4, dir, "wait for me")
	waitFor(t, "the person's session running", func() bool {
		a := d.Store.Agent(person)
		return a != nil && a.State == wire.AgentStateRunning
	})
	if d.findAdmissionStart(person) != nil {
		t.Fatal("a person's start must not be left pending")
	}
	d.admission.mu.Lock()
	confirm, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	d.admission.mu.Unlock()
	must(t, err)
	if confirm.Total != 2 || confirm.Working != 2 || len(confirm.Starts) != 0 || confirm.Claims[string(person)].Working == "" {
		t.Fatalf("the person's places must count, past the limit: %#v", confirm)
	}
	if text, isErr, err := m.tryTool(5, "start_session", map[string]any{"prompt": "answer"}); err != nil || !isErr {
		t.Fatalf("a helper's start must still be refused after the person's: %s, %v", text, err)
	}
}

func TestProjectAdmissionWakesPendingStartAndKeepsItsID(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 2},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	second := queueHelperStart(t, d, first, "answer")
	if d.Store.Agent(second) != nil || d.findAdmissionStart(second) == nil {
		t.Fatal("the pending start must have an ID and no live session")
	}
	if err := d.startNow(second); err == nil || !strings.Contains(err.Error(), "Waiting for machine capacity.") {
		t.Fatalf("Start now bypassed the machine's hold: %v", err)
	}
	c.call(t, 5, "agents/stop", map[string]any{"agentID": first})
	freeMachine(t, d, set)
	waitFor(t, "the pending start with the same ID", func() bool {
		a := d.Store.Agent(second)
		return a != nil && a.State == wire.AgentStateFinished
	})
	d.admission.mu.Lock()
	confirm, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	d.admission.mu.Unlock()
	must(t, err)
	if confirm.Total != 2 || confirm.Limits.Total != 2 {
		t.Fatalf("the stopped session must keep its total place: %#v", confirm)
	}
}

// A client follows a start that waits for a place: its transcript is an empty page, not
// "no agent", and once it runs with the same ID the same read gives its entries (#8342).
func TestAQueuedStartHasAnEmptyTranscriptUntilItRuns(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 2},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	second := queueHelperStart(t, d, first, "answer")
	if d.Store.Agent(second) != nil || d.findAdmissionStart(second) == nil {
		t.Fatal("the second start must wait for a place")
	}
	read := func(id int) wire.TranscriptPage {
		var page wire.TranscriptPage
		must(t, json.Unmarshal(c.call(t, id, "agents/transcript", map[string]any{"agentID": second, "limit": 50}), &page))
		return page
	}
	if page := read(5); page.Total != 0 || page.FirstIndex != 0 || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatalf("a queued start's transcript is an empty page: %+v", page)
	}
	c.call(t, 6, "agents/stop", map[string]any{"agentID": first})
	freeMachine(t, d, set)
	waitFor(t, "the admitted start's turn", func() bool {
		a := d.Store.Agent(second)
		return a != nil && a.State == wire.AgentStateFinished
	})
	if page := read(7); page.Total == 0 || len(page.Entries) == 0 {
		t.Fatalf("the admitted start's transcript has its entries: %+v", page)
	}
	if e := c.callError(t, 8, "agents/transcript", map[string]any{"agentID": "00000000-0000-0000-0000-00000000DEAD", "limit": 50}); e == nil || e.Code != CodeNoSuchAgent {
		t.Fatalf("an unknown ID is still no agent: %+v", e)
	}
}

// A person opens a start that waits for a place: the calls a chat opens with answer it as
// a queued session (no turns, its prompt queued, why it waits), not "no agent", and its
// queued prompt's Cancel takes it off the queue for good (#8343).
func TestOpeningAQueuedStartShowsItQueued(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 2},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	second := queueHelperStart(t, d, first, "answer the question")
	if d.Store.Agent(second) != nil || d.findAdmissionStart(second) == nil {
		t.Fatal("the second start must wait for a place")
	}
	var turns wire.TurnsPage
	must(t, json.Unmarshal(c.call(t, 4, "agents/turns", map[string]any{"agentID": second, "limit": 3}), &turns))
	if turns.Turns == nil || len(turns.Turns) != 0 || turns.OpenStart != 0 {
		t.Fatalf("a queued start has no turns yet: %+v", turns)
	}
	var listed []wire.Agent
	must(t, json.Unmarshal(c.call(t, 5, "agents/list", map[string]any{"agentID": second}), &listed))
	if len(listed) != 1 || listed[0].State != wire.AgentStateQueued {
		t.Fatalf("the open chat's record is the queued start: %+v", listed)
	}
	row := listed[0]
	if len(row.QueuedPrompts) != 1 || row.QueuedPrompts[0].Text != "answer the question" || row.QueuedPrompts[0].ID != second {
		t.Fatalf("its prompt is its one queued prompt, by the start's ID: %+v", row.QueuedPrompts)
	}
	if row.CapacityWait == nil || *row.CapacityWait != sessionadmission.ErrMachine.Error() {
		t.Fatalf("it says why it waits: %v", row.CapacityWait)
	}
	c.call(t, 6, "agents/unqueue", map[string]any{"agentID": second, "promptID": second})
	if d.findAdmissionStart(second) != nil {
		t.Fatal("Cancel on its prompt cancels the pending start")
	}
	c.call(t, 7, "agents/stop", map[string]any{"agentID": first})
	waitFor(t, "the first session to stop", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State != wire.AgentStateRunning
	})
	freeMachine(t, d, set)
	if d.Store.Agent(second) != nil {
		t.Fatal("a cancelled start never runs")
	}
	if e := c.callError(t, 8, "agents/turns", map[string]any{"agentID": second, "limit": 3}); e == nil || e.Code != CodeNoSuchAgent {
		t.Fatalf("a cancelled start is no agent: %+v", e)
	}
}

// Archive, Stop and Delete on a start that waits for a place cancel it, from a person's
// client and from the agent that started it (stop_session, archive_session): its row goes,
// and it never runs (#8344). A cancel the control plane cannot answer is kept, and the
// ledger is told on the next pass.
func TestArchivingAQueuedStartCancelsIt(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 8},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	queued := map[string]wire.UUID{}
	for _, name := range []string{"archive", "stop", "delete", "stop_session", "archive_session", "offline"} {
		queued[name] = queueHelperStart(t, d, first, "queued to "+name)
		if d.findAdmissionStart(queued[name]) == nil {
			t.Fatalf("%s: the start must wait for a place", name)
		}
	}
	listed := func() map[wire.UUID]bool {
		var rows []wire.Agent
		must(t, json.Unmarshal(c.call(t, 4, "agents/list", map[string]any{}), &rows))
		ids := map[wire.UUID]bool{}
		for _, row := range rows {
			ids[row.ID] = true
		}
		return ids
	}
	gone := func(name string) {
		t.Helper()
		if d.findAdmissionStart(queued[name]) != nil || listed()[queued[name]] {
			t.Fatalf("%s: the queued start is still there", name)
		}
	}
	// A client holds every row at this point and does not hear the live agent/removed (its
	// window closed, asleep): its next catch-up from the point names each start that went,
	// so the Queued row does not stay for ever (#9007).
	held := d.catchUp(wire.CatchUpRequest{}).AgentChanges
	point := wire.ListRevision{Epoch: held.Epoch, Revision: held.Revision}
	toldGone := func(name string) {
		t.Helper()
		back := d.catchUp(wire.CatchUpRequest{Agents: &wire.ListRequest{Lean: true, ChangedSince: &point}}).AgentChanges
		if back.All || !slices.Contains(back.Removed, queued[name]) {
			t.Fatalf("%s: the catch-up from before the cancel does not name the start: %+v", name, back)
		}
	}
	c.call(t, 5, "agents/archive", map[string]any{"agentID": queued["archive"]})
	gone("archive")
	toldGone("archive")
	c.call(t, 6, "agents/stop", map[string]any{"agentID": queued["stop"]})
	gone("stop")
	toldGone("stop")
	c.call(t, 7, "agents/delete", map[string]any{"agentID": queued["delete"]})
	gone("delete")
	toldGone("delete")

	m := appClient(t, d, first)
	m.post("initialize", map[string]any{}, 1)
	for i, name := range []string{"stop_session", "archive_session"} {
		text := m.mustTool(t, 10+i, name, map[string]any{"id": string(queued[name]), "reason": "not needed"})
		if !strings.HasPrefix(text, "Cancelled the start of ") {
			t.Fatalf("%s: %s", name, text)
		}
		gone(name)
		toldGone(name)
	}

	// The control plane does not answer: the start goes here at once, and the ledger hears
	// of it on the next pass.
	offline := queued["offline"]
	scope := d.admissionScope(dir)
	d.admission.mu.Lock()
	err = d.keepAdmissionCancel(offline)
	d.admission.mu.Unlock()
	must(t, err)
	gone("offline")
	answer, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Snapshot})
	must(t, err)
	if _, ok := answer.Starts[string(offline)]; !ok {
		t.Fatal("the ledger has not been told yet")
	}
	d.syncAdmission()
	answer, err = d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Snapshot})
	must(t, err)
	if _, ok := answer.Starts[string(offline)]; ok {
		t.Fatal("the next pass tells the ledger of the cancel")
	}
	if _, err := os.Stat(d.admissionCancelPath(offline)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the kept cancel is forgotten once the ledger has it: %v", err)
	}

	c.call(t, 20, "agents/stop", map[string]any{"agentID": first})
	waitFor(t, "the first session to stop", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State != wire.AgentStateRunning
	})
	freeMachine(t, d, set)
	for name, id := range queued {
		if d.Store.Agent(id) != nil {
			t.Fatalf("%s: a cancelled start never runs", name)
		}
	}
}

// A parent waits on the child it queued: the start's session ID is accepted before the
// session has a record, the wait stays open over a restart's check, and it closes when
// the admitted child ends, or when the start is cancelled (#8080).
func TestAWaitOnAQueuedStartWakesWhenItEnds(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 6},
	}})
	title := func(s string) *string { return &s }
	lead := seeded(t, d, dir, func(a *wire.Agent) { a.Title = title("Lead") })
	other := seeded(t, d, dir, func(a *wire.Agent) { a.Title = title("Other") })
	elsewhere := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.Title = title("Elsewhere") })
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	text := m.mustTool(t, 4, "start_session", map[string]any{"prompt": "answer"})
	if !strings.HasPrefix(text, "Queued a start (id ") {
		t.Fatal(text)
	}
	child := helperID(text)
	if d.Store.Agent(child) != nil || d.findAdmissionStart(child) == nil {
		t.Fatal("the child must be a pending start")
	}

	// Another folder's session cannot wait on it.
	e := appClient(t, d, elsewhere.ID)
	e.post("initialize", map[string]any{}, 1)
	if text, isErr := e.tool(2, "wait_for_event", map[string]any{"events": []string{"agent.ended"}, "where": map[string]any{"agent": []string{string(child)}}, "until_minutes": 30}); !isErr ||
		!strings.Contains(text, "is in another folder") {
		t.Fatal(text)
	}

	// The parent can, by the ID in any case.
	text = m.mustTool(t, 5, "wait_for_event", map[string]any{"events": []string{"agent.ended"}, "where": map[string]any{"agent": []string{strings.ToLower(string(child))}}, "until_minutes": 30})
	if !strings.Contains(text, "Recorded.") {
		t.Fatal(text)
	}
	waits := func(id wire.UUID) []wire.Wait {
		a := d.Store.Agent(id)
		if a == nil || a.Report == nil || a.Report.Block == nil {
			return nil
		}
		return a.Report.Block.Waits
	}
	if w := waits(lead.ID); len(w) != 1 || w[0].AgentID != child || w[0].Ending != nil {
		t.Fatalf("%+v", w)
	}
	// A restart's check does not take a queued start for one that has gone.
	d.closeWaitsEndedWhileDown(lead.ID, waits(lead.ID))
	if w := waits(lead.ID); len(w) != 1 || w[0].Ending != nil {
		t.Fatalf("a queued start closed the wait: %+v", w)
	}

	// A completed wait is recorded in the block until the next turn replaces it.
	resumeMentions := func(id, target wire.UUID, outcome string) bool {
		words := "(id " + string(target) + "): " + outcome
		said := userMessages(d, id)
		if a := d.Store.Agent(id); a != nil {
			for _, p := range a.QueuedPrompts {
				said = append(said, p.Text)
			}
		}
		for _, u := range said {
			if strings.HasPrefix(u, "The wait you reported has cleared") && strings.Contains(u, words) {
				return true
			}
		}
		return false
	}

	// A cancelled start ends the wait on it.
	text = m.mustTool(t, 6, "start_session", map[string]any{"prompt": "answer"})
	cancelled := helperID(text)
	o := appClient(t, d, other.ID)
	o.post("initialize", map[string]any{}, 1)
	o.mustTool(t, 2, "wait_for_event", map[string]any{"events": []string{"agent.ended"}, "where": map[string]any{"agent": []string{string(cancelled)}}, "until_minutes": 30})
	must(t, d.cancelAdmissionStart(cancelled, dir))
	waitFor(t, "the cancelled start's wait to close", func() bool {
		w := waits(other.ID)
		return len(w) == 1 && w[0].AgentID == cancelled && w[0].Ending != nil && w[0].Ending.How.Gone != nil ||
			resumeMentions(other.ID, cancelled, "gone")
	})

	// Once a place is free the child runs with the same ID, and its end closes the wait.
	// The closed wait resumes the lead, and the lead's next turn puts a new report in
	// place of the block (#8121): after that, its resume prompt says how the child ended.
	c.call(t, 7, "agents/stop", map[string]any{"agentID": first})
	freeMachine(t, d, set)
	waitFor(t, "the admitted child's end to close the wait", func() bool {
		w := waits(lead.ID)
		return len(w) == 1 && w[0].AgentID == child && w[0].Ending != nil && w[0].Ending.How.Finished != nil ||
			resumeMentions(lead.ID, child, "finished")
	})
}

// list_sessions with started_by me gives the project's working and total use against
// the project's limits, not the helper limits, and lists the caller's pending start
// with why it waits (#8082). A folder with no admission keeps the helper limits.
func TestListSessionsShowsProjectPlacesAndPendingStarts(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	title := func(s string) *string { return &s }
	lead := seeded(t, d, dir, func(a *wire.Agent) { a.Title = title("Lead") })
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	if text := m.mustTool(t, 2, "list_sessions", map[string]any{"started_by": "me"}); !strings.Contains(text, "0 running, 1 of 5 not archived") {
		t.Fatalf("with no admission the helper limits stay: %s", text)
	}

	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	// The person sets the project's own limits once it is active; the helper limits stay 3 and 5.
	_, err = d.configureAdmission(dir, sessionadmission.Limits{Working: 1, Total: 3, Pending: 2})
	must(t, err)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	holdMachine(t, d, set)
	text := m.mustTool(t, 4, "start_session", map[string]any{"prompt": "answer the pending question"})
	if !strings.HasPrefix(text, "Queued a start (id ") || !strings.Contains(text, "waiting for machine capacity") ||
		!strings.Contains(text, "1 working, ") || !strings.Contains(text, " of 3 total") {
		t.Fatal(text)
	}
	child := helperID(text)

	text = m.mustTool(t, 5, "list_sessions", map[string]any{"started_by": "me"})
	if strings.Contains(text, " running") || strings.Contains(text, "not archived") {
		t.Fatalf("the helper limits must not show under project admission: %s", text)
	}
	if !strings.Contains(text, "1 working") || !strings.Contains(text, " of 3 total") || !strings.Contains(text, "1 pending start") {
		t.Fatalf("the project's places are missing: %s", text)
	}
	if !strings.Contains(text, "- "+string(child)+": ") || !strings.Contains(text, "pending start, waiting for machine capacity") {
		t.Fatalf("the pending start is missing: %s", text)
	}
	if strings.Contains(text, "You have not started any sessions") {
		t.Fatal(text)
	}
	c.call(t, 6, "agents/stop", map[string]any{"agentID": first})
}

// Nothing limits how many sessions work at once (#8542). Even with the retired policy key, a
// helper's start below the total starts at once while its parent works.
func TestAHelperStartsWhileItsParentWorks(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostRunning": 1, "mostNotArchived": 3},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	parent := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the parent's working turn", func() bool {
		a := d.Store.Agent(parent)
		return a != nil && a.State == wire.AgentStateRunning
	})
	m := appClient(t, d, parent)
	m.post("initialize", map[string]any{}, 1)
	text := m.mustTool(t, 3, "start_session", map[string]any{"prompt": "wait for me"})
	if !strings.HasPrefix(text, "Started ") {
		t.Fatal(text)
	}
	child := helperID(text)
	waitFor(t, "the child's turn while the parent works", func() bool {
		a := d.Store.Agent(child)
		return a != nil && a.State == wire.AgentStateRunning
	})
	if a := d.Store.Agent(parent); a.CapacityWait != nil {
		t.Fatalf("the parent must not wait for a working place: %s", *a.CapacityWait)
	}
	c.call(t, 5, "agents/stop", map[string]any{"agentID": child})
	c.call(t, 6, "agents/stop", map[string]any{"agentID": parent})
}

// A control link that drops during a start is a wait, not a failure (#8224). A refusal
// from the control plane is still a failure.
func TestAdmissionCallTellsALostLinkFromARefusal(t *testing.T) {
	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	scope := admissionScope{key: "k", project: "p", remote: true}
	request := sessionadmission.Request{Operation: sessionadmission.Snapshot}
	if _, err := d.admissionCall(scope, request); !sessionadmission.LinkLost(err) {
		t.Fatalf("no link must be a wait: %v", err)
	}
	d.SetControlAsk(func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("the control plane did not answer")
	})
	if _, err := d.admissionCall(scope, request); !sessionadmission.LinkLost(err) {
		t.Fatalf("a dropped link must be a wait: %v", err)
	}
	d.SetControlAsk(func(context.Context, string, any) (json.RawMessage, error) {
		return nil, &controllink.AskError{Message: "not allowed"}
	})
	if _, err := d.admissionCall(scope, request); !errors.Is(err, sessionadmission.ErrUnavailable) {
		t.Fatalf("a refusal must stay a failure: %v", err)
	}
	if !pendingStartWait(sessionadmission.ErrNotConnected) {
		t.Fatal("a start that finds the link lost must wait as a pending start")
	}
}
