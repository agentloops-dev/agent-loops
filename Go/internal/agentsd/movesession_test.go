package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// move_session (#3717): a session goes on on another machine with its id, labels and
// transcript, after its branch and its uncommitted changes; this machine lets it go.

// movingPair is two machines on one fake control plane: here, where the agents ask, and
// there, which takes the sendFolder steps. It records the steps.
func movingPair(t *testing.T) (here, there *Daemon, c *conn, steps func() []string) {
	t.Helper()
	return movingPairHeld(t, nil)
}

// movingPairHeld is movingPair whose moveIn step waits for hold to close, when not nil.
func movingPairHeld(t *testing.T, hold chan struct{}) (here, there *Daemon, c *conn, steps func() []string) {
	t.Helper()
	return movingPairWith(t, hold, false)
}

// movingPairWith is movingPairHeld whose moveIn, when lose, is made there and then answered
// as the control plane answers for a machine that went quiet (#8043).
func movingPairWith(t *testing.T, hold chan struct{}, lose bool) (here, there *Daemon, c *conn, steps func() []string) {
	t.Helper()
	here, c = start(t, t.TempDir())
	t.Cleanup(here.Shutdown)
	there, _ = start(t, t.TempDir())
	t.Cleanup(there.Shutdown)
	var mu sync.Mutex
	var seen []string
	here.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		call, ok := params.(wire.MachineWorkspaceCall)
		b, _ := json.Marshal(call.Params)
		if !ok || call.Method != "machines/sendFolder" {
			return nil, &controllink.AskError{Code: -32010, Message: "Dragon Rider can’t ask that of the control plane."}
		}
		var s wire.MachineFolderSend
		mustUnmarshal(t, b, &s)
		var out wire.MachineFolderSent
		step := ""
		var err error
		switch {
		case s.State != nil:
			step = "state"
			var st wire.ReceiveState
			st, err = there.receiveState(*s.State)
			out.State = &st
		case s.Upload != nil:
			step = "upload"
			err = there.receiveUpload(*s.Upload)
		case s.Receive != nil:
			step = "receive"
			var f wire.FolderSummary
			f, err = there.receive(*s.Receive)
			out.Folder = &f
		case s.MoveResolve != nil:
			step = "moveResolve"
			resolved, resolveErr := there.moveResolve(*s.MoveResolve)
			out.MoveResolve, err = &resolved, resolveErr
		case s.MoveIn != nil:
			if hold != nil {
				<-hold
			}
			step = "moveIn"
			in := *s.MoveIn
			in.From.Machine = "mac"
			if err = there.moveIn(in); err == nil && lose {
				err = &Error{Code: wire.FailureHostOffline, Message: "pc did not answer."}
			}
		}
		mu.Lock()
		seen = append(seen, step)
		mu.Unlock()
		if err != nil {
			code, msg := errMessage(err)
			return nil, &controllink.AskError{Code: code, Message: msg}
		}
		r, _ := json.Marshal(out)
		return r, nil
	})
	return here, there, c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func TestMoveSessionTakesAHelperThereWithItsWork(t *testing.T) {
	t.Parallel()

	here, there, _, steps := movingPair(t)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "fix-login")
	must(t, os.WriteFile(filepath.Join(src, "login.go"), []byte("package login\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	sendGit(t, src, nil, "add", "-A")
	sendGit(t, src, nil, "commit", "-q", "-m", "login")
	must(t, os.WriteFile(filepath.Join(src, "notes.txt"), []byte("not committed\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	head := sendGit(t, src, nil, "rev-parse", "HEAD")
	lead := seeded(t, here, src, nil)
	title := "Fix login"
	helper := seeded(t, here, src, func(a *wire.Agent) {
		a.Title, a.StartedByAgent = &title, &lead.ID
		a.Labels = []wire.SessionLabel{{Value: "#3717", Owner: wire.SessionLabelOwnerAgent, AddedAt: now()}}
	})
	here.record(helper.ID, runtimeNote("What it did here."))
	here.record(helper.ID, wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "Fix the login page"}})
	m := appClient(t, here, lead.ID)
	m.post("initialize", map[string]any{}, 1)
	folder := filepath.Join(canonical(t.TempDir()), "app")
	args := map[string]any{"machine": "pc", "folder": folder, "session": string(helper.ID)}

	if text, isErr := m.tool(2, "move_session", args); isErr || !strings.HasPrefix(text, "Moved “Fix login” to pc, in "+folder+", with fix-login and its uncommitted changes (id "+string(helper.ID)+"). It waits there") {
		t.Fatal(text)
	}
	if got := strings.Join(steps(), ","); got != "state,state,upload,upload,receive,upload,moveIn" {
		t.Fatal(got)
	}

	// The work is there.
	if got := sendGit(t, folder, nil, "rev-parse", "HEAD"); got != head {
		t.Fatalf("there is at %s, not %s", got, head)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "notes.txt")); string(b) != "not committed\n" {
		t.Fatalf("notes.txt there: %q", b)
	}
	// The session is there, as it was, and goes on in that machine's root.
	if here.Store.Agent(helper.ID) != nil {
		t.Fatal("this machine still has it")
	}
	a := there.Store.Agent(helper.ID)
	if a == nil {
		t.Fatal("the machine there does not have it")
	}
	if store.FolderPath(a.Cwd) != folder || a.State != wire.AgentStateFinished || a.MadeInRoot == nil || *a.MadeInRoot != there.Store.RootID ||
		a.MovedFrom == nil || a.MovedFrom.Machine != "mac" || len(a.Labels) != 1 || a.Labels[0].Value != "#3717" || a.Title == nil || *a.Title != title {
		t.Fatalf("%+v", a)
	}
	if notes := runtimeNotes(there, a.ID); !slices.Contains(notes, "What it did here.") || !slices.Contains(notes, "Moved here from mac, into "+folder+".") {
		t.Fatal(notes)
	}
	if p := there.branchPreface(a); p == nil || !strings.Contains(*p, "This conversation goes on from mac") || !strings.Contains(*p, "Fix the login page") {
		t.Fatalf("preface: %q", *p)
	}
	// Its starter here still reaches it there.
	if s := here.thereNamed(lead.ID, string(helper.ID)); s == nil || s.Machine != "pc" {
		t.Fatalf("%+v", s)
	}
	if left, _ := os.ReadDir(here.outgoingFolder()); len(left) != 0 {
		t.Fatalf("left in Outgoing: %v", left)
	}

	// Not one of the lead's: refused before anything is asked.
	other := seeded(t, here, src, nil)
	if text, isErr := m.tool(3, "move_session", map[string]any{"machine": "pc", "folder": folder, "session": string(other.ID)}); !isErr ||
		!strings.Contains(text, "was not moved to pc: that is one of the person's own sessions.") || !strings.HasSuffix(text, "It stays here.") {
		t.Fatal(text)
	}
}

func TestMoveSessionMovesItselfWhenTheTurnEnds(t *testing.T) {
	t.Parallel()

	here, there, _, steps := movingPair(t)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "big-build")
	me := seeded(t, here, src, func(a *wire.Agent) {
		a.State, a.EndedReason = wire.AgentStateRunning, nil
		id := "runtime-conversation"
		a.RuntimeSessionID = &id
	})
	folder := filepath.Join(canonical(t.TempDir()), "app")
	m := appClient(t, here, me.ID)
	m.post("initialize", map[string]any{}, 1)
	inTurn(here, me.ID)
	if text, isErr := m.tool(2, "move_session", map[string]any{"machine": "pc", "folder": folder}); isErr || !strings.HasPrefix(text, "You move to pc when this turn ends") {
		t.Fatal(text)
	}
	if got := strings.Join(steps(), ","); got != "state" {
		t.Fatal(got)
	}
	// Taken back when the turn does not finish.
	here.afterTurnMachineMove(me.ID, wire.AgentStateStopped)
	if here.Store.Agent(me.ID) == nil || moveNotice(here, me.ID) == nil {
		t.Fatal(runtimeNotes(here, me.ID))
	}
	// Asked again, and made when it finishes: it carries on there in a conversation of its own.
	here.machineMoves.Store(me.ID, machineMove{machine: "pc", folder: folder, asker: me.ID})
	here.change(me.ID, func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateFinished, reason(wire.EndedReasonEndTurn) })
	here.afterTurnMachineMove(me.ID, wire.AgentStateFinished)
	waitFor(t, "the move", func() bool {
		return there.Store.Agent(me.ID) != nil && here.Store.Agent(me.ID) == nil
	})
	a := there.Store.Agent(me.ID)
	if a.RuntimeSessionID != nil && *a.RuntimeSessionID == "runtime-conversation" {
		t.Fatal("the runtime's conversation id came along")
	}
	if a.MovedFrom == nil || a.MovedFrom.Machine != "mac" {
		t.Fatalf("%+v", a.MovedFrom)
	}
	carried := func(s string) bool {
		return strings.HasPrefix(s, "You have moved to this machine") && strings.Contains(s, "on the branch big-build") && strings.HasSuffix(s, carryOn)
	}
	if !slices.ContainsFunc(userMessages(there, me.ID), carried) && !slices.ContainsFunc(a.QueuedPrompts, func(q wire.QueuedPrompt) bool { return carried(q.Text) }) {
		t.Fatalf("no carry-on: %v %+v", userMessages(there, me.ID), a.QueuedPrompts)
	}
}

