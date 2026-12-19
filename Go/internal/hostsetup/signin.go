package hostsetup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var errPersonWait = errors.New("sign-in wait ended")
var errSignInYielded = errors.New("sign-in yielded to an earlier set-up retry")

func signInYieldFile(root string) string {
	return filepath.Join(root, "setup-sign-in-yield")
}

// RequestSignInYield lets the sign-in wait release the installer lock for an earlier
// retry. The installer can run in a different process. The marker names the old
// attempt so the next sign-in attempt can wait as usual.
func RequestSignInYield(root string, retry wire.MachineSetupStepID) error {
	switch retry {
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin,
		wire.MachineSetupStepIDInstall, wire.MachineSetupStepIDCompare,
		wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects:
	case wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke, wire.MachineSetupStepIDUser:
		return nil // Not a step before sign-in.
	default:
		return nil
	}
	state, err := readSetupState(root)
	if err != nil {
		return err
	}
	step := state.Steps[wire.MachineSetupStepIDSignIn]
	if step.Attempt == nil || step.State == wire.MachineSetupStateDone || step.State == wire.MachineSetupStateFailed {
		return nil
	}
	// store-bounds: not a store: one fixed-size signal to the installer, overwritten in place.
	return store.WriteAtomically(signInYieldFile(root), strconv.AppendInt(nil, *step.Attempt, 10), 0o600)
}

func (r *Reporter) signInShouldYield() bool {
	data, err := os.ReadFile(signInYieldFile(r.root))
	if err != nil {
		return false
	}
	attempt, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil {
		return false
	}
	state, err := readSetupState(r.root)
	return err == nil && attempt == setupAttempt(state.Steps[wire.MachineSetupStepIDSignIn].Attempt)
}

// SignIn is step 7 (#5361, epic #5353): wait for one runtime that can run. The client's
// sign-in uses a key from Secrets or the runtime's own device-code flow on this machine.
//
// The step is running for KeyWait, which is the time a client takes to write a key it has,
// and needs-you after it, with the runtimes that wait, so the person is told only when the
// keys did not do it. The person has 24 hours from the first needs-you report.
func SignIn(ctx context.Context, o *Options, deps *Deps, rep *Reporter, say func(string, ...any)) error {
	d := *deps // SignIn fills it in for itself.
	d.defaults()
	step := wire.MachineSetupStepIDSignIn
	ids, err := runtimeIDs(o, &d)
	if err != nil {
		rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		return err
	}
	if len(ids) == 0 {
		rep.Say(step, wire.MachineSetupStateDone, "No runtimes to sign in", "")
		say("Sign in to runtimes: none")
		return nil
	}
	// The person signs in on this machine. A login on the Mac is left where it is.
	begun := time.Now()
	last := ""
	var lastState wire.MachineSetupState
	var asked bool
	var instructions string
	wake := rep.retryWake(step)
	retry := setupRetry{wake: func(at time.Time) bool { return rep.signInShouldYield() || wake(at) }}
	for {
		all, err := signInRuntimes(ctx, &d, &retry, rep.signInShouldYield, func(next time.Time, detail string) {
			if last == "" {
				rep.Say(step, wire.MachineSetupStateRunning, "Checking runtime sign-in", "")
			}
			rep.retry(step, next, detail)
			say("Sign in to runtimes: %s", detail)
			last = detail
		})
		if err != nil {
			return signInFailure(ctx, rep, err, instructions)
		}
		mine := installedOf(all, ids)
		waiting, ready, out := splitSignedIn(all, mine)
		if len(ready) > 0 {
			line := strings.Join(ready, ", ") + " signed in"
			rep.Say(step, wire.MachineSetupStateDone, line, "")
			say("Sign in to runtimes: %s", line)
			return nil
		}
		// The states go in order, also when an answer is slow (#6340): the first pass says
		// running, and needs-you comes only after running was said.
		state, line := signInWaitStatus(waiting, out, asked || last != "" && time.Since(begun) > d.KeyWait)
		if state == wire.MachineSetupStateNeedsYou && !asked {
			asked = true
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadlineCause(ctx, time.Now().Add(d.personWait), errPersonWait)
			defer cancel() //nolint:gocritic // runs once: asked is set just above
		}
		if state == wire.MachineSetupStateNeedsYou {
			instructions = line
		}
		if line != last || state != lastState {
			rep.Say(step, state, line, "")
			last, lastState = line, state
		}
		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), errPersonWait) {
				return signInFailure(ctx, rep, ctx.Err(), instructions)
			}
			problem := "The installer stopped before a runtime could run. Run it again to finish the set-up."
			rep.Say(step, wire.MachineSetupStateFailed, "", problem)
			say("%s: %s", step, problem)
			return ctx.Err()
		case <-time.After(d.Poll):
		}
	}
}

