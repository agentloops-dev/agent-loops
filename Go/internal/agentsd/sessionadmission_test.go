package agentsd

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectAdmissionWakesPendingStartAndKeepsItsID(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostRunning": 1, "mostNotArchived": 2, "mostQueued": 1},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	first := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(first)
		return a != nil && a.State == wire.AgentStateRunning
	})
	second := startAgent(t, c, 4, dir, "answer")
	if d.Store.Agent(second) != nil || d.findAdmissionStart(second) == nil {
		t.Fatal("the pending start must have an ID and no live session")
	}
	if err := d.startNow(second); !errors.Is(err, sessionadmission.ErrWorking) {
		t.Fatalf("Start now bypassed the working limit: %v", err)
	}
	c.call(t, 5, "agents/stop", map[string]any{"agentID": first})
	waitFor(t, "the pending start with the same ID", func() bool {
		a := d.Store.Agent(second)
		return a != nil && a.State == wire.AgentStateFinished
	})
	d.admission.mu.Lock()
	confirm, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	d.admission.mu.Unlock()
	must(t, err)
	if confirm.Total != 2 || confirm.Limits.Working != 1 || confirm.Limits.Total != 2 || confirm.Limits.Pending != 1 {
		t.Fatalf("the stopped session must keep its total place: %#v", confirm)
	}
}

// A parent waits on the child it queued: the start's session ID is accepted before the
// session has a record, the wait stays open over a restart's check, and it closes when
// the admitted child ends, or when the start is cancelled (#8080).
func TestAWaitOnAQueuedStartWakesWhenItEnds(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostRunning": 1, "mostNotArchived": 6, "mostQueued": 2},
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

	// A cancelled start ends the wait on it.
	text = m.mustTool(t, 6, "start_session", map[string]any{"prompt": "answer"})
	cancelled := helperID(text)
	o := appClient(t, d, other.ID)
	o.post("initialize", map[string]any{}, 1)
	o.mustTool(t, 2, "wait_for_event", map[string]any{"events": []string{"agent.ended"}, "where": map[string]any{"agent": []string{string(cancelled)}}, "until_minutes": 30})
	must(t, d.cancelAdmissionStart(cancelled, dir))
	waitFor(t, "the cancelled start's wait to close", func() bool {
		w := waits(other.ID)
		return len(w) == 1 && w[0].Ending != nil && w[0].Ending.How.Gone != nil
	})

	// Once a place is free the child runs with the same ID, and its end closes the wait.
	c.call(t, 7, "agents/stop", map[string]any{"agentID": first})
	waitFor(t, "the admitted child's end to close the wait", func() bool {
		w := waits(lead.ID)
		return len(w) == 1 && w[0].Ending != nil && w[0].Ending.How.Finished != nil
	})
}

// A turn held in wait_for_event gives back its working place for the wait, so a queued
// child starts, and takes one again before the call answers (#8081).
func TestEventWaitGivesBackTheWorkingPlace(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	setFor(t, &eventHoldLimit, 300*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostRunning": 1, "mostNotArchived": 2, "mostQueued": 1},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	parent := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the parent's working turn", func() bool {
		a := d.Store.Agent(parent)
		return a != nil && a.State == wire.AgentStateRunning
	})
	child := startAgent(t, c, 4, dir, "wait for me")
	if d.Store.Agent(child) != nil {
		t.Fatal("the child must wait for the only working place")
	}
	m := appClient(t, d, parent)
	m.post("initialize", map[string]any{}, 1)
	answered := make(chan string, 1)
	go func() {
		text, _, err := m.tryTool(2, "wait_for_event", map[string]any{"events": "agent.messaged", "until_minutes": 60})
		if err != nil {
			text = err.Error()
		}
		answered <- text
	}()
	waitFor(t, "the child's turn while the parent waits", func() bool {
		a := d.Store.Agent(child)
		return a != nil && a.State == wire.AgentStateRunning
	})
	waitFor(t, "the parent waiting for a working place", func() bool {
		a := d.Store.Agent(parent)
		return a != nil && a.CapacityWait != nil && *a.CapacityWait == sessionadmission.ErrWorking.Error()
	})
	select {
	case text := <-answered:
		t.Fatalf("the wait answered with no working place: %s", text)
	default:
	}
	c.call(t, 5, "agents/stop", map[string]any{"agentID": child})
	select {
	case text := <-answered:
		if !strings.HasPrefix(text, "Still waiting for ") {
			t.Fatal(text)
		}
	case <-afterLimit(t):
		t.Fatal("the wait did not answer once the place was free")
	}
	if a := d.Store.Agent(parent); a.CapacityWait != nil {
		t.Fatalf("the parent still says it waits: %s", *a.CapacityWait)
	}
	d.admission.mu.Lock()
	confirm, err := d.admissionCall(d.admissionScope(dir), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	d.admission.mu.Unlock()
	must(t, err)
	if confirm.Working != 1 || confirm.Claims[string(parent)].Working == "" || confirm.Claims[string(child)].Working != "" {
		t.Fatalf("the parent must hold the one working place again: %#v", confirm)
	}
}
