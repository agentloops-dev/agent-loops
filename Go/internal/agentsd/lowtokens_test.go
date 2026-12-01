package agentsd

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const allowanceBroadcastFile = `---
name: Low tokens
on: cost.allowance_low
until: cost.allowance_ok
match: [runtime, account]
agent: labelled
enabled: false
to:
  event-credential: true
deliver: steer
hold-starts: true
hold-starts-except-high: true
for: 24h
end-message: The Low tokens broadcast ended.
---
Use as few tokens as possible.
`

func TestLowTokensBroadcast(t *testing.T) {
	fakeRuntimes(t)
	fakeCapacity(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := folder(t, c, 1)
	const id = "low-tokens"
	w := parseWorkflow(allowanceBroadcastFile, id, dir)
	if w.Problem != nil || w.Enabled == nil || *w.Enabled || len(w.UnknownFields) != 0 {
		t.Fatalf("invalid disabled template: %+v", w)
	}
	writeLabelledWorkflow(t, dir, id, strings.Replace(allowanceBroadcastFile, "enabled: false", "enabled: true", 1))
	approveAll(t, c, store.FolderURL(dir))
	c.call(t, 2, "preferences/set", map[string]any{labelledWorkflowsFlag: true})

	session := func(runtime string, account *string) wire.Agent {
		return seeded(t, d, dir, func(a *wire.Agent) {
			a.RuntimeID, a.AccountID = runtime, account
		})
	}
	work := "work"
	receiver := session("codex", nil)
	otherAccount := session("codex", &work)
	otherRuntime := session("claude", nil)
	raise := func(name, runtime, account string) {
		d.raise(wire.EventDraft{Name: name, At: now(), Scope: macScope(), Sentence: name,
			Details: map[string]string{"runtime": runtime, "account": account}})
	}
	active := func() int {
		var summary wire.WorkflowSummary
		d.setBroadcastStatuses(&summary, dir, id, *w.To)
		return len(summary.Broadcasts)
	}
	raise("cost.allowance_low", "codex", "sign-in")
	// Steer marks the session as read until it defers delivery to the next turn.
	// The workflow records its run after it clears that mark.
	waitFor(t, "Low tokens broadcast delivery to finish", func() bool {
		e := lastEvent(d, "workflow.ran")
		return e != nil && e.Details["workflow"] == id
	})
	if active() != 1 {
		t.Fatal("the Low tokens broadcast is not active")
	}
	if text := turnText(d, receiver.ID); !strings.Contains(text, "Use as few tokens as possible.") {
		t.Fatalf("matching session got %q", text)
	}
	for _, a := range []wire.Agent{otherAccount, otherRuntime} {
		if text := turnText(d, a.ID); text != "" {
			t.Fatalf("session %s on %s got %q", a.ID, a.RuntimeID, text)
		}
	}

	m := appClient(t, d, receiver.ID)
	m.post("initialize", map[string]any{}, 1)
	normal := m.mustTool(t, 2, "start_session", map[string]any{"prompt": "Normal work"})
	if !strings.Contains(normal, "holding agent starts") {
		t.Fatal(normal)
	}
	high := m.mustTool(t, 3, "start_session", map[string]any{"prompt": "Urgent work", "priority": "high"})
	waitFor(t, "the high-priority start during the hold", func() bool {
		return d.Store.Agent(helperID(high)).State == wire.AgentStateFinished
	})
	if d.Store.Agent(helperID(normal)).State != wire.AgentStateQueued {
		t.Fatal("normal work started during the hold")
	}

	raise("cost.allowance_out", "codex", "sign-in")
	raise("cost.allowance_back", "codex", "sign-in")
	raise("cost.allowance_ok", "codex", work)
	raise("cost.allowance_ok", "claude", "sign-in")
	if active() != 1 {
		t.Fatal("an unrelated event ended the broadcast")
	}
	raise("cost.allowance_ok", "codex", "sign-in")
	waitFor(t, "matching recovery", func() bool { return active() == 0 })
	if text := turnText(d, receiver.ID); !strings.Contains(text, "The Low tokens broadcast ended.") {
		t.Fatalf("end message: %q", text)
	}
	waitFor(t, "normal work after recovery", func() bool {
		return d.Store.Agent(helperID(normal)).State == wire.AgentStateFinished
	})
}
