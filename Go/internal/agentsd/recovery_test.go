package agentsd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports DaemonTests' restart cases: an agent found working is said to have stopped and is
// picked back up in its own conversation; one cut off three times is left; one copied in
// from another set-up is never run; a conversation the runtime lost goes on in a new one.

func leftWorking(t *testing.T, root string, state wire.AgentState, session string, edit func(a *wire.Agent)) wire.UUID {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(t.TempDir()), State: state,
		AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{}, MadeInRoot: &s.RootID,
		StartOptions: wire.StartOptions{Values: map[string]wire.JSONValue{}, ExtraArguments: []string{}}, CreatedAt: now(), LastActivityAt: now()}
	if session != "" {
		a.RuntimeSessionID = &session
	}
	if edit != nil {
		edit(&a)
	}
	if err := s.Save(a); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func notes(d *Daemon, id wire.UUID) []string {
	entries, _, _ := d.Store.Transcript(id, 0)
	var out []string
	for i := range entries {
		e := &entries[i]
		if e.Kind.RuntimeNote != nil {
			out = append(out, e.Kind.RuntimeNote.Value)
		}
		// A Stopped by a policy card's words are its line in the chat (#2957, FR-025).
		if e.Kind.PolicyStopped != nil {
			out = append(out, e.Kind.PolicyStopped.Value.Words)
		}
	}
	return out
}

func TestAnAgentFoundWorkingIsPickedBackUpAndToldWhy(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	id := leftWorking(t, root, wire.AgentStateWaitingOnUser, "fake-session", nil)
	d, c := start(t, root)
	defer d.Shutdown()
	a := d.Store.Agent(id)
	if a.State != wire.AgentStateStopped || *a.EndedReason != wire.EndedReasonDaemonGone {
		t.Fatalf("%s", a.State)
	}
	d.PickUpAfterRestart()
	c.until(t, "resuming", func(method string, _ json.RawMessage) bool { return method == "agent/resuming" })
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	got := strings.Join(notes(d, id), " | ")
	want := questionWentUnanswered + " | This agent was working when the daemon stopped, so it stopped too. | Starting Claude… | Picked the conversation back up."
	if got != want {
		t.Fatalf("notes\n got %s\nwant %s", got, want)
	}
	if m := userMessages(d, id); len(m) != 1 || !strings.HasPrefix(m[0], "(The app restarted while you were waiting for an answer") {
		t.Fatalf("%q", m)
	}
	if a := d.Store.Agent(id); a.RestartPickUps != nil || *a.RuntimeSessionID != "fake-session" {
		t.Fatalf("%+v %v", a.RestartPickUps, *a.RuntimeSessionID)
	}
	waitFor(t, "it left the queue of agents coming back", func() bool { return len(d.resumingNow()) == 0 })
}

// A session cut off in a wait asked nothing (#8436): it is told it was waiting on an event,
// whether that was caught up, and to check and wait again; no question went unanswered.
func TestAnAgentCutOffInAWaitIsNotToldItsQuestionWent(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	deadline := wire.DateOf(time.Now().Add(time.Hour))
	id := leftWorking(t, root, wire.AgentStateWaitingOnUser, "fake-session", func(a *wire.Agent) {
		a.EventWait = &wire.EventWait{ID: store.NewUUID(), Patterns: []wire.EventPattern{{Name: "pr.merged"}},
			Deadline: &deadline, Since: now()}
	})
	d, _ := start(t, root)
	defer d.Shutdown()
	d.PickUpAfterRestart()
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if got := strings.Join(notes(d, id), " | "); strings.Contains(got, questionWentUnanswered) {
		t.Fatal(got)
	}
	m := userMessages(d, id)
	if len(m) != 1 || !strings.HasPrefix(m[0], "(The app restarted while you were waiting for ") || strings.Contains(m[0], "question you had asked") ||
		!strings.Contains(m[0], "was caught up after the restart: pr.merged.") {
		t.Fatalf("%q", m)
	}
}

