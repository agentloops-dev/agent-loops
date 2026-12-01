package agentsd

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutoAllowanceContinuesOnceWithTheSameParent(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := repo(t)
	parent := seeded(t, d, dir, func(a *wire.Agent) {
		a.Labels = []wire.SessionLabel{{Value: "lead", Owner: wire.SessionLabelOwnerPerson, AddedAt: now()}}
	})
	setTestAllowanceContinuation(t, d, wire.AllowanceContinuationNewSession)
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{
		"runtimeID": autoRuntimeID, "cwd": store.FolderURL(dir), "prompt": "Prepare the work", "parentID": parent.ID,
	}), &id)
	c.until(t, "initial turn finished", ended(id, wire.AgentStateFinished))
	if err := d.prompt(wire.PromptRequest{AgentID: id, Text: "typed limit"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "handoff outcome", func() bool {
		a := d.Store.Agent(id)
		return a.State == wire.AgentStateArchived || handoffStatus(a) == wire.AllowanceHandoffStatusFailed ||
			handoffStatus(a) == wire.AllowanceHandoffStatusReview
	})
	old := d.Store.Agent(id)
	h := old.AllowanceHandoff
	if h == nil || h.Status != wire.AllowanceHandoffStatusAccepted {
		t.Fatalf("handoff: %+v", h)
	}
	next := d.Store.Agent(h.SuccessorID)
	if next == nil || next.RuntimeID == old.RuntimeID || next.PredecessorID == nil || *next.PredecessorID != id ||
		logicalChild(next) != id || next.Parent == nil || next.Parent.ID == nil || *next.Parent.ID != parent.ID {
		t.Fatalf("replacement: %+v", next)
	}
	for range 2 {
		if again, err := d.continueInNewSession(wire.ContinueInNewSessionRequest{AgentID: id}); again != next.ID || err != nil {
			t.Fatalf("repeat: %s, %v", again, err)
		}
		d.startAllowanceHandoff(id)
	}
	if got := sessionSaid(d, next.ID, continueInNewSessionPrompt(old)); !got {
		t.Fatal("missing handoff prompt")
	}
	if got := d.Store.Agent(parent.ID).ParentNotices; got == nil {
		t.Fatal("missing parent notice")
	} else {
		replacements := 0
		for _, notice := range got.Pending {
			if notice.Change == wire.ParentNoticeChangeReplaced {
				replacements++
				if notice.ID != next.ID || notice.About != old.ID {
					t.Fatalf("notice: %+v", notice)
				}
			}
		}
		if replacements != 1 {
			t.Fatalf("replacement notices: %d", replacements)
		}
	}
}

func TestAutoAllowanceWithoutAlternateKeepsManualOptions(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	setTestAllowanceContinuation(t, d, wire.AllowanceContinuationNewSession)
	s := d.autoSettings()
	for _, runtime := range catalog {
		if runtime.ID != "claude" {
			s.Excluded = append(s.Excluded, runtime.ID)
		}
	}
	if _, err := d.setAutoSettings(s); err != nil {
		t.Fatal(err)
	}
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{
		"runtimeID": autoRuntimeID, "cwd": store.FolderURL(t.TempDir()), "prompt": "typed limit",
	}), &id)
	waitFor(t, "failed handoff", func() bool {
		return handoffStatus(d.Store.Agent(id)) == wire.AllowanceHandoffStatusFailed
	})
	old := d.Store.Agent(id)
	if !pausedBySpentAllowance(old) || old.ContinueWhenBack != nil || d.Store.Agent(old.AllowanceHandoff.SuccessorID) != nil {
		t.Fatalf("predecessor: %+v", old)
	}
	if _, err := d.continueWhenBack(id); err != nil {
		t.Fatalf("manual wait refused: %v", err)
	}
}

func TestAutoAllowanceRecoversWithoutRepeatingAnUncertainDispatch(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	root := t.TempDir()
	d, _ := start(t, root)
	dir := t.TempDir()
	next := store.NewUUID()
	old := seeded(t, d, dir, func(a *wire.Agent) {
		a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonAllowanceSpent)
		a.AllowanceHandoff = &wire.AllowanceHandoff{
			SuccessorID: next, At: now(), TurnID: store.NewUUID(), Status: wire.AllowanceHandoffStatusPending,
		}
	})
	started := true
	if err := d.Store.Save(wire.Agent{ID: next, RuntimeID: "codex", Cwd: store.FolderURL(dir), State: wire.AgentStateRunning,
		PredecessorID: &old.ID, HandoffDispatchStarted: &started, MadeInRoot: &d.Store.RootID, CreatedAt: now(), LastActivityAt: now()}); err != nil {
		t.Fatal(err)
	}
	d.Shutdown()
	recovered, _ := start(t, root)
	defer recovered.Shutdown()
	waitFor(t, "handoff review", func() bool {
		return handoffStatus(recovered.Store.Agent(old.ID)) == wire.AllowanceHandoffStatusReview
	})
	if err := recovered.prompt(wire.PromptRequest{AgentID: next, Text: "Continue"}); err == nil || !strings.Contains(err.Error(), "earlier session") {
		t.Fatalf("uncertain successor accepted work: %v", err)
	}
	if len(userMessages(recovered, next)) != 0 {
		t.Fatal("the first prompt was replayed")
	}
}

func setTestAllowanceContinuation(t *testing.T, d *Daemon, choice wire.AllowanceContinuation) {
	t.Helper()
	s := d.autoSettings()
	s.Order = []string{"claude", "codex"}
	s.AllowanceContinuation = &choice
	if _, err := d.setAutoSettings(s); err != nil {
		t.Fatal(err)
	}
}
