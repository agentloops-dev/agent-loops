package agentsd

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// An unprompted turn (#4323): a runtime's cycle of its own after its prompt was answered,
// as Claude's on a background command's end, is a turn, so the app's tools that need one
// work in it, and the agent is not Done until it ends.

// backgroundBuild starts an agent whose runtime answers its prompt, then works on its own
// until the file it returns is there; it is back once that cycle has begun.
func backgroundBuild(t *testing.T, words string) (*Daemon, *conn, wire.UUID, string) {
	t.Helper()
	fakeBrowser(t)
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	release := filepath.Join(t.TempDir(), "release")
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": words + release, "startOptions": map[string]any{"values": map[string]any{}, "extraArguments": []string{}}}), &id)
	c.until(t, "the prompt's end", ended(id, wire.AgentStateFinished))
	c.until(t, "the runtime's own turn", ended(id, wire.AgentStateRunning))
	return d, c, id, release
}

func TestAHandOffWorksInATurnTheRuntimeBeganItself(t *testing.T) {
	d, c, id, release := backgroundBuild(t, "Run the build in the background, then wait for ")
	m := appClient(t, d, id)
	m.post("initialize", map[string]any{}, 1)
	answered := make(chan browserReply, 1)
	go func() { answered <- m.browserTool(2, "hand_to_person", captcha) }()
	req := pendingHandOff(t, c)
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": req.ID, "action": "accept",
		"content": map[string]any{"outcome": "done"}})
	if r := <-answered; r.IsError {
		t.Fatalf("refused: %s", replyText(r))
	}
	if a := d.Store.Agent(id); a.State != wire.AgentStateRunning {
		t.Fatalf("%s while the runtime still works", a.State)
	}
	// The cycle's result ends it, with a report from its own last words.
	must(t, os.WriteFile(release, nil, 0o600))
	c.until(t, "the runtime's own turn's end", ended(id, wire.AgentStateFinished))
	a := d.Store.Agent(id)
	if a.Report == nil || a.Report.Message != "The build finished." {
		t.Fatalf("%+v", a.Report)
	}
	if l := d.live(id); func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.inTurn || l.unprompted }() {
		t.Fatal("still in a turn")
	}
}

// A cycle whose first words come as the prompt's turn still ends begins its own turn when
// that one has ended (#4568), and keeps those words for its report.
func TestACycleBegunAsThePromptEndsIsATurnOfItsOwn(t *testing.T) {
	hold := func(l *live) {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			l.mu.Lock()
			late := l.late
			l.mu.Unlock()
			if late {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	promptAnswered.Store(&hold)
	defer promptAnswered.Store(nil)
	d, c, id, release := backgroundBuild(t, "Run the build in the background, then wait for ")
	if l := d.live(id); func() bool { l.mu.Lock(); defer l.mu.Unlock(); return !l.unprompted }() {
		t.Fatal("no turn of its own")
	}
	must(t, os.WriteFile(release, nil, 0o600))
	c.until(t, "the runtime's own turn's end", ended(id, wire.AgentStateFinished))
	if a := d.Store.Agent(id); a.Report == nil || a.Report.Message != "The build finished." {
		t.Fatalf("%+v", a.Report)
	}
}

// A run loop that returned runs its deferred beginLate after l.running went false, so the
// next run loop can have the runtime by then (#9722). A cycle noted late in that loop's
// turn is the new loop's to begin: the old loop's beginLate leaves the note, and the new
// loop's own beginLate begins the turn.
func TestAnOldRunLoopsBeginLateLeavesTheNextLoopsLateCycle(t *testing.T) {
	hooks := testHooksOf(t)
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d, err := newWith(t.Context(), root, hooks.options())
		if err != nil {
			t.Fatal(err)
		}
		defer d.Shutdown()
		d.stopFolderWatches()
		a := seeded(t, d, t.TempDir(), nil)
		l := &live{d: d, id: a.ID, session: &acp.Session{}}
		// Loop B has the runtime; its prompt was answered and its turn ended; the runtime
		// began a cycle of its own, noted late (#9102).
		l.mu.Lock()
		l.running, l.answered = true, true
		l.noteLateLocked()
		l.mu.Unlock()

		l.beginLate() // loop A's deferred call
		l.mu.Lock()
		late, inTurn := l.late, l.inTurn
		l.mu.Unlock()
		if !late || inTurn {
			t.Fatalf("after the old loop's beginLate: late = %v, inTurn = %v; want the note kept, no turn", late, inTurn)
		}

		l.mu.Lock()
		l.running = false // loop B lets the runtime go
		l.mu.Unlock()
		l.beginLate() // loop B's deferred call
		l.mu.Lock()
		late, inTurn, unprompted := l.late, l.inTurn, l.unprompted
		l.mu.Unlock()
		if late || !inTurn || !unprompted {
			t.Fatalf("after the new loop's beginLate: late = %v, inTurn = %v, unprompted = %v", late, inTurn, unprompted)
		}
		if got := d.Store.Agent(a.ID); got.State != wire.AgentStateRunning {
			t.Fatalf("state = %s, want running", got.State)
		}
		l.endUnprompted(wire.AgentStateFinished, wire.EndedReasonEndTurn)
	})
}

