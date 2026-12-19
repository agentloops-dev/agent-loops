package agentsd

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The card-race traces of specs/9309-card-races/model (#9309). Each drives the real daemon
// through one race and logs the record after each step: the session's state, whether the
// card is live (in l.pending or l.elicitations), its request and whether the daemon holds
// its call, and the answers the transcript keeps. validate-trace.sh replays the rows against
// CardTrace.tla. Test hooks, not sleeps, order the steps.

type cardTrace struct {
	t        *testing.T
	scenario string
}

// record logs one row for card id of agent's session: a permission (perm) or a form.
func (tr cardTrace) record(d *Daemon, agent, id wire.UUID, perm bool, op string) {
	tr.t.Helper()
	states := map[wire.AgentState]string{wire.AgentStateRunning: "running",
		wire.AgentStateWaitingOnUser: "waiting", wire.AgentStateStopped: "stopped"}
	st, ok := states[d.Store.Agent(agent).State]
	if !ok {
		tr.t.Fatalf("%s: the session is %s, which the model has not", op, d.Store.Agent(agent).State)
	}
	l := d.live(agent)
	l.mu.Lock()
	live := l.pending[id] != nil
	if !perm {
		live = l.elicitations[id] != nil
	}
	l.mu.Unlock()
	rec := "none"
	if r := d.request(id); r != nil {
		rec = map[wire.RequestState]string{wire.RequestStateOpen: "open",
			wire.RequestStateAnswered: "answered", wire.RequestStateDropped: "dropped"}[r.State]
	}
	answers := 0
	entries, _, _ := d.Store.Transcript(agent, 0)
	for i := range entries {
		// A withdraw or a stop is recorded as a form closed: no answer.
		k := &entries[i].Kind
		if k.PermissionAnswered != nil || k.ElicitationAnswered != nil && k.ElicitationAnswered.ID == id &&
			k.ElicitationAnswered.Summary != outcomeSummary(wire.AnswerElicitationRequestActionCancel) {
			answers++
		}
	}
	tr.t.Log("TLC row " + tr.scenario + " [op |-> " + strconv.Quote(op) + ", id |-> 1, st |-> " + strconv.Quote(st) +
		", live |-> " + tlaBool(live) + ", rec |-> " + strconv.Quote(rec) + ", held |-> " + tlaBool(d.heldForm(id)) +
		", answers |-> " + strconv.Itoa(answers) + "]")
}

// TestCardStopTrace (#6367): a permission card, Stop, and the card's wake held in
// permissionLetGo until the runtime has ended the stopped turn, the same as
// TestAPermissionCardLetGoAfterTheStopLeavesItStopped. The late move leaves it stopped.
func TestCardStopTrace(t *testing.T) {
	fakeRuntimes(t)
	tr := cardTrace{t, "stop"}
	k := cardKinds[0]
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	one := listen(t, d)
	var agent wire.UUID
	if err := json.Unmarshal(c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "Please ask, and end at once on a stop"}), &agent); err != nil {
		t.Fatal(err)
	}
	card := k.shown(t, agent, nil, one)
	tr.record(d, agent, card, true, "show")
	held, moved := make(chan func(), 1), make(chan struct{})
	hold := func(l *live, move func()) {
		if l.id != agent {
			move()
			return
		}
		held <- move
		<-moved
	}
	permissionLetGo.Store(&hold)
	t.Cleanup(func() { permissionLetGo.CompareAndSwap(&hold, nil) })
	c.call(t, 2, "agents/stop", map[string]any{"agentID": agent})
	var move func()
	select {
	case move = <-held:
	case <-afterLimit(t):
		waitFailed(t, "the card was never let go")
	}
	waitFor(t, "stopped", func() bool { return d.Store.Agent(agent).State == wire.AgentStateStopped })
	tr.record(d, agent, card, true, "end")
	move()
	close(moved)
	tr.record(d, agent, card, true, "move")
}

// TestCardLateAskTrace (#9724): the stop comes, and the runtime ends its turn, after the
// permission's card went into l.pending and before it is said, the same as
// TestAPermissionSaidAfterTheStopLeavesItStopped. The card said then leaves it stopped.
func TestCardLateAskTrace(t *testing.T) {
	fakeRuntimes(t)
	tr := cardTrace{t, "late"}
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	steps, release := permissionSteps(t, d, "registered", "said")
	held, moved := permissionsLetGo(t, d)
	var agent wire.UUID
	if err := json.Unmarshal(c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "Please ask, and end at once on a stop"}), &agent); err != nil {
		t.Fatal(err)
	}
	awaitPermissionStep(t, steps, "registered")
	pending := d.pendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("the daemon waits on %d cards", len(pending))
	}
	card := pending[0].ID
	tr.record(d, agent, card, true, "register")
	c.call(t, 2, "agents/stop", map[string]any{"agentID": agent})
	waitFor(t, "stopped", func() bool { return d.Store.Agent(agent).State == wire.AgentStateStopped })
	tr.record(d, agent, card, true, "end")
	release()
	awaitPermissionStep(t, steps, "said")
	tr.record(d, agent, card, true, "show")
	release()
	var move func()
	select {
	case move = <-held:
	case <-afterLimit(t):
		waitFailed(t, "the card was never let go")
	}
	tr.record(d, agent, card, true, "wake")
	move()
	moved()
	tr.record(d, agent, card, true, "move")
}

