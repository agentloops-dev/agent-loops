package hostsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var errPersonWait = errors.New("sign-in wait ended")

// SignIn is step 7 (#5361, epic #5353): each runtime is signed in, and the step says which
// are not. The installer does not sign anything in itself: it holds no key. The person's own
// client does, on this machine's daemon (runtimes/signInKey with a key from Secrets, or the
// runtime's device-code sign-in), and the runtime then says it is available.
//
// The step is running for KeyWait, which is the time a client takes to write a key it has,
// and needs-you after it, with the runtimes that wait, so the person is told only when the
// keys did not do it. The person has 24 hours from the first needs-you report.
func SignIn(ctx context.Context, o Options, d Deps, rep *Reporter, say func(string, ...any)) error {
	d.defaults()
	step := wire.MachineSetupStepIDSignIn
	ids := runtimeIDs(o, d)
	if len(ids) == 0 {
		rep.Say(step, wire.MachineSetupStateDone, "No runtimes to sign in", "")
		say("Sign in to runtimes: none")
		return nil
	}
	// The person signs in on this machine. A login on the Mac is left where it is.
	openCode := slices.Contains(ids, "opencode")
	begun := time.Now()
	last := ""
	var asked bool
	var instructions string
	retry := setupRetry{wake: rep.retryWake(step)}
	fail := func(err error) error {
		rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		return fmt.Errorf("%s: %w", step, err)
	}
	for {
		all, err := signInRuntimes(ctx, d, &retry, func(next time.Time, detail string) {
			if last == "" {
				rep.Say(step, wire.MachineSetupStateRunning, "Checking runtime sign-in", "")
			}
			rep.retry(step, next, detail)
			say("Sign in to runtimes: %s", detail)
			last = detail
		})
		if err != nil {
			if context.Cause(ctx) == errPersonWait {
				return fail(errors.New(instructions))
			}
			return fail(err)
		}
		openCodePath := checkOpenCodeSignIn(all, rep.root, openCode)
		mine := installedOf(all, ids)
		waiting, ready := splitSignedIn(all, mine)
		if len(waiting) == 0 {
			line := signInDoneLine(ready, slices.Contains(mine, "opencode"))
			rep.Say(step, wire.MachineSetupStateDone, line, "")
			say("Sign in to runtimes: %s", line)
			return nil
		}
		// The states go in order, also when an answer is slow (#6340): the first pass says
		// running, and needs-you comes only after running was said.
		elapsed := time.Since(begun)
		state, line := wire.MachineSetupStateRunning, "Looking for keys in Secrets: "+strings.Join(waiting, ", ")
		if asked || last != "" && elapsed > d.KeyWait {
			state, line = wire.MachineSetupStateNeedsYou, "Waiting for you: "+strings.Join(waiting, ", ")
		}
		line = signInProgressLine(line, state, rep.root, openCodePath)
		if state == wire.MachineSetupStateNeedsYou && !asked {
			asked = true
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadlineCause(ctx, time.Now().Add(d.personWait), errPersonWait)
			defer cancel()
		}
		if state == wire.MachineSetupStateNeedsYou {
			instructions = line
		}
		if line != last {
			rep.Say(step, state, line, "")
			last = line
		}
		select {
		case <-ctx.Done():
			if context.Cause(ctx) == errPersonWait {
				return fail(errors.New(instructions))
			}
			problem := fmt.Sprintf("The installer stopped before %s signed in. Run it again to finish the set-up.", strings.Join(waiting, ", "))
			rep.Say(step, wire.MachineSetupStateFailed, "", problem)
			say("%s: %s", step, problem)
			return ctx.Err()
		case <-time.After(d.Poll):
		}
	}
}

func signInDoneLine(ready []string, openCode bool) string {
	line := strings.Join(ready, ", ") + " signed in"
	if openCode {
		line += ". Choose an OpenAI model when you start an OpenCode session."
	}
	return line
}

func signInProgressLine(line string, state wire.MachineSetupState, root, openCodePath string) string {
	if openCodePath == "" {
		return line
	}
	instructions := OpenCodeSignInLine(root, openCodePath)
	if state == wire.MachineSetupStateNeedsYou {
		return line + ". " + instructions
	}
	return instructions
}