func TestTheRestartsWordsSayWhatTheAgentWasDoing(t *testing.T) {
	t.Parallel()

	open := &wire.Agent{EventWait: &wire.EventWait{Patterns: []wire.EventPattern{{Name: "pr.merged"}}}}
	missed := &wire.Agent{EventWait: &wire.EventWait{Patterns: []wire.EventPattern{{Name: "agent.finished"}}}}
	resume := store.NewUUID()
	ended := &wire.Agent{EventWait: &wire.EventWait{Patterns: []wire.EventPattern{{Name: "pr.merged"}},
		Ending: &wire.EventWaitEnding{TimedOut: &struct{}{}}, ResumePromptID: &resume},
		QueuedPrompts: []wire.QueuedPrompt{{ID: resume}}}
	woken := &wire.Agent{EventWait: &wire.EventWait{Patterns: []wire.EventPattern{{Name: "pr.merged"}},
		Ending: &wire.EventWaitEnding{TimedOut: &struct{}{}}, ResumePromptID: &resume}}
	for _, c := range []struct {
		name     string
		was      wire.AgentState
		a        *wire.Agent
		has, not []string
	}{
		{"starting", wire.AgentStateStarting, open, []string{"before this conversation had begun"}, []string{"waiting for"}},
		{"question", wire.AgentStateWaitingOnUser, &wire.Agent{}, []string{"waiting for an answer", "the question you had asked went with it"}, nil},
		{"working", wire.AgentStateRunning, &wire.Agent{}, []string{"while you were working"}, []string{"question"}},
		{"wait caught up", wire.AgentStateWaitingOnUser, open,
			[]string{"waiting for ", "You had asked no question", "was caught up after the restart: pr.merged.", "The wait is still open", "wait again with wait_for_event"},
			[]string{"waiting for an answer", "went with it"}},
		{"wait in its call", wire.AgentStateRunning, missed,
			[]string{"You had asked no question", "may be missing: agent.finished.", "The wait is still open"}, []string{"caught up"}},
		{"wait ended over the restart", wire.AgentStateWaitingOnUser, ended, []string{"The wait has ended: the next message says how."}, []string{"went with it"}},
		{"wait woken before", wire.AgentStateRunning, woken, []string{"while you were working"}, []string{"wait"}},
	} {
		got := wordsAboutTheRestart(c.was, c.a)
		for _, h := range c.has {
			if !strings.Contains(got, h) {
				t.Errorf("%s: no %q in %s", c.name, h, got)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: %q in %s", c.name, n, got)
			}
		}
	}
}

// The fresh process a reconnect relaunches hands back its own mode first (here,
// "default"); the daemon re-pushes the agent's saved mode ("plan") right after, and the
// mode pill must show that, not the runtime's own default (#3082).
func TestAReconnectKeepsTheSavedModeNotTheRuntimesOwn(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	dir := filepath.Join(t.TempDir(), "reconnecting")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mode, _ := json.Marshal("plan")
	id := leftWorking(t, root, wire.AgentStateWaitingOnUser, "fake-session", func(a *wire.Agent) {
		a.Cwd = store.FolderURL(dir)
		a.StartOptions.Values["mode"] = mode
	})
	d, _ := start(t, root)
	defer d.Shutdown()
	d.PickUpAfterRestart()
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	a := d.Store.Agent(id)
	if o := modeOption(a.AdvertisedOptions); o == nil || string(o.CurrentValue) != `"plan"` {
		t.Fatalf("mode after reconnect: %+v", o)
	}
}

func TestAConversationTheRuntimeLostGoesOnInANewOne(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	id := leftWorking(t, root, wire.AgentStateRunning, "gone-session", nil)
	d, _ := start(t, root)
	defer d.Shutdown()
	d.PickUpAfterRestart()
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if n := strings.Join(notes(d, id), " | "); !strings.Contains(n, "Claude no longer has this conversation. Carrying on in a new one; everything above is kept.") {
		t.Fatal(n)
	}
	if a := d.Store.Agent(id); *a.RuntimeSessionID != "fake-session" {
		t.Fatal(*a.RuntimeSessionID)
	}
}