func TestATurnTheRuntimeBeganEndsWhenItGoesQuiet(t *testing.T) {
	hooks := testHooksOf(t)
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d, err := newWith(t.Context(), root, hooks.options())
		if err != nil {
			t.Fatal(err)
		}
		defer d.Shutdown()
		// Keep the folder watcher out of the fake clock. On Linux its inotify
		// reader can still be asleep when the bubble exits.
		d.stopFolderWatches()
		a := seeded(t, d, t.TempDir(), nil)
		l := &live{d: d, id: a.ID, session: &acp.Session{}}
		l.Update(sdk.SessionNotification{Update: sdk.UpdateAgentMessageText("The build ")})
		old := l.quietGeneration

		time.Sleep(unpromptedQuiet / 2) //nolint:forbidigo // Advance the fake clock.
		l.Update(sdk.SessionNotification{Update: sdk.UpdateAgentMessageText("finished.")})
		// A stopped AfterFunc can already be running when the next update resets it.
		l.quietEnded(old)
		time.Sleep(unpromptedQuiet / 2) //nolint:forbidigo // Reach the original deadline.
		synctest.Wait()
		if got := d.Store.Agent(a.ID); got.State != wire.AgentStateRunning {
			t.Fatalf("state at the old deadline = %s, want running", got.State)
		}

		time.Sleep(unpromptedQuiet / 2) //nolint:forbidigo // Reach the reset deadline.
		synctest.Wait()
		got := d.Store.Agent(a.ID)
		if got.State != wire.AgentStateFinished || got.EndedReason == nil || *got.EndedReason != wire.EndedReasonEndTurn ||
			got.Report == nil || got.Report.Message != "The build finished." {
			t.Fatalf("state = %s, reason = %v, report = %+v", got.State, got.EndedReason, got.Report)
		}
	})
}

func TestAStopEndsATurnTheRuntimeBegan(t *testing.T) {
	d, c, id, _ := backgroundBuild(t, "Run the build in the background, then wait for ")
	c.call(t, 2, "agents/stop", map[string]any{"agentID": id})
	waitFor(t, "the stop", func() bool {
		a := d.Store.Agent(id)
		return a.State == wire.AgentStateStopped && a.EndedReason != nil && *a.EndedReason == wire.EndedReasonCancelled
	})
}

// A call from the runtime before any word of its own cycle begins the turn too.
func TestAnAskerBeginsATurnForALiveRuntime(t *testing.T) {
	d, c, id, release := backgroundBuild(t, "Run the build in the background, then wait for ")
	l := d.live(id)
	if !l.leaveUnprompted() {
		t.Fatal("no turn of its own")
	}
	if _, err := d.asker(id, "refused"); err != nil {
		t.Fatal(err)
	}
	if !l.leaveUnprompted() {
		t.Fatal("the call began no turn")
	}
	must(t, os.WriteFile(release, nil, 0o600))
	// The cycle's last words and result end a turn of their own: wait for it, so the
	// daemon writes nothing in its root as the test's folders go (#4568).
	c.until(t, "the runtime's own turn's end", ended(id, wire.AgentStateFinished))
}

// A stop that let go of the lock while session/cancel went ends only the turn it was for:
// the runtime can end that cycle and begin another before the stop goes on (#9721).
func TestALateStopLeavesANewerTurnTheRuntimeBegan(t *testing.T) {
	hooks := testHooksOf(t)
	d, err := newWith(t.Context(), t.TempDir(), hooks.options())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	l := &live{d: d, id: a.ID, session: &acp.Session{}}
	l.Update(sdk.SessionNotification{Update: sdk.UpdateAgentMessageText("The build finished.")})
	l.mu.Lock()
	stopped := l.turnSeq
	l.mu.Unlock()
	l.cycleEnded()
	l.Update(sdk.SessionNotification{Update: sdk.UpdateAgentMessageText("The tests ")})
	l.endUnpromptedTurn(stopped, wire.AgentStateStopped, wire.EndedReasonCancelled)
	if got := d.Store.Agent(a.ID); got.State != wire.AgentStateRunning {
		t.Fatalf("state = %s, want running: the stop ended a turn it was not for", got.State)
	}
	if !l.leaveUnprompted() {
		t.Fatal("the newer turn is gone")
	}
}
