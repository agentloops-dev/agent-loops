package hostsetup

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestSetupRetryStopsAtDeadlineWithLastError(t *testing.T) {
	retry := setupRetry{deadline: time.Now(), delay: time.Second}
	problem := errors.New("HTTP 503")
	if err := retry.wait(t.Context(), problem, time.Second, func(time.Time, string) {
		t.Fatal("reported another attempt after the deadline")
	}); err != problem {
		t.Fatalf("got %v, want %v", err, problem)
	}
}

func TestRuntimeInstallRetriesOnlyTheDownloadThatFailed(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	must(t, err)
	calls := 0
	d := Deps{retryDelay: time.Millisecond, Call: func(method string, _ any) (json.RawMessage, error) {
		if method != wire.CallRuntimesInstall.Name {
			return nil, errors.New("unexpected call " + method)
		}
		calls++
		status := wire.RuntimeStatus{Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{}}}
		if calls == 1 {
			status.Availability = wire.RuntimeAvailability{InstallFailed: &wire.RuntimeAvailabilityInstallFailed{Reason: "Couldn’t download Node.js: nodejs.org answered 503"}}
		}
		return json.Marshal(status)
	}}
	d.defaults()
	must(t, installRuntimes(t.Context(), &o, &d, rep, func(string, ...any) {}))
	checkSetupRetry(t, l, wire.MachineSetupStepIDRuntimes, "nodejs.org answered 503")
	if calls != 2 {
		t.Fatalf("install calls = %d", calls)
	}
}

func TestSignInRetriesAClosedSocket(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	must(t, err)
	host := &smokeHost{signedIn: true}
	calls := 0
	d := Deps{retryDelay: time.Millisecond, Call: func(method string, params any) (json.RawMessage, error) {
		calls++
		if calls == 1 {
			return nil, syscall.ECONNREFUSED
		}
		return host.call(method, params)
	}}
	must(t, SignIn(t.Context(), &o, &d, rep, func(string, ...any) {}))
	checkSetupRetry(t, l, wire.MachineSetupStepIDSignIn, "connection refused")
}

func TestSignInPersonDeadlineKeepsInstructions(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	must(t, err)
	host := &smokeHost{}
	d := Deps{Poll: time.Millisecond, KeyWait: time.Millisecond, personWait: time.Millisecond, Call: host.call}
	if err := SignIn(t.Context(), &o, &d, rep, func(string, ...any) {}); err == nil ||
		!strings.Contains(err.Error(), "Waiting for you: claude") {
		t.Fatalf("sign-in: %v", err)
	}
}

func TestSmokeRetriesModelNetworkErrorsAndStopsOnAuthErrors(t *testing.T) {
	for _, tc := range []struct {
		problem string
		retry   bool
	}{{"HTTP 503 Service Unavailable", true}, {"HTTP 401 Unauthorized", false}} {
		t.Run(tc.problem, func(t *testing.T) {
			o, l := options(t)
			rep, err := NewReporter(l.Root)
			must(t, err)
			host := &smokeHost{signedIn: true, state: wire.AgentStateStopped, reason: new(wire.EndedReasonRuntimeError)}
			d := Deps{retryDelay: time.Millisecond, Call: func(method string, params any) (json.RawMessage, error) {
				if method == wire.CallAgentsTranscript.Name && host.archived == 0 {
					notice := wire.SessionNotice{Severity: "error", Detail: &tc.problem}
					return json.Marshal(wire.TranscriptPage{Entries: []wire.TranscriptEntry{{Kind: wire.TranscriptEntryKind{
						Notice: &wire.TranscriptEntryKindNotice{Value: notice},
					}}}})
				}
				if method == wire.CallAgentsStart.Name && host.archived == 1 {
					host.state, host.reason, host.message = wire.AgentStateFinished, nil, "Hello."
				}
				return host.call(method, params)
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err = Smoke(ctx, &o, &d, rep, func(string, ...any) {})
			if tc.retry {
				must(t, err)
				checkSetupRetry(t, l, wire.MachineSetupStepIDSmoke, tc.problem)
				if host.archived != 2 {
					t.Fatalf("archived %d sessions, want 2", host.archived)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.problem) || host.archived != 1 {
				t.Fatalf("smoke: %v, archived %d sessions", err, host.archived)
			}
		})
	}
}

func checkSetupRetry(t *testing.T, l Layout, step wire.MachineSetupStepID, problem string) {
	t.Helper()
	found := false
	rs := reports(t, l)
	for _, r := range rs {
		if r.Step == step && r.State == wire.MachineSetupStateWaiting && r.Detail != nil &&
			strings.HasPrefix(*r.Detail, "Trying again in ") && strings.Contains(*r.Detail, problem) {
			found = true
			if r.NextAttemptAt == nil {
				t.Fatalf("step %s: queued retry has no time", step)
			}
		}
	}
	last := lastOf(rs, step)
	if !found || last.State != wire.MachineSetupStateDone || last.NextAttemptAt != nil {
		t.Fatalf("step %s: missing retry or completion: %+v", step, rs)
	}
}

func TestRetryNowWakesTheScheduledAttempt(t *testing.T) {
	t.Parallel()
	step := wire.MachineSetupStepIDProjects
	rep := MoreReports(t.Context(), t.TempDir())
	wake := rep.retryWake(step)
	retry := setupRetry{wake: wake}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := retry.wait(ctx, errors.New("HTTP 503"), 30*time.Second, func(due time.Time, _ string) {
		must(t, WakeScheduledRetry(rep.root, step, wire.DateOf(wire.DateOf(due).Time())))
		if wake(due.Add(time.Second)) {
			t.Fatal("a previous click woke a later retry")
		}
	})
	must(t, err)
}
