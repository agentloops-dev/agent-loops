package agentsd

import (
	"context"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// While the machine is near capacity an agent's start queues with the reason, though a place
// is free; a person's start goes through; the queue starts it once the level is ok (#4580).
func TestAHelperStartWaitsWhileTheMachineIsNear(t *testing.T) {
	fakeRuntimes(t)
	set := fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	ctx := context.Background()
	dir := folder(t, c, 1)
	title := "Lead"
	lead := seeded(t, d, dir, func(a *wire.Agent) { a.Title = &title })
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)

	set(capacitySample{load1: 2.4})
	d.checkCapacity(ctx)
	text, isErr := m.tool(2, "start_session", map[string]any{"prompt": "Write it"})
	busy := sentenceMachine() + " is near capacity (load 2.4 per core). It starts by itself, highest priority first, then the oldest, once the machine has room and this project has a place free."
	if isErr || !strings.HasPrefix(text, "Queued “Write it” (id ") || !strings.Contains(text, "1st in this project's queue: "+busy) {
		t.Fatal(text)
	}
	queued := helperID(text)
	if a := d.Store.Agent(queued); a.State != wire.AgentStateQueued {
		t.Fatalf("%+v", a)
	}
	if n := runtimeNotes(d, queued); len(n) != 1 || n[0] != "Queued by “Lead”: "+thisMachine()+" is near capacity (load 2.4 per core). "+
		"It starts by itself when the machine has room and this project has a place free." {
		t.Fatalf("%q", n)
	}
	// A person is never refused.
	mine := startAgent(t, c, 3, dir, "mine")
	waitFor(t, "the person's start", func() bool { a := d.Store.Agent(mine); return a != nil && a.State != wire.AgentStateQueued })

	// One look under the line keeps it near, and the queue held; the second brings it to ok.
	set(capacitySample{load1: 0.4})
	d.checkCapacity(ctx)
	if d.Store.Agent(queued).State != wire.AgentStateQueued {
		t.Fatal("started while still near")
	}
	if words := d.capacityHold(); words != thisMachine()+" is near capacity (load 0.4 per core, coming down)" {
		t.Fatal(words)
	}
	d.checkCapacity(ctx)
	waitFor(t, "the queue to move", func() bool { return d.Store.Agent(queued).State == wire.AgentStateFinished })
}

// With no project admission, an agent's start is refused only at the total, never queued,
// and nothing limits how many run (#8542).
func TestALocalHelperStartIsRefusedOnlyAtTheTotal(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 3}}})
	if d.hasProjectAdmission(dir) {
		t.Fatal("this folder must have no project admission")
	}
	// A person started the lead: it counts in the total too (#8784).
	lead := seeded(t, d, dir, nil)
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	started := make([]wire.UUID, 0, 2)
	for i := range 2 {
		text := m.mustTool(t, 3+i, "start_session", map[string]any{"prompt": "wait for me"})
		if !strings.HasPrefix(text, "Started ") {
			t.Fatal(text)
		}
		id := helperID(text)
		waitFor(t, "the helper working", func() bool { return d.Store.Agent(id).State == wire.AgentStateRunning })
		started = append(started, id)
	}
	text, isErr := m.tool(5, "start_session", map[string]any{"prompt": "wait for me"})
	if !isErr || !strings.HasPrefix(text, "Nothing was started: ") || !strings.Contains(text, "3 of 3 sessions not yet archived (helpers.mostNotArchived)") {
		t.Fatal(text)
	}
	if q := d.helperQueue(dir); len(q) != 0 {
		t.Fatalf("a refused start must not queue: %+v", q)
	}
	// A person is never refused, at or over the total, and their session counts in it.
	mine := startAgent(t, c, 6, dir, "mine")
	waitFor(t, "the person's start", func() bool { a := d.Store.Agent(mine); return a != nil && a.State != wire.AgentStateQueued })
	if got := len(d.helpersIn(dir)); got != 4 {
		t.Fatalf("%d sessions counted in the total, want 4 (two people's and two helpers)", got)
	}
	if places := d.helperPlaces(dir); !strings.Contains(places, "4 of 3 not archived") {
		t.Fatalf("places %q", places)
	}
	for i, id := range started {
		c.call(t, 7+i, "agents/stop", map[string]any{"agentID": id})
	}
}

// With no project admission, the sessions people start fill the total for an agent's start
// (#8784): a person with three sessions open leaves an agent no place at a total of three.
func TestPeoplesSessionsFillTheTotalForAnAgent(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "policy/setFolder", map[string]any{"folder": "file://" + dir + "/", "rules": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 3}}})
	caller := seeded(t, d, dir, nil)
	seeded(t, d, dir, nil)
	seeded(t, d, dir, nil)
	m := appClient(t, d, caller.ID)
	m.post("initialize", map[string]any{}, 1)
	text, isErr := m.tool(3, "start_session", map[string]any{"prompt": "wait for me"})
	if !isErr || !strings.Contains(text, "3 of 3 sessions not yet archived (helpers.mostNotArchived)") {
		t.Fatal(text)
	}
	if why := d.autopilotLimitRefusal(dir); !strings.Contains(why, "3 of 3 sessions not yet archived") {
		t.Fatalf("Autopilot's refusal %q", why)
	}
	// A person's start still goes ahead.
	mine := startAgent(t, c, 4, dir, "mine")
	waitFor(t, "the person's start", func() bool { a := d.Store.Agent(mine); return a != nil && a.State != wire.AgentStateQueued })
}

func (m *mcpClient) mustTool(t *testing.T, id int, name string, args map[string]any) string {
	t.Helper()
	text, isErr := m.tool(id, name, args)
	if isErr {
		t.Fatal(text)
	}
	return text
}
