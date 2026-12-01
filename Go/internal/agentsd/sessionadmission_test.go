package agentsd

import (
	"errors"
	"testing"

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