func TestOneCutOffThreeTimesAndOneCopiedInAreLeft(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	three := int64(3)
	looping := leftWorking(t, root, wire.AgentStateRunning, "fake-session", func(a *wire.Agent) { a.RestartPickUps = &three })
	other := "another-root"
	copied := leftWorking(t, root, wire.AgentStateRunning, "fake-session", func(a *wire.Agent) { a.MadeInRoot = &other })
	d, _ := start(t, root)
	defer d.Shutdown()
	if n := notes(d, looping); len(n) != 2 || !strings.HasPrefix(n[1], "Not picked back up: the app stopped 3 times in a row") {
		t.Fatalf("%q", n)
	}
	if a := d.Store.Agent(copied); a.State != wire.AgentStateStopped || *a.EndedReason != wire.EndedReasonImported {
		t.Fatalf("%s %v", a.State, a.EndedReason)
	}
	d.resumeMu.Lock()
	n := len(d.interrupted)
	d.resumeMu.Unlock()
	if n != 0 {
		t.Fatalf("%d to pick up", n)
	}
}

// A run of restarts that each come after the picked-up turn began does not leave the agent
// alone (#8435): the turn's beginning clears the count, so the fourth start picks it up too.
func TestRestartsAfterThePickedUpTurnBeganStillPickItUp(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	id := leftWorking(t, root, wire.AgentStateRunning, "fake-session", nil)
	for round := 1; round <= pickUpsBeforeLeavingAlone+1; round++ {
		d, _ := start(t, root)
		seen := make(chan int64, 1)
		d.turnGoesRunning = func(turn wire.UUID) {
			if turn == id {
				if a := d.Store.Agent(id); a != nil {
					select {
					case seen <- pickUps(a):
					default:
					}
				}
			}
		}
		d.PickUpAfterRestart()
		var count int64
		select {
		case count = <-seen:
		case <-afterLimit(t):
			t.Fatalf("restart %d: not picked up: %q", round, notes(d, id))
		}
		if count != 0 {
			t.Fatalf("restart %d: count %d as the turn began, want 0", round, count)
		}
		waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
		d.Shutdown()
		// The app stops while that turn runs: the store as a crash then leaves it.
		s, err := store.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		a := *s.Agent(id)
		a.State, a.EndedReason, a.RestartPickUps = wire.AgentStateRunning, nil, &count
		if err := s.Save(a); err != nil {
			t.Fatal(err)
		}
	}
}

// A clean stop (an update) cuts a working agent off: the next start picks it up, as after a
// crash, and the stop is not said to be somebody's (#1605).
func TestAnAgentACleanStopCutOffIsPickedBackUp(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	first, c := start(t, root)
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "wait for me"}), &id)
	c.until(t, "running", ended(id, wire.AgentStateRunning))
	first.Shutdown()
	if a := first.Store.Agent(id); a.State != wire.AgentStateStopped || a.EndedReason == nil || *a.EndedReason != wire.EndedReasonDaemonGone {
		t.Fatalf("%s %v %q", a.State, endedAs(a.EndedReason), notices(first, id))
	}

	d, _ := start(t, root)
	defer d.Shutdown()
	d.PickUpAfterRestart()
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if n := strings.Join(notes(d, id), " | "); !strings.Contains(n, "This agent was working when the daemon stopped, so it stopped too.") {
		t.Fatal(n)
	}
	if m := userMessages(d, id); len(m) != 2 || !strings.HasPrefix(m[1], "(The app restarted while you were working") {
		t.Fatalf("%q", m)
	}
	entries, _, _ := d.Store.Transcript(id, 0)
	gone := 0
	for _, e := range entries {
		if c := e.Kind.StateChanged; c != nil && c.Reason != nil && *c.Reason == wire.EndedReasonDaemonGone {
			gone++
		}
	}
	if gone != 1 {
		t.Fatalf("stopped with the daemon %d times, want once", gone)
	}
}

