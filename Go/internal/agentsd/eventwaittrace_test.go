package agentsd

import (
	"strconv"
	"sync"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The event-wait traces of specs/042-events-and-waiting/model (#8040). Each runs the real
// functions in an order that the daemon's goroutines can take, with no sleep or signal:
// logEvent is raiseEnveloped's half before matchWaits, a copied record is matchWaits'
// snapshot, and waitDeadlinesPassed is the wait timer's work at a clock past the deadline.
// The runtime attaches only when the trace is over, so each row sees the record's queue
// as it is. validate-trace.sh checks the logged rows with TLC.

// TestEventWaitRaceTrace: a deadline ends the wait between matchWaits' snapshot and its
// write, and the match still wakes the agent (#8156).
func TestEventWaitRaceTrace(t *testing.T) {
	tr := newEventWaitTrace(t, "race")
	d, _ := start(t, t.TempDir())
	tr.seed(d)
	e := tr.raise(d)
	snap := *d.Store.Agent(tr.agent)
	tr.record(d, "MatchRead")
	tr.pastDeadline()
	d.waitDeadlinesPassed()
	tr.record(d, "DeadlineWrite")
	d.wakeWait(snap, snap.EventWait, e, "")
	tr.record(d, "MatchWrite")
	turns := tr.deliver(d)
	// #8156: two turns, a time-out and a match, for one wait. When it is fixed, one.
	if turns != 2 {
		t.Fatalf("expected the two turns of #8156, got %d: %q", turns, tr.deliveries)
	}
}

// TestEventWaitRestartTrace: the host stops after the event is in the log and before
// matchWaits, and the restarted host leaves the wait open until its deadline (#8157).
func TestEventWaitRestartTrace(t *testing.T) {
	tr := newEventWaitTrace(t, "restart")
	root := t.TempDir()
	d, _ := start(t, root)
	tr.seed(d)
	tr.raise(d)
	d.Shutdown()
	tr.record(d, "Crash")
	restarted, _ := start(t, root)
	tr.record(restarted, "Reload")
	tr.pastDeadline()
	restarted.waitDeadlinesPassed()
	tr.record(restarted, "DeadlineWrite")
	// #8157: the one turn is the time-out, not the event. When it is fixed, the event.
	if turns := tr.deliver(restarted); turns != 1 {
		t.Fatalf("expected one turn, got %d: %q", turns, tr.deliveries)
	}
}

type eventWaitTrace struct {
	t        *testing.T
	scenario string
	agent    wire.UUID
	wait     wire.UUID
	release  chan struct{}
	once     sync.Once
	// queued is the app prompts the last row saw: the turns that deliver waits for.
	queued int

	mu         sync.Mutex
	deliveries []string
}

func newEventWaitTrace(t *testing.T, scenario string) *eventWaitTrace {
	fakeRuntimes(t)
	tr := &eventWaitTrace{t: t, scenario: scenario, release: make(chan struct{})}
	t.Cleanup(tr.letRun)
	testHooksOf(t).change(func(h *testHooks) {
		h.opts.attach = func(l acp.Launch) (acp.Attached, error) {
			<-tr.release
			return attachObservedFakeRuntime(l, tr.observePrompt)
		}
	})
	prev := setNowFunc(time.Now)
	t.Cleanup(func() { setNowFunc(prev) })
	return tr
}

func (tr *eventWaitTrace) letRun() { tr.once.Do(func() { close(tr.release) }) }

func (tr *eventWaitTrace) observePrompt(p sdk.PromptRequest) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	text, _ := fakePromptWords(p.Prompt)
	tr.deliveries = append(tr.deliveries, text)
}

// seed gives an agent whose turn has ended an open wait on machine.woke, as a call whose
// hold was reached leaves it.
func (tr *eventWaitTrace) seed(d *Daemon) {
	tr.agent = seeded(tr.t, d, tr.t.TempDir(), nil).ID
	d.eventMu.Lock()
	from := d.eventHead()
	d.eventMu.Unlock()
	w := newEventWait(from, now(), 30, []waitPattern{{name: "machine.woke"}}, nil, mcpWaitCheck{})
	tr.wait = w.ID
	d.change(tr.agent, func(a *wire.Agent) { a.EventWait = &w })
	tr.record(d, "Init")
}

func (tr *eventWaitTrace) raise(d *Daemon) wire.Event {
	e, _ := d.logEvent(wire.EventDraft{Name: "machine.woke", At: now(), Scope: macScope(), Sentence: "woke",
		Details: map[string]string{}}, nil, nil)
	tr.record(d, "Raise")
	return e
}

// pastDeadline moves the clock an hour on: the wait's 30 minutes have passed.
func (tr *eventWaitTrace) pastDeadline() {
	later := time.Now().Add(time.Hour)
	setNowFunc(func() time.Time { return later })
}

// deliver lets the runtime attach and is how many turns the queue gave it: it waits for a
// turn for each prompt the last row saw, then for the last turn's end.
func (tr *eventWaitTrace) deliver(d *Daemon) int {
	tr.letRun()
	waitFor(tr.t, "the queued wakes sent", func() bool {
		tr.mu.Lock()
		sent := len(tr.deliveries)
		tr.mu.Unlock()
		a := d.Store.Agent(tr.agent)
		return sent >= tr.queued && a != nil && len(a.QueuedPrompts) == 0 && a.State == wire.AgentStateFinished
	})
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.t.Logf("%s turns=%q", tr.scenario, tr.deliveries)
	return len(tr.deliveries)
}

func (tr *eventWaitTrace) record(d *Daemon, action string) {
	tr.t.Helper()
	a := d.Store.Agent(tr.agent)
	state := "none"
	if w := a.EventWait; w != nil {
		if w.ID != tr.wait {
			tr.t.Fatalf("wait changed identity: %s -> %s", tr.wait, w.ID)
		}
		switch {
		case w.Ending == nil:
			state = "open"
		case w.Ending.Matched != nil:
			state = "matched"
		case w.Ending.TimedOut != nil:
			state = "timedOut"
		default:
			tr.t.Fatalf("unexpected ending: %+v", w.Ending)
		}
	}
	logged := 0
	d.eventMu.Lock()
	for _, e := range d.eventList {
		if e.Name == "machine.woke" {
			logged++
		}
	}
	d.eventMu.Unlock()
	queued := 0
	for _, q := range a.QueuedPrompts {
		if q.From == wire.PromptOriginApp {
			queued++
		}
	}
	tr.queued = queued
	tr.t.Logf("%s %s agent=%s wait=%s state=%s logged=%d queued=%v", tr.scenario, action, tr.agent, tr.wait, state, logged, a.QueuedPrompts)
	tr.t.Log("TLC row " + tr.scenario + " [action |-> " + strconv.Quote(action) + ", waitState |-> " + strconv.Quote(state) +
		", logged |-> " + strconv.Itoa(logged) + ", queued |-> " + strconv.Itoa(queued) + "]")
}
