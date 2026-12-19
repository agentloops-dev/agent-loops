package agentsd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestLeadLaneAllowanceHandoff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		queued    bool
		explicit  bool
		choice    wire.AllowanceContinuation
		alternate bool
		want      wire.AllowanceHandoffStatus
	}{
		{name: "immediate", choice: wire.AllowanceContinuationNewSession, alternate: true, want: wire.AllowanceHandoffStatusAccepted},
		{name: "queued", queued: true, choice: wire.AllowanceContinuationNewSession, alternate: true, want: wire.AllowanceHandoffStatusAccepted},
		{name: "explicit runtime", explicit: true, choice: wire.AllowanceContinuationNewSession, alternate: true},
		{name: "continuation off", choice: wire.AllowanceContinuationOff, alternate: true},
		{name: "no alternate", choice: wire.AllowanceContinuationNewSession, want: wire.AllowanceHandoffStatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeRuntimes(t)
			d, c := start(t, t.TempDir())
			defer d.Shutdown()
			dir := repo(t)
			lead := seededLead(t, d, dir, "Lead")
			setLeadLaneAllowance(t, d, tc.choice, false)
			id, m := startLeadLane(t, d, c, lead.ID, dir, tc.explicit, tc.queued)
			lane := requireStartedLeadLane(t, d, lead.ID, id, tc.explicit)
			if tc.alternate {
				setLeadLaneAllowance(t, d, tc.choice, true)
			}
			old := spendLeadLaneAllowance(t, d, id, tc.want)
			if tc.want == wire.AllowanceHandoffStatusAccepted {
				checkLeadLaneSuccessor(t, d, m, lead.ID, lane, old)
			}
			if tc.want == wire.AllowanceHandoffStatusFailed {
				if d.Store.Agent(old.AllowanceHandoff.SuccessorID) != nil {
					t.Fatal("unexpected successor")
				}
				waitFor(t, "handoff failure note", func() bool {
					return strings.Contains(strings.Join(runtimeNotes(d, id), "\n"), "Could not continue in a new session")
				})
			}
		})
	}
}