// A SIGTERM ends the daemon's context, and so every turn, before main calls Shutdown
// (#1822): the turn is still the daemon's going, alive.json lists it, and the next start
// picks it back up.
func TestAnAgentASignalCutOffIsPickedBackUp(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	ctx, signal := context.WithCancel(context.Background())
	first, c := startWith(t, ctx, root)
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "wait for me"}), &id)
	c.until(t, "running", ended(id, wire.AgentStateRunning))
	signal()
	// The turn ends on the signal, before Shutdown, as in main.
	waitFor(t, "stopped", func() bool { return first.Store.Agent(id).State == wire.AgentStateStopped })
	first.Shutdown()
	if a := first.Store.Agent(id); a.EndedReason == nil || *a.EndedReason != wire.EndedReasonDaemonGone {
		t.Fatalf("%s %v %q", a.State, endedAs(a.EndedReason), notices(first, id))
	}
	if alive := first.readAlive(); alive == nil || alive.CutOff[id] != wire.AgentStateRunning {
		t.Fatalf("alive.json: %+v", alive)
	}

	d, _ := start(t, root)
	defer d.Shutdown()
	d.PickUpAfterRestart()
	waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if m := userMessages(d, id); len(m) != 2 || !strings.HasPrefix(m[1], "(The app restarted while you were working") {
		t.Fatalf("%q", m)
	}
}

func TestCutOffAgentIsPickedUpAfterShutdownIsKilled(t *testing.T) {
	const child = "AGENTS_TEST_KILLED_SHUTDOWN_CHILD"
	fakeRuntimes(t)
	if os.Getenv(child) == "1" {
		root, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		ctx, signal := context.WithCancel(context.Background())
		defer signal()
		first, c := startWith(t, ctx, root)
		var id wire.UUID
		mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + root,
			"prompt": "wait for me"}), &id)
		c.until(t, "running", ended(id, wire.AgentStateRunning))
		release := make(chan struct{})
		if !first.goAfterTurn("blocked test job", func() { <-release }) {
			t.Fatal("could not start after-turn job")
		}
		signal()
		shutdownDone := make(chan struct{})
		go func() {
			defer close(shutdownDone)
			first.Shutdown()
		}()
		defer func() {
			close(release)
			<-shutdownDone
		}()
		<-first.shutdownBegun()
		waitFor(t, "cut off", func() bool { return stoppedWithTheDaemon(first.Store.Agent(id)) })
		fmt.Println("cut-off agent", id)
		<-shutdownDone
		t.Fatal("parent did not kill the scratch daemon")
	}

	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestCutOffAgentIsPickedUpAfterShutdownIsKilled$") //nolint:gosec // Run this test binary with a fixed test name.
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), child+"=1")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var id wire.UUID
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if value, ok := strings.CutPrefix(lines.Text(), "cut-off agent "); ok {
			id = wire.UUID(value)
			break
		}
		t.Log(lines.Text())
	}
	killErr := cmd.Process.Kill()
	waitErr := cmd.Wait()
	if id == "" || killErr != nil || waitErr == nil {
		t.Fatalf("scratch shutdown did not reach the kill point: agent=%q kill=%v wait=%v", id, killErr, waitErr)
	}

	d, _ := start(t, root)
	if d.interruptedCount() != 1 {
		t.Fatalf("cut-off agent %s is missing from the restart queue", id)
	}
	d.PickUpAfterRestart()
	waitFor(t, "picked-up agent finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if messages := userMessages(d, id); len(messages) != 2 || !strings.HasPrefix(messages[1], "(The app restarted while you were working") {
		t.Fatalf("messages: %q", messages)
	}
}