// TestCardStopFirstTrace (#9724): the stop comes, and the runtime ends its turn, before the
// permission's card goes into l.pending, the same as
// TestAPermissionAskedBeforeTheStopGetsNoCard. The stop answers it: no card.
func TestCardStopFirstTrace(t *testing.T) {
	fakeRuntimes(t)
	tr := cardTrace{t, "first"}
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	steps, register := permissionSteps(t, d, "asked")
	var agent wire.UUID
	if err := json.Unmarshal(c.call(t, 1, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + t.TempDir(),
		"prompt": "Please ask, and end at once on a stop"}), &agent); err != nil {
		t.Fatal(err)
	}
	awaitPermissionStep(t, steps, "asked")
	// The card has no id on the daemon yet, and gets none: the rows are of a card not there.
	card := store.NewUUID()
	c.call(t, 2, "agents/stop", map[string]any{"agentID": agent})
	waitFor(t, "stopped", func() bool { return d.Store.Agent(agent).State == wire.AgentStateStopped })
	tr.record(d, agent, card, true, "end")
	register()
	awaitPermissionStep(t, steps, "refused")
	if left := d.pendingPermissions(); len(left) != 0 {
		t.Fatalf("the stopped agent still asks: %+v", left)
	}
	tr.record(d, agent, card, true, "refuse")
}

// TestCardTwoAnswersTrace (#6475): two clients answer one form. The first takes it and is
// held in formTaken before it ends the request; the second comes then and is refused, not
// taken for a lost form's answer. The first then ends it: one answer.
func TestCardTwoAnswersTrace(t *testing.T) {
	tr := cardTrace{t, "twice"}
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	agent := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil }).ID
	msg := "Which colour?"
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: agent, Message: &msg, AskedAt: now(),
		Mode: wire.ElicitationRequestMode{Form: &wire.ElicitationRequestModeForm{Value: wire.ElicitationSchema{}}}}
	l := d.live(agent)
	pe := l.showForm(&req)
	tr.record(d, agent, req.ID, false, "show")
	taken, release := make(chan struct{}), make(chan struct{})
	hold := func(hl *live, id wire.UUID) {
		if id != req.ID {
			return
		}
		close(taken)
		<-release
	}
	formTaken.Store(&hold)
	t.Cleanup(func() { formTaken.CompareAndSwap(&hold, nil) })
	first := make(chan error, 1)
	go func() {
		first <- d.answerElicitation(wire.AnswerElicitationRequest{RequestID: req.ID, Action: wire.AnswerElicitationRequestActionAccept})
	}()
	select {
	case <-taken:
	case <-afterLimit(t):
		waitFailed(t, "the first answer never took the form")
	}
	tr.record(d, agent, req.ID, false, "take")
	if err := d.answerElicitation(wire.AnswerElicitationRequest{RequestID: req.ID, Action: wire.AnswerElicitationRequestActionDecline}); err == nil {
		t.Fatal("the second answer was taken")
	}
	tr.record(d, agent, req.ID, false, "answer")
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if r := <-pe.reply; r.action != wire.AnswerElicitationRequestActionAccept {
		t.Fatalf("the runtime heard %+v", r)
	}
	tr.record(d, agent, req.ID, false, "finish")
}

// TestCardWithdrawTrace (#6832): the runtime withdraws its form before the form is said,
// the same as TestACompleteBeforeTheFormIsSaidWaitsForIt. showForm says it, then takes it down.
func TestCardWithdrawTrace(t *testing.T) {
	tr := cardTrace{t, "withdraw"}
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	agent := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil }).ID
	e1 := "e1"
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: agent, ElicitationID: &e1, AskedAt: now(),
		Mode: wire.ElicitationRequestMode{Form: &wire.ElicitationRequestModeForm{Value: wire.ElicitationSchema{}}}}
	l := d.live(agent)
	l.ElicitationComplete(e1)
	tr.record(d, agent, req.ID, false, "withdraw")
	pe := l.showForm(&req)
	if r := <-pe.reply; r.action != wire.AnswerElicitationRequestActionCancel {
		t.Fatalf("the runtime heard %+v", r)
	}
	tr.record(d, agent, req.ID, false, "down")
}