func setLeadLaneAllowance(t *testing.T, d *Daemon, choice wire.AllowanceContinuation, includeCodex bool) {
	t.Helper()
	settings := d.autoSettings()
	settings.AllowanceContinuation = &choice
	settings.Excluded = []string{}
	for _, runtime := range catalog {
		if runtime.ID != "claude" && (!includeCodex || runtime.ID != "codex") {
			settings.Excluded = append(settings.Excluded, runtime.ID)
		}
	}
	if _, err := d.setAutoSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func startLeadLane(t *testing.T, d *Daemon, c *conn, leadID wire.UUID, dir string, explicit, queued bool) (wire.UUID, *mcpClient) {
	t.Helper()
	refs := []wire.SessionRefInput{{Key: wire.SessionRefKey{
		Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: "owner/repo",
		ItemKind: "issue", ItemID: "9535",
	}}}
	args := map[string]any{"prompt": "Prepare the lane", "labels": []string{"lane"}, "worktree": "new", "works_on": refs}
	if explicit {
		args["runtime"] = "claude"
	}
	if queued {
		holdHelperStarts(d, true)
	}
	m := appClient(t, d, leadID)
	m.post("initialize", map[string]any{}, 1)
	text, isErr := m.tool(2, "start_session", args)
	id := helperID(text)
	if isErr || id == "" {
		t.Fatal(text)
	}
	if queued {
		a := d.Store.Agent(id)
		if a.State != wire.AgentStateQueued || a.QueuedStart == nil || deref(a.QueuedStart.RuntimeID) != autoRuntimeID {
			t.Fatalf("queued start: %+v", a)
		}
		holdHelperStarts(d, false)
		d.startFromQueue(dir)
	}
	c.until(t, "lane's first turn finished", ended(id, wire.AgentStateFinished))
	return id, m
}

func requireStartedLeadLane(t *testing.T, d *Daemon, leadID, id wire.UUID, explicit bool) *wire.Agent {
	t.Helper()
	lane := d.Store.Agent(id)
	if lane.RuntimeID != "claude" || (lane.Auto == nil) != explicit || lane.Worktree == nil ||
		len(lane.WorksOn) != 1 || lane.StartedByAgent == nil || *lane.StartedByAgent != leadID {
		t.Fatalf("lane: %+v", lane)
	}
	return lane
}

func spendLeadLaneAllowance(t *testing.T, d *Daemon, id wire.UUID, want wire.AllowanceHandoffStatus) *wire.Agent {
	t.Helper()
	if err := d.prompt(&wire.PromptRequest{AgentID: id, Text: "typed limit"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "allowance stop or handoff", func() bool {
		a := d.Store.Agent(id)
		return pausedBySpentAllowance(a) && handoffStatus(a) != wire.AllowanceHandoffStatusPending ||
			a.State == wire.AgentStateArchived
	})
	old := d.Store.Agent(id)
	if handoffStatus(old) != want || old.ContinueWhenBack != nil {
		t.Fatalf("allowance stop: %+v", old)
	}
	return old
}

func checkLeadLaneSuccessor(t *testing.T, d *Daemon, m *mcpClient, leadID wire.UUID, lane, old *wire.Agent) {
	t.Helper()
	id := lane.ID
	next := d.Store.Agent(old.AllowanceHandoff.SuccessorID)
	if next == nil || next.RuntimeID != "codex" || next.PredecessorID == nil || *next.PredecessorID != id || logicalChild(next) != id ||
		next.StartedByAgent == nil || *next.StartedByAgent != leadID ||
		next.Worktree == nil || next.Worktree.Root != lane.Worktree.Root || next.Cwd != lane.Cwd ||
		!reflect.DeepEqual(next.WorksOn, lane.WorksOn) {
		t.Fatalf("successor: %+v", next)
	}
	if again, err := d.continueInNewSession(wire.ContinueInNewSessionRequest{AgentID: id}); err != nil || again != next.ID {
		t.Fatalf("repeat handoff: %s, %v", again, err)
	}
	text, isErr := m.tool(3, "list_sessions", map[string]any{"started_by": "me"})
	if isErr || !strings.Contains(text, string(next.ID)) {
		t.Fatalf("lead session list: %s", text)
	}
	successor := appClient(t, d, next.ID)
	successor.post("initialize", map[string]any{}, 1)
	text, isErr = successor.tool(2, "read_session", map[string]any{"session": string(id)})
	if isErr || !strings.Contains(text, "Prepare the lane") {
		t.Fatalf("predecessor transcript: %s", text)
	}
}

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
	if err := d.prompt(&wire.PromptRequest{AgentID: id, Text: "typed limit"}); err != nil {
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
	if err := recovered.prompt(&wire.PromptRequest{AgentID: next, Text: "Continue"}); err == nil || !strings.Contains(err.Error(), "earlier session") {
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

// handOff starts an Auto session under a parent, names it title, and spends its allowance,
// so a replacement starts whose first prompt holds the title (#8037).
func handOff(t *testing.T, root, title string) (*Daemon, *conn, wire.Agent, wire.UUID) {
	t.Helper()
	fakeRuntimes(t)
	d, c := start(t, root)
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
	d.change(id, func(a *wire.Agent) { a.Title, a.TitleIsPersons = &title, new(true) })
	if err := d.prompt(&wire.PromptRequest{AgentID: id, Text: "typed limit"}); err != nil {
		t.Fatal(err)
	}
	return d, c, parent, id
}

func replacementNotices(d *Daemon, parent wire.UUID) int {
	n := 0
	if got := d.Store.Agent(parent).ParentNotices; got != nil {
		for _, notice := range got.Pending {
			if notice.Change == wire.ParentNoticeChangeReplaced {
				n++
			}
		}
	}
	return n
}

// The first output of the replacement's first prompt accepts it while that turn still
// runs (#8037): the predecessor is archived and the parent told before the turn ends.
// A stop later, a second start and a restart change none of that.
func TestAutoAllowanceAcceptsAtTheFirstOutput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	d, c, parent, id := handOff(t, root, "talk, then wait for me")
	waitFor(t, "predecessor archived", func() bool { return d.Store.Agent(id).State == wire.AgentStateArchived })
	old := d.Store.Agent(id)
	if handoffStatus(old) != wire.AllowanceHandoffStatusAccepted {
		t.Fatalf("handoff: %+v", old.AllowanceHandoff)
	}
	next := old.AllowanceHandoff.SuccessorID
	if s := d.Store.Agent(next).State; s != wire.AgentStateRunning {
		t.Fatalf("the replacement's first turn ended (%s) before it was accepted", s)
	}
	waitFor(t, "parent notice", func() bool { return replacementNotices(d, parent.ID) == 1 })
	for range 2 {
		d.startAllowanceHandoff(id)
		d.settleAllowanceFirstTurn(d.Store.Agent(next), true, false)
	}
	c.call(t, 2, "agents/stop", map[string]any{"agentID": next})
	c.until(t, "replacement stopped", ended(next, wire.AgentStateStopped))
	if got := handoffStatus(d.Store.Agent(id)); got != wire.AllowanceHandoffStatusAccepted {
		t.Fatalf("a stop after output made the handoff %s", got)
	}
	if n := replacementNotices(d, parent.ID); n != 1 {
		t.Fatalf("replacement notices: %d", n)
	}
	d.Shutdown()
	again, _ := start(t, root)
	defer again.Shutdown()
	if got := again.Store.Agent(id); got.State != wire.AgentStateArchived || handoffStatus(got) != wire.AllowanceHandoffStatusAccepted {
		t.Fatalf("after a restart: %s, %+v", got.State, got.AllowanceHandoff)
	}
	if n := replacementNotices(again, parent.ID); n != 1 {
		t.Fatalf("replacement notices after a restart: %d", n)
	}
}

// A first turn that stops on a permission card has answered: its tool call accepts it.
func TestAutoAllowanceAcceptsAtAFirstPermissionCard(t *testing.T) {
	t.Parallel()
	d, _, parent, id := handOff(t, t.TempDir(), "Please ask")
	defer d.Shutdown()
	waitFor(t, "predecessor archived", func() bool { return d.Store.Agent(id).State == wire.AgentStateArchived })
	next := d.Store.Agent(id).AllowanceHandoff.SuccessorID
	waitFor(t, "card", func() bool { return d.Store.Agent(next).State == wire.AgentStateWaitingOnUser })
	if handoffStatus(d.Store.Agent(id)) != wire.AllowanceHandoffStatusAccepted {
		t.Fatalf("handoff: %+v", d.Store.Agent(id).AllowanceHandoff)
	}
	waitFor(t, "parent notice", func() bool { return replacementNotices(d, parent.ID) == 1 })
}

// A first prompt with no output stays pending while it runs, and a stop leaves it for
// the person to check: the dispatch cannot be confirmed.
func TestAutoAllowanceWithNoOutputIsNotAccepted(t *testing.T) {
	t.Parallel()
	d, c, parent, id := handOff(t, t.TempDir(), "wait for me")
	defer d.Shutdown()
	var next wire.UUID
	waitFor(t, "replacement running", func() bool {
		a := d.Store.Agent(id)
		if a.AllowanceHandoff == nil {
			return false
		}
		next = a.AllowanceHandoff.SuccessorID
		n := d.Store.Agent(next)
		return n != nil && n.State == wire.AgentStateRunning && n.HandoffDispatchStarted != nil &&
			sessionSaid(d, next, continueInNewSessionPrompt(a))
	})
	// The first prompt is in flight, and the runtime says nothing until it is stopped.
	if a := d.Store.Agent(id); handoffStatus(a) != wire.AllowanceHandoffStatusPending || a.State == wire.AgentStateArchived {
		t.Fatalf("accepted with no output: %s, %+v", a.State, a.AllowanceHandoff)
	}
	c.call(t, 2, "agents/stop", map[string]any{"agentID": next})
	waitFor(t, "review", func() bool { return handoffStatus(d.Store.Agent(id)) == wire.AllowanceHandoffStatusReview })
	if n := replacementNotices(d, parent.ID); n != 0 {
		t.Fatalf("replacement notices: %d", n)
	}
}