func TestCutOffWakeWithFinishedStateIsPickedUp(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	id := leftWorking(t, root, wire.AgentStateFinished, "fake-session", func(a *wire.Agent) {
		a.EndedReason = reason(wire.EndedReasonEndTurn)
	})
	first, _ := start(t, root)
	first.closeAfterTurns()
	// A wake was opening its runtime when shutdown cancelled it, before it could
	// record Running.
	first.end(first.live(id), wire.AgentStateStopped, wire.EndedReasonCancelled)
	first.Shutdown()

	d, _ := start(t, root)
	d.PickUpAfterRestart()
	waitFor(t, "picked-up wake finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	if messages := userMessages(d, id); len(messages) != 1 || !strings.HasPrefix(messages[0], "(The app restarted while you were working") {
		t.Fatalf("messages: %q", messages)
	}
}

// A start that dies after it found the agents to pick up, and before it picked them up,
// leaves them on alive.json for the next start, which picks them up with nothing said
// again (#4917). New without PickUpAfterRestart is that start: the host died as it began.
func TestAStartThatDiesBeforeThePickUpLeavesItToTheNext(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		left func(t *testing.T, root string) wire.UUID
	}{
		{"a crash", func(t *testing.T, root string) wire.UUID {
			return leftWorking(t, root, wire.AgentStateRunning, "fake-session", nil)
		}},
		{"a clean stop", func(t *testing.T, root string) wire.UUID {
			first, c := start(t, root)
			var id wire.UUID
			mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
				"prompt": "wait for me"}), &id)
			c.until(t, "running", ended(id, wire.AgentStateRunning))
			first.Shutdown()
			return id
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeRuntimes(t)
			root := t.TempDir()
			id := tc.left(t, root)
			for range 3 {
				died, _ := start(t, root)
				if alive := died.readAlive(); alive == nil || alive.PickUp[id] != wire.AgentStateRunning {
					t.Fatalf("alive.json after a start: %+v", alive)
				}
			}
			d, _ := start(t, root)
			defer d.Shutdown()
			d.PickUpAfterRestart()
			waitFor(t, "finished", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
			said := 0
			for _, n := range notes(d, id) {
				if n == "This agent was working when the daemon stopped, so it stopped too." {
					said++
				}
			}
			if said != 1 {
				t.Fatalf("told it stopped %d times, want once: %q", said, notes(d, id))
			}
			if m := userMessages(d, id); len(m) == 0 || !strings.HasPrefix(m[len(m)-1], "(The app restarted while you were working") {
				t.Fatalf("%q", m)
			}
			waitFor(t, "alive.json lists nothing to pick up", func() bool {
				alive := d.readAlive()
				return alive != nil && len(alive.PickUp) == 0 && len(alive.CutOff) == 0
			})
		})
	}
}

// endedAs is an ending reason for a failure's message, or "none".
func endedAs(r *wire.EndedReason) string {
	if r == nil {
		return "none"
	}
	return string(*r)
}

// notices is the titles of the notices in an agent's record.
func notices(d *Daemon, id wire.UUID) []string {
	entries, _, _ := d.Store.Transcript(id, 0)
	var out []string
	for i := range entries {
		if n := entries[i].Kind.Notice; n != nil {
			out = append(out, n.Value.Title)
		}
	}
	return out
}

// The write that takes a turn's words off the queue also moves the agent to Running
// (#8161): a host that stops right after it leaves an agent that startup recovery picks up.
// Before, the take left the agent Finished with an empty queue until a later write, and a
// stop between the two lost the words (a lease's grant ran out with no turn).
func TestTakingATurnsWordsLeavesTheAgentToPickUp(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	id := leftWorking(t, root, wire.AgentStateFinished, "fake-session", func(a *wire.Agent) {
		a.EndedReason = reason(wire.EndedReasonEndTurn)
	})
	d, _ := start(t, root)
	defer d.Shutdown()
	d.change(id, func(a *wire.Agent) {
		a.QueuedPrompts = []wire.QueuedPrompt{{ID: store.NewUUID(), Text: "The lease is yours.", From: wire.PromptOriginPerson}}
	})

	// The host stops here: after the take, before the turn's prompt reaches the runtime.
	if _, _, ok := d.live(id).takeTurnWords(); !ok {
		t.Fatal("not taken")
	}
	a := d.Store.Agent(id)
	if a.State != wire.AgentStateRunning || len(a.QueuedPrompts) != 0 {
		t.Fatalf("%s %+v", a.State, a.QueuedPrompts)
	}
	found := false
	for _, l := range d.recoverLeftWorking() {
		found = found || l.a.ID == id
	}
	if !found {
		t.Fatal("not picked up after a restart")
	}
}