func moveNotice(d *Daemon, id wire.UUID) *wire.TranscriptEntryKindNotice {
	return entryOf(d, id, func(k wire.TranscriptEntryKind) *wire.TranscriptEntryKindNotice { return k.Notice })
}

func TestMoveSessionRefusedAndFailedOnScratchHosts(t *testing.T) {
	here, there, c, steps := movingPair(t)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "scratch")
	me := seeded(t, here, src, func(a *wire.Agent) { a.Title = new("Scratch session") })
	client := appClient(t, here, me.ID)
	client.post("initialize", map[string]any{}, 1)
	const refusal = "“Scratch session” was not moved to pc: the folder on pc is an absolute path, such as /home/me/project, not relative. It stays here."
	if got, isErr := client.tool(2, "move_session", map[string]any{"machine": "pc", "folder": "relative"}); !isErr || got != refusal {
		t.Fatalf("refusal = %q (error %t)", got, isErr)
	}
	if moveNotice(here, me.ID) == nil || len(steps()) != 0 {
		t.Fatal("The refusal must show a notice without contacting the destination.")
	}

	folder := filepath.Join(canonical(t.TempDir()), "app")
	if got, isErr := client.tool(3, "move_session", map[string]any{"machine": "pc", "folder": folder}); isErr {
		t.Fatal(got)
	}
	// The destination runs out of capacity after the move is accepted.
	there.capMu.Lock()
	there.capLevel = wire.CapacityLevelFull
	there.capMu.Unlock()
	here.afterTurnMachineMove(me.ID, wire.AgentStateFinished)
	var outcome *wire.MoveNotification
	for outcome = nextMove(c, 5*time.Second); outcome != nil && !outcome.Finished; outcome = nextMove(c, 5*time.Second) {
	}
	if outcome == nil || outcome.Problem == nil {
		t.Fatal("The failed move did not publish a problem.")
	}
	problem := *outcome.Problem
	if !strings.HasPrefix(problem, "“Scratch session” was not moved to pc: ") ||
		!strings.Contains(problem, "at capacity") || !strings.HasSuffix(problem, ". It stays here.") {
		t.Fatal(problem)
	}
	waitFor(t, "the original session to get the failed move as a prompt", func() bool {
		a := here.Store.Agent(me.ID)
		return a != nil && (slices.Contains(userMessages(here, me.ID), problem) ||
			slices.ContainsFunc(a.QueuedPrompts, func(q wire.QueuedPrompt) bool { return q.Text == problem }))
	})
	if there.Store.Agent(me.ID) != nil || !slices.Contains(steps(), "moveIn") {
		t.Fatal("The destination must refuse the transfer without restoring the session.")
	}
}

