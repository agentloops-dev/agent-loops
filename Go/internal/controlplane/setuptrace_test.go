package controlplane

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// setupTraceFile is the record of TestSetupProtocolTrace that tla/check.sh replays against
// tla/SetupSteps.tla (#9009). The test flag -update-setup-trace writes it again.
const setupTraceFile = "../../../tla/SetupStepsRecorded.tla"

var updateSetupTrace = flag.Bool("update-setup-trace", false, "write "+setupTraceFile+" again")

// TestSetupProtocolTrace drives the real set-up record through reports, retries and the join
// deadline, and checks that the rows it gives are tla/SetupStepsRecorded.tla (#9009). The record
// has the three steps the model has: join, runtimes and sign-in.
func TestSetupProtocolTrace(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	st := &storedSetup{Started: now}
	steps := []wire.MachineSetupStepID{wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDSignIn}
	for _, id := range steps {
		st.Steps = append(st.Steps, storedSetupStep{ID: id, State: wire.MachineSetupStateWaiting})
	}
	names := map[wire.MachineSetupStepID]string{
		wire.MachineSetupStepIDJoin: "join", wire.MachineSetupStepIDRuntimes: "runtimes", wire.MachineSetupStepIDSignIn: "signIn",
	}
	states := map[wire.MachineSetupState]string{
		wire.MachineSetupStateWaiting: "waiting", wire.MachineSetupStateRunning: "running",
		wire.MachineSetupStateNeedsYou: "needsYou", wire.MachineSetupStateDone: "done", wire.MachineSetupStateFailed: "failed",
	}
	// A scheduled retry is a minute number in the model; the runtimes' words, the set installed.
	backoff := func(n int) wire.Date { return wire.DateOf(now.Add(time.Duration(n) * time.Minute)) }
	installed := map[string][]string{}
	set := func(xs []string) string {
		quoted := make([]string, len(xs))
		for i, x := range xs {
			quoted[i] = fmt.Sprintf("%q", x)
		}
		return "{" + strings.Join(quoted, ", ") + "}"
	}
	fn := func(value func(storedSetupStep) string) string {
		parts := make([]string, 0, len(st.Steps))
		for _, s := range st.Steps {
			parts = append(parts, fmt.Sprintf("%q :> %s", names[s.ID], value(s)))
		}
		return "(" + strings.Join(parts, " @@ ") + ")"
	}
	var rows []string
	row := func(action, args string, refused bool) {
		runtimes := st.step(wire.MachineSetupStepIDRuntimes)
		rows = append(rows, fmt.Sprintf("[action |-> %q, %s, refused |-> %s, st |-> %s, att |-> %s, retry |-> %s, kept |-> %s, now |-> %s, next |-> %s, inst |-> %s, ready |-> %s, targeted |-> %s]",
			action, args, tlaBool(refused),
			fn(func(s storedSetupStep) string { return fmt.Sprintf("%q", states[s.State]) }),
			fn(func(s storedSetupStep) string { return strconv.FormatInt(s.Attempt, 10) }),
			fn(func(s storedSetupStep) string { return tlaBool(s.Retry) }),
			fn(func(s storedSetupStep) string { return tlaBool(s.RetryKept) }),
			fn(func(s storedSetupStep) string { return tlaBool(s.RetryNow) }),
			fn(func(s storedSetupStep) string {
				if s.NextAttemptAt == nil {
					return "0"
				}
				return strconv.Itoa(int(s.NextAttemptAt.Sub(now) / time.Minute))
			}),
			set(installed[runtimes.Detail]),
			tlaBool(st.Ready != nil), tlaBool(st.TargetedRetry)))
	}
	// report says one step as the host's queue sends it: attempt 0 is none, next 0 is none.
	report := func(step wire.MachineSetupStepID, state wire.MachineSetupState, attempt int64, next int, inst ...string) {
		r := wire.MachineSetupReport{Step: step, State: state}
		if attempt != 0 {
			r.Attempt = new(attempt)
		}
		if next != 0 {
			r.NextAttemptAt = new(backoff(next))
		}
		if step == wire.MachineSetupStepIDRuntimes {
			words := fmt.Sprintf("%s %d %d %v", state, attempt, next, inst)
			r.Detail = &words
			installed[words] = inst
		}
		_, _, err := st.report(r, now)
		row("Report", fmt.Sprintf("step |-> %q, rst |-> %q, ratt |-> %d, rnext |-> %d, rinst |-> %s, sel |-> \"\"",
			names[step], states[state], attempt, next, set(inst)), err != nil)
	}
	retry := func(selected ...wire.MachineSetupStepID) {
		sel := ""
		if len(selected) != 0 {
			sel = names[selected[0]]
		}
		if !st.retry(selected...) {
			t.Fatalf("retry %v: nothing to retry", selected)
		}
		row("Retry", fmt.Sprintf("step |-> \"join\", rst |-> \"waiting\", ratt |-> 0, rnext |-> 0, rinst |-> {}, sel |-> %q", sel), false)
	}
	join, rt, sign := wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDSignIn
	waiting, running, needsYou := wire.MachineSetupStateWaiting, wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou
	done, failed := wire.MachineSetupStateDone, wire.MachineSetupStateFailed

	row("Init", `step |-> "join", rst |-> "waiting", ratt |-> 0, rnext |-> 0, rinst |-> {}, sel |-> ""`, false)
	report(sign, running, 0, 0)               // refused: sign-in waits for the runtimes
	report(join, done, 0, 0)                  // the forwarder's prelude, with no attempt
	report(rt, running, 1, 0)                 // install runtimes
	report(rt, waiting, 1, 1)                 // a download waits to try again
	retry(rt)                                 // a targeted retry wakes it: RetryNow
	report(rt, waiting, 1, 1)                 // the same line sent again keeps RetryNow
	report(rt, running, 1, 0)                 // the woken attempt goes on
	report(rt, done, 1, 0, "claude")          // one runtime installed, with a warning
	report(rt, waiting, 0, 0)                 // refused: Try Again makes a step wait
	report(sign, running, 1, 0)               // sign-in looks for keys
	report(sign, needsYou, 1, 0)              // and waits for the person
	retry(sign)                               // #9006: the step keeps needs-you
	report(sign, needsYou, 1, 0)              // a progress line of the same wait
	report(rt, running, 1, 0)                 // a stale line of the runtimes
	report(sign, failed, 1, 0)                // the person did not come in 24 h: the retry stays (#9083)
	retry()                                   // Try Again
	report(sign, needsYou, 1, 0)              // a stale line of the first attempt
	report(sign, running, 2, 0)               // the host runs it again
	report(sign, done, 2, 0)                  // Ready
	report(sign, done, 2, 0)                  // sent again: its answer was lost
	retry(rt)                                 // runtimes again: sign-in waits for it
	report(sign, done, 2, 0)                  // ignored while runtimes run again
	report(rt, running, 2, 0)                 // the retry
	report(rt, done, 1, 0, "claude")          // the first attempt's done, late
	report(rt, done, 2, 0, "claude", "codex") // both installed
	report(sign, running, 3, 0)               // sign-in again
	report(sign, done, 3, 0)                  // Ready again
	report(rt, failed, 3, 0)                  // a later attempt resets the step
	retry(rt)
	report(rt, running, 4, 0)
	report(rt, done, 4, 0, "claude", "codex")
	report(sign, running, 4, 0)
	report(sign, needsYou, 4, 0)
	retry(rt)                // #9078: keep the sign-in cards until the new attempt
	report(sign, done, 4, 0) // the old sign-in cannot finish while runtimes retry
	report(rt, running, 5, 0)
	report(rt, done, 5, 0, "claude", "codex")
	report(sign, running, 5, 0)
	report(sign, needsYou, 5, 0)
	report(sign, done, 5, 0)

	got := "---- MODULE SetupStepsRecorded ----\n" +
		"\\* Rows of TestSetupProtocolTrace (Go/internal/controlplane/setuptrace_test.go, #9009).\n" +
		"\\* Made by the test: Go/scripts/go.sh test -run '^TestSetupProtocolTrace$' ./internal/controlplane -args -update-setup-trace\n" +
		"EXTENDS Integers, Sequences, TLC\n" +
		"Observed == <<\n    " + strings.Join(rows, ",\n    ") + "\n>>\n====\n"
	if *updateSetupTrace {
		if err := os.WriteFile(setupTraceFile, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(setupTraceFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("the set-up record no longer gives %s. If the change is meant, run it with -args -update-setup-trace, then tla/check.sh, so the model checks the new rows.\n%s", setupTraceFile, got)
	}
}
