package agentsd

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The session-status traces of specs/8229-session-status/model (#8229). Each drives the real
// daemon through a session's life and logs the record after each step: its state, report,
// outcomeAsked, event wait, endedReason and continueWhenBack, and what Group(a) (the daemon's
// count, group.go) says. validate-trace.sh replays the rows against SessionTrace.tla.

// TestSessionStatusLifecycleTrace: a session starts, runs one turn, finishes and is archived.
func TestSessionStatusLifecycleTrace(t *testing.T) {
	tr := newSessionTrace(t, "lifecycle")
	d, c := start(t, t.TempDir())
	id := startAgent(t, c, 1, t.TempDir(), "hello")
	tr.record(d, id, "Start")
	tr.letRun()
	waitFor(t, "finished", func() bool {
		a := d.Store.Agent(id)
		return a != nil && a.State == wire.AgentStateFinished && len(a.QueuedPrompts) == 0
	})
	tr.record(d, id, "Finish")
	c.call(t, 2, "agents/archive", map[string]any{"agentID": id})
	waitFor(t, "archived", func() bool { return d.Store.Agent(id).State == wire.AgentStateArchived })
	tr.record(d, id, "Archive")
}

// TestSessionStatusAllowanceTrace: a turn spends the allowance, the chat waits for it, and
// the runtime marked available sends it on. The daemon's Group says stopped for the spent
// chat, where the app's AgentGroup says Needs you, and Waiting once it waits (#8323).
func TestSessionStatusAllowanceTrace(t *testing.T) {
	tr := newSessionTrace(t, "allowance")
	d, c := start(t, t.TempDir())
	id := startAgent(t, c, 1, t.TempDir(), "typed limit")
	tr.record(d, id, "Start")
	tr.letRun()
	waitFor(t, "stopped", func() bool {
		a := d.Store.Agent(id)
		return a != nil && a.State == wire.AgentStateStopped
	})
	tr.record(d, id, "Fail")
	c.call(t, 2, "agents/continueWhenBack", map[string]any{"agentID": id})
	tr.record(d, id, "WaitForAllowance")
	c.call(t, 3, "runtimes/markAvailable", map[string]any{"credentialKey": "claude:sign-in"})
	waitFor(t, "continued", func() bool {
		users, _ := saidIn(d, id)
		a := d.Store.Agent(id)
		return strings.Contains(strings.Join(users, "\n"), continueWhenBackWords) &&
			a.State == wire.AgentStateFinished && len(a.QueuedPrompts) == 0
	})
	tr.record(d, id, "AllowanceBack")
}

// TestSessionStatusRestartTrace: the daemon stops with a session working, and the restarted
// daemon stops it with the daemon (recovery.go).
func TestSessionStatusRestartTrace(t *testing.T) {
	tr := newSessionTrace(t, "restart")
	root := t.TempDir()
	d, _ := start(t, root)
	id := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.State, a.EndedReason = wire.AgentStateRunning, nil
	}).ID
	tr.record(d, id, "Seed")
	d.Shutdown()
	tr.record(d, id, "Crash")
	restarted, _ := start(t, root)
	tr.record(restarted, id, "Restart")
}

type sessionTrace struct {
	t        *testing.T
	scenario string
	release  chan struct{}
	once     sync.Once
}

func newSessionTrace(t *testing.T, scenario string) *sessionTrace {
	fakeRuntimes(t)
	tr := &sessionTrace{t: t, scenario: scenario, release: make(chan struct{})}
	t.Cleanup(tr.letRun)
	testHooksOf(t).change(func(h *testHooks) {
		h.opts.attach = func(l acp.Launch) (acp.Attached, error) {
			<-tr.release
			return attachObservedFakeRuntime(l, nil)
		}
	})
	return tr
}

func (tr *sessionTrace) letRun() { tr.once.Do(func() { close(tr.release) }) }

func (tr *sessionTrace) record(d *Daemon, id wire.UUID, action string) {
	tr.t.Helper()
	a := d.Store.Agent(id)
	report, wait := "none", "none"
	if r := a.Report; r != nil {
		report = map[wire.WorkOutcome]string{wire.WorkOutcomeDone: "done", wire.WorkOutcomeNeedsAnswer: "needsAnswer",
			wire.WorkOutcomeWaiting: "waiting", wire.WorkOutcomeNothingToDo: "nothingToDo"}[r.Outcome]
	}
	if w := a.EventWait; w != nil {
		switch {
		case w.Ending != nil:
			wait = "ended"
		case w.ForPerson != nil && *w.ForPerson:
			wait = "forPerson"
		default:
			wait = "open"
		}
	}
	ended := endedAs(a.EndedReason)
	asked := a.OutcomeAsked != nil && *a.OutcomeAsked
	group := Group(a)
	tr.t.Logf("%s %s agent=%s state=%s report=%s asked=%v wait=%s ended=%s allow=%v group=%s", tr.scenario, action, id,
		a.State, report, asked, wait, ended, a.ContinueWhenBack != nil, group)
	tr.t.Log("TLC row " + tr.scenario + " [action |-> " + strconv.Quote(action) + ", state |-> " + strconv.Quote(string(a.State)) +
		", report |-> " + strconv.Quote(report) + ", asked |-> " + strings.ToUpper(strconv.FormatBool(asked)) +
		", wait |-> " + strconv.Quote(wait) + ", ended |-> " + strconv.Quote(ended) +
		", allow |-> " + strings.ToUpper(strconv.FormatBool(a.ContinueWhenBack != nil)) + ", group |-> " + strconv.Quote(group) + "]")
}
