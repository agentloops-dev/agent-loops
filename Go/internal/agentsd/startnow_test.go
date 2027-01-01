package agentsd

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Start now (#5156): the person starts a queued session past the machine's hold, and the rest
// of the queue keeps its order and waits. An old total of 3 holds nothing back (#10769).
func TestStartNowGoesPastTheHold(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	dir := folder(t, c, 1)
	c.call(t, 2, "agentSettings/setFolder", map[string]any{"folder": "file://" + dir + "/",
		"settings": map[string]any{"helpers": map[string]any{"mostNotArchived": 3}}})
	title := "Lead"
	level := wire.PermissionLevelApproveForMe
	lead := seeded(t, d, dir, func(a *wire.Agent) { a.Title = &title; a.Levels = &wire.Levels{Permission: &level} })
	m := appClient(t, d, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	text, isErr := m.tool(3, "start_session", map[string]any{"prompt": "wait for me"})
	if isErr || !strings.HasPrefix(text, "Started ") {
		t.Fatal(text)
	}
	first := helperID(text)
	waitFor(t, "the first working", func() bool { return d.Store.Agent(first).State == wire.AgentStateRunning })
	holdHelperStarts(d, true)
	queued := make([]wire.UUID, 0, 2)
	for i, prompt := range []string{"second", "third"} {
		text, isErr = m.tool(4+i, "start_session", map[string]any{"prompt": prompt})
		if isErr || !strings.HasPrefix(text, "Queued ") {
			t.Fatal(text)
		}
		queued = append(queued, helperID(text))
	}
	// The third, past the queue's oldest and the hold.
	c.call(t, 10, "agents/startNow", map[string]any{"agentID": queued[1]})
	waitFor(t, "the third out of the queue", func() bool { return d.Store.Agent(queued[1]).State != wire.AgentStateQueued })
	if a := d.Store.Agent(queued[1]); a.State == wire.AgentStateStopped {
		t.Fatalf("%+v %q", a.EndedReason, runtimeNotes(d, queued[1]))
	}
	if a := d.Store.Agent(queued[0]); a.State != wire.AgentStateQueued {
		t.Fatalf("the second left the queue too: %s", a.State)
	}
	// Three not archived, the lead too: the second goes past the old total of 3.
	c.call(t, 11, "agents/startNow", map[string]any{"agentID": queued[0]})
	waitFor(t, "the second out of the queue", func() bool { return d.Store.Agent(queued[0]).State != wire.AgentStateQueued })
}

// An agent's connection cannot start one now: only a person's click goes past the hold.
func TestAnAgentCannotStartNow(t *testing.T) {
	t.Parallel()

	if RoleAgent.Allows("agents/startNow") {
		t.Fatal("the agent role may call agents/startNow")
	}
	if !RoleControl.Allows("agents/startNow") || !RoleDevice.Allows("agents/startNow") {
		t.Fatal("a window or a device may not call agents/startNow")
	}
}
