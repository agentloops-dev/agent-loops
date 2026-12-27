package agentsd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// start_session with machine or os reads the same count as a start in this folder (#9852).

// machineStarts answers machines/startSession, and sessions() for machines/projectSessions.
func machineStarts(d *Daemon, sessions func() []wire.ProjectSession) {
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, _ := params.(wire.MachineWorkspaceCall)
		switch call.Method {
		case sessionOnMachine:
			return json.RawMessage(`"99999999-2222-3333-4444-555555555555"`), nil
		case projectSessionsMethod:
			if sessions != nil {
				return json.Marshal(wire.ProjectSessions{Sessions: sessions()})
			}
		}
		return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
	})
}

// Where project admission governs, the project's ledger decides a start on another machine.
// The helper count does not: it kept a session that its machine never said was archived.
func TestAMachineStartReadsTheProjectLedger(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/", "settings": map[string]any{
		"helpers": map[string]any{"mostNotArchived": 2},
	}})
	_, err := d.configureAdmission(dir, sessionadmission.Limits{})
	must(t, err)
	d.syncAdmissionFolder(dir)
	me := startAgent(t, c, 3, dir, "wait for me")
	waitFor(t, "the first working turn", func() bool {
		a := d.Store.Agent(me)
		return a != nil && a.State == wire.AgentStateRunning
	})
	// A session started on a machine that does not answer: this machine never hears its end.
	d.noteStartedThere(startedThere{Machine: "psi", Session: there, Starter: me, Folder: dir, There: "/home/me/app", Title: "archived there", At: now()})
	if got := len(d.helpersIn(dir)); got != 2 {
		t.Fatalf("the helper count has %d, want 2 (the test needs it at the total)", got)
	}
	machineStarts(d, nil)
	m := appClient(t, d, me)
	m.post("initialize", map[string]any{}, 1)
	on := map[string]any{"prompt": "Check the bug", "machine": "pc", "folder": "/home/me/app"}
	if text, isErr := m.tool(2, "start_session", on); isErr || !strings.HasPrefix(text, "Started “Check the bug” on pc") {
		t.Fatalf("the ledger has a place, so the start must go: %s", text)
	}

	// At the ledger's total the start is refused, with the ledger's count.
	person := startAgent(t, c, 4, dir, "wait for me")
	waitFor(t, "the person's session running", func() bool {
		a := d.Store.Agent(person)
		return a != nil && a.State == wire.AgentStateRunning
	})
	text, isErr := m.tool(3, "start_session", on)
	if !isErr || !strings.Contains(text, "Nothing was started on pc: this project already has 2 of 2 sessions not yet archived (helpers.mostNotArchived)") {
		t.Fatal(text)
	}
}

// With no project admission, a start on another machine asks the project's count again when
// it is old: a session archived on another machine since the last count holds no place.
func TestAMachineStartCountsTheProjectAgain(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := projectFolder(t, "p-agents")
	two := int64(2)
	c.call(t, 1, "agentSettings/setYours", wire.SetAgentSettingsRequest{Settings: wire.AgentSettings{Helpers: &wire.HelperSettings{MostNotArchived: &two}}})
	me := seeded(t, d, dir, func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	d.SetMember(&controllink.Membership{Host: "h-mac"})
	var mu sync.Mutex
	archived := false
	machineStarts(d, func() []wire.ProjectSession {
		mu.Lock()
		defer mu.Unlock()
		if archived {
			return nil
		}
		return []wire.ProjectSession{{Machine: "h-pc", MachineName: "pc", Session: wire.Agent{ID: there, Title: new("lane on the pc"),
			RuntimeID: "claude", State: wire.AgentStateRunning, Cwd: "file:///home/me/agents"}}}
	})
	if d.hasProjectAdmission(dir) {
		t.Fatal("this folder must have no project admission")
	}
	d.countProject(dir)
	m := appClient(t, d, me.ID)
	m.post("initialize", map[string]any{}, 1)
	on := map[string]any{"prompt": "Check the bug", "machine": "pc", "folder": "/home/me/app"}
	text, isErr := m.tool(2, "start_session", on)
	if !isErr || !strings.Contains(text, "this project already has 2 of 2 sessions not yet archived") {
		t.Fatal(text)
	}

	// It is archived there, and the last count is old.
	mu.Lock()
	archived = true
	mu.Unlock()
	d.projectCounts.mu.Lock()
	last := d.projectCounts.last["p-agents"]
	last.at = time.Now().Add(-2 * projectCountFresh)
	d.projectCounts.last["p-agents"] = last
	d.projectCounts.mu.Unlock()
	if text, isErr := m.tool(3, "start_session", on); isErr || !strings.HasPrefix(text, "Started “Check the bug” on pc") {
		t.Fatalf("the place is free, so the start must go: %s", text)
	}
}