// OpenCodeDataHome is the XDG_DATA_HOME used by Dragon Rider's OpenCode processes.
func OpenCodeDataHome(root string) string {
	return filepath.Join(root, "runtimes", "opencode", "data")
}

// OpenCodeSignInLine is what a person does to sign Dragon Rider's OpenCode at binary in to
// their ChatGPT subscription: set-up step 7 says it, and so does a host that installs
// OpenCode at its first use (#8123).
func OpenCodeSignInLine(root, binary string) string {
	return "On this machine, run " + openCodeLoginCommand(root, binary) +
		"\nChoose OpenAI, then ChatGPT Pro/Plus (headless). Use your existing subscription."
}

func openCodeLoginCommand(root, binary string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	return "env -u OPENCODE_AUTH_CONTENT XDG_DATA_HOME=" + quote(OpenCodeDataHome(root)) + " " + quote(binary) + " auth login"
}

// OpenCodeLoginArgs are OpenCode's own ChatGPT subscription sign-in for a machine with no
// browser (#8414): it prints a link and a one-time code, as Codex's device code does, and
// keeps the sign-in in auth.json under its data directory. No API key.
var OpenCodeLoginArgs = []string{"auth", "login", "--provider", "openai", "--method", "ChatGPT Pro/Plus (headless)"}

// checkOpenCodeSignIn requires the local OpenAI OAuth entry for machine setup.
// It returns the path used for sign-in instructions while the account is missing.
func checkOpenCodeSignIn(all []wire.RuntimeStatus, root string, requested bool) string {
	if !requested {
		return ""
	}
	for i := range all {
		r := &all[i]
		if r.Runtime.ID != "opencode" || r.Availability.Available == nil {
			continue
		}
		signedIn := OpenCodeHasSubscription(root)
		r.SignIn = &wire.RuntimeSignIn{SignedIn: signedIn}
		if !signedIn {
			return r.Availability.Available.Path
		}
		break
	}
	return ""
}

// OpenCodeHasSubscription says whether Dragon Rider's OpenCode data under root holds the
// ChatGPT subscription's sign-in.
func OpenCodeHasSubscription(root string) bool {
	file, err := os.Open(filepath.Join(OpenCodeDataHome(root), "opencode", "auth.json"))
	if err != nil {
		return false
	}
	defer file.Close()
	const maxAuthSize = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxAuthSize+1))
	if err != nil || len(data) > maxAuthSize {
		return false
	}
	var auth struct {
		OpenAI struct {
			Type    string
			Access  string
			Refresh string
		}
	}
	if json.Unmarshal(data, &auth) != nil {
		return false
	}
	return auth.OpenAI.Type == "oauth" && auth.OpenAI.Access != "" && auth.OpenAI.Refresh != ""
}

func signInRuntimes(ctx context.Context, d Deps, retry *setupRetry, report func(time.Time, string)) ([]wire.RuntimeStatus, error) {
	for {
		all, err := call[[]wire.RuntimeStatus](d, wire.CallRuntimesList.Name, wire.Empty{})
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
func signedInOn(r wire.RuntimeStatus) bool {
	if r.Availability.Available == nil {
		return false
	}
	if r.SignIn == nil {
		return true
	}
	return r.SignIn.SignedIn
}

// installedOf is ids without the runtimes that are not installed on this machine: step 5 went on
// without them (#8307), so nobody can sign in to them. When none is installed, it is ids, and the
// step waits as before.
func installedOf(all []wire.RuntimeStatus, ids []string) []string {
	var out []string
	for _, id := range ids {
		missing := false
		for _, r := range all {
			if a := r.Availability; r.Runtime.ID == id {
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

// splitSignedIn names the runtimes that still need sign-in and those that are ready.
func splitSignedIn(all []wire.RuntimeStatus, ids []string) (waiting, ready []string) {
	for _, id := range ids {
		name, signedIn := id, false
		for _, r := range all {
			if r.Runtime.ID == id {
				if r.Runtime.Name != "" {
					name = r.Runtime.Name
				}
				signedIn = signedInOn(r)
			}
		}
		if signedIn {
			ready = append(ready, name)
		} else {
			waiting = append(waiting, name)
		}
	}
	return waiting, ready
}