func signInWaitStatus(waiting, out []string, needsYou bool) (wire.MachineSetupState, string) {
	state, prefix := wire.MachineSetupStateRunning, "Looking for keys in Secrets: "
	if needsYou {
		state, prefix = wire.MachineSetupStateNeedsYou, "Waiting for you: "
	}
	line := prefix + strings.Join(waiting, ", ")
	if len(out) == 0 {
		return state, line
	}
	allowance := "Wait for allowance to reset for " + strings.Join(out, ", ") + "."
	if len(waiting) == 0 {
		return state, allowance
	}
	return state, line + ". " + allowance
}

func signInFailure(ctx context.Context, rep *Reporter, err error, instructions string) error {
	if errors.Is(err, errSignInYielded) {
		return err
	}
	if errors.Is(context.Cause(ctx), errPersonWait) {
		err = errors.New(instructions)
	}
	step := wire.MachineSetupStepIDSignIn
	rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
	return fmt.Errorf("%s: %w", step, err)
}

// OpenCodeDataHome is the XDG_DATA_HOME used by Dragon Rider's OpenCode processes.
func OpenCodeDataHome(root string) string {
	return filepath.Join(root, "runtimes", "opencode", "data")
}

func signInRuntimes(ctx context.Context, d *Deps, retry *setupRetry, shouldYield func() bool, report func(time.Time, string)) ([]wire.RuntimeStatus, error) {
	for {
		if shouldYield() {
			return nil, errSignInYielded
		}
		all, err := call[[]wire.RuntimeStatus](d, wire.CallRuntimesList.Name, wire.Empty{})
		if shouldYield() {
			return nil, errSignInYielded
		}
		if err == nil {
			return all, nil
		}
		if err := retry.wait(ctx, err, d.retryDelay, report); err != nil {
			return nil, err
		}
	}
}

// signedInOn says whether a runtime on this machine is signed in: available, and, for the
// runtimes the host can tell for (Claude and Codex), signed in on that machine.
func signedInOn(r *wire.RuntimeStatus) bool {
	if r.Availability.Available == nil {
		return false
	}
	if r.SignIn == nil {
		return true
	}
	return r.SignIn.SignedIn
}

// RuntimeCanRun checks the runtime status from the target machine.
func RuntimeCanRun(r *wire.RuntimeStatus) bool {
	return signedInOn(r) && (r.IsOut == nil || !*r.IsOut)
}

// installedOf is ids without the runtimes that are not installed on this machine: step 5 went on
// without them (#8307), so nobody can sign in to them. When none is installed, it is ids, and the
// step waits as before.
func installedOf(all []wire.RuntimeStatus, ids []string) []string {
	var out []string
	for _, id := range ids {
		missing := false
		for i := range all {
			if a := all[i].Availability; all[i].Runtime.ID == id {
				missing = a.InstallFailed != nil || a.Failed != nil || a.Missing != nil
			}
		}
		if !missing {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return ids
	}
	return out
}

// splitSignedIn groups the runtimes by what they need before the smoke session can start.
func splitSignedIn(all []wire.RuntimeStatus, ids []string) (waiting, ready, out []string) {
	for _, id := range ids {
		name, signedIn, canRun := id, false, false
		for i := range all {
			if r := &all[i]; r.Runtime.ID == id {
				if r.Runtime.Name != "" {
					name = r.Runtime.Name
				}
				signedIn, canRun = signedInOn(r), RuntimeCanRun(r)
			}
		}
		switch {
		case canRun:
			ready = append(ready, name)
		case signedIn:
			out = append(out, name)
		default:
			waiting = append(waiting, name)
		}
	}
	return waiting, ready, out
}