// Move to Machine… (#3790): the person moves a session with agents/moveToMachine, and an archived session is refused.
// nextMove is the next move/changed c hears, or nil after wait.
func nextMove(c *conn, wait time.Duration) *wire.MoveNotification {
	deadline := time.After(wait)
	for {
		select {
		case line := <-c.out:
			var m message
			if json.Unmarshal([]byte(line), &m) != nil || m.Method != wire.NotifyMoveChanged.Name {
				continue
			}
			var n wire.MoveNotification
			if json.Unmarshal(m.Params, &n) != nil {
				continue
			}
			return &n
		case <-deadline:
			return nil
		}
	}
}

// moveWords is n with its problem's words, not the pointer (#6341).
func moveWords(n *wire.MoveNotification) string {
	if n.Problem == nil {
		return fmt.Sprintf("%+v", *n)
	}
	return fmt.Sprintf("%+v: %s", *n, *n.Problem)
}

// Move to Machine… answers once the move is checked (#4641): move/changed says how it goes,
// agents/moves finds it mid-move, a second move is refused, and the session stays here until
// that machine has it.
func TestPersonMovesASessionToAMachine(t *testing.T) {
	t.Parallel()

	hold := make(chan struct{})
	here, there, c, steps := movingPairHeld(t, hold)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "fix-login")
	must(t, os.WriteFile(filepath.Join(src, "notes.txt"), []byte("not committed\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	a := seeded(t, here, src, nil)
	folder := filepath.Join(canonical(t.TempDir()), "app")

	var answer wire.MoveToMachineAnswer
	if err := json.Unmarshal(c.call(t, 1, "agents/moveToMachine", map[string]any{"agentID": a.ID, "machine": "pc-id", "machineName": "pc", "folder": folder}), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Folder != folder || answer.CarriesOn {
		t.Fatalf("%+v", answer)
	}
	// The branch goes; the session waits for the machine to take it.
	var last *wire.MoveNotification
	for last == nil || !last.BranchSent {
		if last = nextMove(c, 10*time.Second); last == nil {
			t.Fatal("no move/changed")
		}
		if last.Finished || last.AgentID != a.ID || last.MachineName != "pc" || last.Folder != folder {
			t.Fatal(moveWords(last))
		}
	}
	if last.Total == 0 || last.Sent != last.Total {
		t.Fatalf("%+v", last)
	}
	if here.Store.Agent(a.ID) == nil {
		t.Fatal("gone from here before that machine has it")
	}
	var under []wire.MoveNotification
	mustUnmarshal(t, c.call(t, 4, "agents/moves", nil), &under)
	if len(under) != 1 || under[0].AgentID != a.ID || !under[0].BranchSent {
		t.Fatalf("%+v", under)
	}
	if msg := c.callError(t, 5, "agents/moveToMachine", map[string]any{"agentID": a.ID, "machine": "pc-id", "machineName": "pc", "folder": folder}).Message; !strings.HasSuffix(msg, "is moving to pc already. It stays here.") {
		t.Fatal(msg)
	}
	close(hold)
	for last == nil || !last.Finished {
		if last = nextMove(c, 10*time.Second); last == nil {
			t.Fatal("no finished move/changed")
		}
	}
	if last.Problem != nil {
		t.Fatal(*last.Problem)
	}
	if got := strings.Join(steps(), ","); got != "state,state,upload,upload,receive,upload,moveIn" {
		t.Fatal(got)
	}
	if here.Store.Agent(a.ID) != nil || there.Store.Agent(a.ID) == nil {
		t.Fatal("the session did not move")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "notes.txt")); string(b) != "not committed\n" {
		t.Fatalf("notes.txt there: %q", b)
	}
	mustUnmarshal(t, c.call(t, 6, "agents/moves", nil), &under)
	if len(under) != 0 {
		t.Fatalf("still under way: %+v", under)
	}

	// No folder, and none of the project's there: the person is asked for one, by the machine's name.
	other := seeded(t, here, src, nil)
	if msg := c.callError(t, 3, "agents/moveToMachine", map[string]any{"agentID": other.ID, "machine": "7d4aih78", "machineName": "Workstation"}).Message; msg !=
		quotedTitle(other.Title)+" was not moved to Workstation: this project has no one folder on Workstation. Give the folder there, as an absolute path. It stays here." {
		t.Fatal(msg)
	}

	archived := seeded(t, here, src, func(a *wire.Agent) {
		r := wire.AgentArchivedReasonByUser
		a.State, a.ArchivedReason = wire.AgentStateArchived, &r
	})
	before := len(steps())
	if msg := c.callError(t, 2, "agents/moveToMachine", map[string]any{"agentID": archived.ID, "machine": "pc", "folder": folder}).Message; !strings.HasSuffix(msg, "is archived. Unarchive it first. It stays here.") {
		t.Fatal(msg)
	}
	if len(steps()) != before {
		t.Fatal(steps())
	}
	checkSessionCheckoutRegistration(t, there, folder)
}

func checkSessionCheckoutRegistration(t *testing.T, d *Daemon, folder string) {
	t.Helper()
	if len(d.Store.Folders()) != 0 || len(d.folders(true)) != 0 || len(d.folderPaths()) != 0 {
		t.Fatal("the session checkout appeared in the folder list")
	}
	if _, ok := d.summaryFor(folder); ok {
		t.Fatal("the session checkout has a folder summary")
	}
	if len(d.joined().Folders) != 0 || projectOfFolder(folder) != "" {
		t.Fatal("the session checkout joined a project")
	}

	// An explicit add still registers the checkout and gives it a project.
	added, err := d.addFolder(store.FolderURL(folder))
	must(t, err)
	if len(d.Store.Folders()) != 1 || len(d.folders(true)) != 1 ||
		len(d.folderPaths()) != 1 || len(d.joined().Folders) != 1 || projectOfFolder(folder) == "" {
		t.Fatalf("the explicit add did not register the checkout: %+v", added)
	}
}

// A prompt while a session moves would start it here while the machine there starts it too
// (#8166, the model's MoveRunsTwice): agents/prompt and message_session are refused with
// where it goes, until the move ends.
func TestPromptWhileMovingIsRefused(t *testing.T) {
	t.Parallel()

	hold := make(chan struct{})
	here, there, c, _ := movingPairHeld(t, hold)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "fix-login")
	title := "Fix the login"
	a := seeded(t, here, src, func(a *wire.Agent) { a.Title = &title })
	lead := seeded(t, here, src, func(a *wire.Agent) { l := "Lead"; a.Title = &l })
	folder := filepath.Join(canonical(t.TempDir()), "app")

	c.call(t, 1, "agents/moveToMachine", map[string]any{"agentID": a.ID, "machine": "pc-id", "machineName": "pc", "folder": folder})
	var last *wire.MoveNotification
	for last == nil || !last.BranchSent {
		if last = nextMove(c, 10*time.Second); last == nil {
			t.Fatal("no move/changed")
		}
		if last.Finished {
			t.Fatal(moveWords(last))
		}
	}
	want := "“Fix the login” is moving to pc. Send this to it there once it has arrived."
	if msg := c.callError(t, 2, "agents/prompt", map[string]any{"agentID": a.ID, "text": "and the tests", "from": "person"}).Message; msg != want {
		t.Fatal(msg)
	}
	m := appClient(t, here, lead.ID)
	m.post("initialize", map[string]any{}, 3)
	if text, isErr := m.tool(4, "message_session", map[string]any{"to": string(a.ID), "message": "Run the tests too"}); !isErr || text != "Nothing was sent: "+want {
		t.Fatal(text)
	}
	if got := here.Store.Agent(a.ID); got == nil || len(got.QueuedPrompts) != 0 || inFlight(got.State) {
		t.Fatalf("%+v", got)
	}
	close(hold)
	for last == nil || !last.Finished {
		if last = nextMove(c, 10*time.Second); last == nil {
			t.Fatal("no finished move/changed")
		}
	}
	if last.Problem != nil || here.Store.Agent(a.ID) != nil || there.Store.Agent(a.ID) == nil {
		t.Fatal(moveWords(last))
	}
}

func TestSessionMoveResolveFencesLateArrival(t *testing.T) {
	t.Parallel()

	here, there, _, _ := movingPair(t)
	folder := repo(t)
	a := seeded(t, here, folder, nil)
	up, err := here.exportForMove(&a, "pc", a)
	must(t, err)

	check := wire.SessionMoveResolve{AgentID: a.ID, Upload: up}
	for range 2 {
		got, err := there.moveResolve(check)
		must(t, err)
		if got.Arrived == nil || *got.Arrived {
			t.Fatalf("expected a confirmed cancellation, got %+v", got)
		}
	}
	in := wire.SessionMoveIn{Upload: up, Folder: folder, From: wire.StartedFrom{Machine: "mac"}}
	if err := there.moveIn(in); err == nil {
		t.Fatal("the late move restored the cancelled upload")
	}
	if here.Store.Agent(a.ID) == nil || there.Store.Agent(a.ID) != nil {
		t.Fatal("the source must keep the only copy")
	}
}

func TestSessionMoveMarkBlocksPromptsAfterRestart(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	here, _ := start(t, root)
	a := seeded(t, here, repo(t), nil)
	must(t, here.saveMachineMove(a.ID, &pendingMachineMove{Machine: "pc-id", Name: "pc", Upload: a.ID}))
	here.Shutdown()

	again, c := start(t, root)
	moves := again.movesUnderWay()
	if len(moves) != 1 || moves[0].AgentID != a.ID || moves[0].MachineName != "pc" {
		t.Fatalf("move guard missing after restart: %+v", moves)
	}
	err := c.callError(t, 1, "agents/prompt", map[string]any{"agentID": a.ID, "text": "continue", "from": "person"})
	if !strings.Contains(err.Message, "is moving to pc") {
		t.Fatal(err)
	}
}
