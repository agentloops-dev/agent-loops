package hostsetup

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestEarlierRetryTakesInstallerLockFromSignIn(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	o.Smoke = true
	started, broken := 0, false
	d := partialHost(t, l, &started, &broken)
	installCall := d.Call
	d.Poll, d.KeyWait = time.Millisecond, time.Millisecond
	signIn := wire.MachineSetupStepIDSignIn
	runtimes := wire.MachineSetupStepIDRuntimes
	h := &smokeHost{}
	var retryAsked, secondWait bool
	d.Call = func(method string, params any) (json.RawMessage, error) {
		if method != wire.CallRuntimesList.Name {
			return installCall(method, params)
		}
		r := lastOf(reports(t, l), signIn)
		if r != nil && r.State == wire.MachineSetupStateNeedsYou {
			switch setupAttempt(r.Attempt) {
			case 1:
				if !retryAsked {
					must(t, RequestSignInYield(l.Root, runtimes))
					retryAsked = true
				}
			case 2:
				secondWait, h.signedIn = true, true
			}
		}
		return h.call(method, params)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	must(t, Continue(ctx, &o, &d, l.Root, signIn))
	if r := lastOf(reports(t, l), signIn); !retryAsked || r == nil || r.State != wire.MachineSetupStateNeedsYou {
		t.Fatalf("sign-in did not yield while it waited: %+v", r)
	}

	must(t, RetryStep(ctx, &o, &d, l.Root, runtimes))
	if r := lastOf(reports(t, l), runtimes); r == nil || r.State != wire.MachineSetupStateDone {
		t.Fatalf("the runtimes retry did not take the lock and finish: %+v", r)
	}
	must(t, RetryStep(ctx, &o, &d, l.Root, signIn))
	if r := lastOf(reports(t, l), signIn); !secondWait || r == nil || r.State != wire.MachineSetupStateDone {
		t.Fatalf("the new sign-in did not wait and finish: %+v", r)
	}
}

func TestSignInWaitsForAvailableAllowance(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude", "codex"}
	rep, err := NewReporter(l.Root)
	must(t, err)
	var sawOut bool
	d := Deps{Poll: time.Millisecond, KeyWait: time.Millisecond, Call: func(_ string, _ any) (json.RawMessage, error) {
		last := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
		if last != nil && last.State == wire.MachineSetupStateNeedsYou {
			sawOut = last.Detail != nil && strings.Contains(*last.Detail, "Wait for allowance to reset for Claude.")
		}
		return json.Marshal([]wire.RuntimeStatus{
			{
				Runtime:      wire.Runtime{ID: "claude", Name: "Claude"},
				Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{}},
				SignIn:       &wire.RuntimeSignIn{SignedIn: true},
				IsOut:        new(!sawOut),
			},
			{
				Runtime:      wire.Runtime{ID: "codex", Name: "Codex"},
				Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{}},
				SignIn:       &wire.RuntimeSignIn{SignedIn: false},
			},
		})
	}}
	must(t, SignIn(signInContext(t), &o, &d, rep, func(string, ...any) {}))
	last := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
	if !sawOut || last == nil || last.State != wire.MachineSetupStateDone || last.Detail == nil || *last.Detail != "Claude signed in" {
		t.Fatalf("waiting = %t, final sign-in report = %+v", sawOut, last)
	}
}

func TestOpenCodeSetupChecksAvailabilityWithoutSignIn(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"opencode"}
	rep, err := NewReporter(l.Root)
	must(t, err)
	d := Deps{Call: func(_ string, _ any) (json.RawMessage, error) {
		return json.Marshal([]wire.RuntimeStatus{{
			Runtime:      wire.Runtime{ID: "opencode"},
			Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{}},
		}})
	}}
	must(t, SignIn(signInContext(t), &o, &d, rep, func(string, ...any) {}))
	if last := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn); last == nil || last.State != wire.MachineSetupStateDone {
		t.Fatalf("expected OpenCode to be ready: %+v", last)
	}
}

func TestOpenCodeSmokeModelUsesOnlyOpenCode(t *testing.T) {
	options := []wire.ConfigOption{{ID: "model", Type: "select", Options: wire.JSONValue(`[
		{"value":"openai/codex-mini","name":"Codex Mini"},
		{"value":"opencode/model","name":"OpenCode Model"}
	]`)}}
	if model := OpenCodeSmokeModel(options); model == nil || *model != "opencode/model" {
		t.Fatalf("expected an OpenCode model, got %v", model)
	}
}
