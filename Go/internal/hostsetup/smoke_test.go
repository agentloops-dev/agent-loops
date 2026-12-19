package hostsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// smokeHost is a host whose one session behaves as script says.
type smokeHost struct {
	signedIn   bool
	startError error
	state      wire.AgentState
	reason     *wire.EndedReason
	message    string
	finishCall bool
	started    *wire.StartRequest
	archived   int
}

func (h *smokeHost) call(method string, params any) (json.RawMessage, error) {
	switch method {
	case wire.CallRuntimesList.Name:
		a := wire.RuntimeAvailability{NeedsSignIn: &wire.RuntimeAvailabilityNeedsSignIn{}}
		if h.signedIn {
			a = wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: "/x"}}
		}
		return json.Marshal([]wire.RuntimeStatus{{Runtime: wire.Runtime{ID: "claude"}, Availability: a}})
	case wire.CallAgentsStart.Name:
		if h.startError != nil {
			return nil, h.startError
		}
		r := params.(wire.StartRequest)
		h.started = &r
		return json.Marshal(wire.UUID("a1"))
	case wire.CallAgentsList.Name:
		return json.Marshal([]wire.Agent{{ID: "a1", State: h.state, EndedReason: h.reason}})
	case wire.CallAgentsTranscript.Name:
		var es []wire.TranscriptEntry
		if h.message != "" {
			es = append(es, wire.TranscriptEntry{Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{Text: h.message}}})
		}
		if h.finishCall {
			name := "mcp__agents__finish_turn"
			es = append(es, wire.TranscriptEntry{Kind: wire.TranscriptEntryKind{ToolCall: &wire.TranscriptEntryKindToolCall{Value: wire.ToolCall{Name: &name}}}})
		}
		return json.Marshal(wire.TranscriptPage{Entries: es})
	case wire.CallAgentsArchive.Name:
		h.archived++
		return json.Marshal(wire.Empty{})
	}
	return nil, fmt.Errorf("unexpected call %s", method)
}

func runSmoke(t *testing.T, h *smokeHost, wait time.Duration) (error, *wire.MachineSetupReport, Layout) {
	t.Helper()
	o, l := options(t)
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Call: h.call, Poll: time.Millisecond, SmokeWait: wait}
	err = Smoke(context.Background(), &o, &d, rep, func(string, ...any) {})
	return err, lastOf(reports(t, l), wire.MachineSetupStepIDSmoke), l
}

func TestSmokeUsesAutoFastAndArchives(t *testing.T) {
	h := &smokeHost{signedIn: true, state: wire.AgentStateFinished, message: "Hello.", finishCall: true}
	err, r, _ := runSmoke(t, h, time.Second)
	if err != nil || r == nil || r.State != wire.MachineSetupStateDone || !strings.Contains(*r.Detail, "first word") {
		t.Fatalf("err=%v report=%+v", err, r)
	}
	if h.started.RuntimeID != "auto" || h.started.Levels == nil || h.started.Levels.Model == nil || *h.started.Levels.Model != wire.ModelLevelFast {
		t.Errorf("start request = %+v", h.started)
	}
	if h.archived != 1 {
		t.Errorf("archived %d times", h.archived)
	}
}

// With no project, the session runs in a scratch project, never the home folder (so home
// does not become a folder on the machine), and the scratch project is gone at the end.
func TestSmokeRunsInAScratchProjectNotHome(t *testing.T) {
	h := &smokeHost{signedIn: true, state: wire.AgentStateFinished, message: "Hello.", finishCall: true}
	err, _, l := runSmoke(t, h, time.Second)
	if err != nil || h.started == nil {
		t.Fatalf("err=%v started=%v", err, h.started)
	}
	if cwd := string(h.started.Cwd); !strings.HasSuffix(cwd, "/.agents-server/smoke") {
		t.Errorf("cwd = %s", cwd)
	}
	if _, err := os.Stat(filepath.Join(l.Dir, "smoke")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch project still exists: %v", err)
	}
}

func TestSmokeFailsWithTheRuntimesErrorAndStillArchives(t *testing.T) {
	why := wire.EndedReasonRuntimeError
	h := &smokeHost{signedIn: true, state: wire.AgentStateStopped, reason: &why}
	err, r, _ := runSmoke(t, h, time.Second)
	if err == nil || r == nil || r.State != wire.MachineSetupStateFailed || !strings.Contains(*r.Error, "runtimeError") {
		t.Fatalf("err=%v report=%+v", err, r)
	}
	if h.archived != 1 {
		t.Errorf("archived %d times", h.archived)
	}
}

func TestSmokeRequiresAnAnswerAndAFinishedTurn(t *testing.T) {
	for _, h := range []*smokeHost{
		{state: wire.AgentStateRunning},
		{state: wire.AgentStateRunning, message: "Hello.", finishCall: true},
		{state: wire.AgentStateStopped, message: "Hello.", finishCall: true},
		{state: wire.AgentStateFinished},
	} {
		err, r, l := runSmoke(t, h, 20*time.Millisecond)
		if err == nil || r == nil || r.State != wire.MachineSetupStateFailed || h.archived != 1 {
			t.Fatalf("state=%s err=%v report=%+v archived=%d", h.state, err, r, h.archived)
		}
		if _, err := os.Stat(filepath.Join(l.Dir, "smoke")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("scratch project still exists: %v", err)
		}
	}
}

func TestSmokeReportsTimeoutWhileStartIsStillInProgress(t *testing.T) {
	o, l := options(t)
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	h := &smokeHost{}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	started := make(chan struct{})
	done := make(chan error, 1)
	deps := Deps{SmokeWait: 50 * time.Millisecond, Call: func(method string, params any) (json.RawMessage, error) {
		if method == wire.CallAgentsStart.Name {
			close(started)
			<-release
		}
		return h.call(method, params)
	}}
	go func() { done <- Smoke(t.Context(), &o, &deps, rep, func(string, ...any) {}) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("smoke returned before the start call: %v", err)
	}
	deadline := time.After(time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		r := lastOf(reports(t, l), wire.MachineSetupStepIDSmoke)
		if r != nil && r.State == wire.MachineSetupStateFailed {
			if !strings.Contains(*r.Error, "did not answer and finish") {
				t.Fatalf("unexpected failure: %s", *r.Error)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("the deadline expired without a failure report while start was blocked")
		case <-tick.C:
		}
	}
	unblock()
	if err := <-done; err == nil || h.archived != 1 {
		t.Fatalf("err=%v archived=%d", err, h.archived)
	}
	if _, err := os.Stat(filepath.Join(l.Dir, "smoke")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch project still exists: %v", err)
	}
}

func TestSmokeReportsWhyAutoCannotStart(t *testing.T) {
	reason := "No runtime can take this session. Claude: not signed in; Codex: out."
	h := &smokeHost{startError: errors.New(reason)}
	err, r, l := runSmoke(t, h, time.Second)
	if err == nil || r == nil || r.State != wire.MachineSetupStateFailed || *r.Error != reason || h.archived != 0 {
		t.Fatalf("err=%v report=%+v archived=%d", err, r, h.archived)
	}
	if _, err := os.Stat(filepath.Join(l.Dir, "smoke")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch project still exists: %v", err)
	}
}

// signInAfterAsked is a host where claude is signed in once step 7 has said needs you, and
// after has passed since then. The sign-in follows what was said and not the test's own
// clock: on a slow machine a clock signs in before the step asks, and running then done is
// right for that (#7105).
func signInAfterAsked(t *testing.T, h *smokeHost, l Layout, after time.Duration) func(string, any) (json.RawMessage, error) {
	t.Helper()
	var asked time.Time
	return func(method string, params any) (json.RawMessage, error) {
		if method == wire.CallRuntimesList.Name {
			r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
			if asked.IsZero() && r != nil && r.State == wire.MachineSetupStateNeedsYou {
				asked = time.Now()
			}
			if !asked.IsZero() && time.Since(asked) >= after {
				h.signedIn = true
			}
		}
		return h.call(method, params)
	}
}

// signInContext ends a SignIn that never asks, so it fails its test and does not hang it.
func signInContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func signInStates(t *testing.T, l Layout) []wire.MachineSetupState {
	t.Helper()
	var states []wire.MachineSetupState
	for _, r := range reports(t, l) {
		if r.Step == wire.MachineSetupStepIDSignIn {
			states = append(states, r.State)
		}
	}
	return states
}

// #5361: step 7 is running while a client writes a key, needs you after that, and done when
// every runtime says it is available.
func TestSignInWaitsForTheClientThenNeedsYouThenIsDone(t *testing.T) {
	h := &smokeHost{}
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Call: signInAfterAsked(t, h, l, 0), Poll: time.Millisecond, KeyWait: 5 * time.Millisecond}
	if err := SignIn(signInContext(t), &o, &d, rep, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	want := []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone}
	if got := signInStates(t, l); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// #6853: a person can sign in after the step asks for help.
func TestSignInKeepsWaitingForThePerson(t *testing.T) {
	h := &smokeHost{}
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Call: signInAfterAsked(t, h, l, 50*time.Millisecond), Poll: time.Millisecond, KeyWait: time.Millisecond}
	if err := SignIn(signInContext(t), &o, &d, rep, func(string, ...any) {}); err != nil {
		t.Fatalf("a delayed sign-in did not finish step 7: %v", err)
	}
	want := []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone}
	if got := signInStates(t, l); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// #6853: an installer that is stopped while it waits says so on step 7, so the step does not
// say "Waiting for you" for ever.
func TestSignInSaysFailedWhenTheInstallerStops(t *testing.T) {
	h := &smokeHost{}
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	d := Deps{Call: h.call, Poll: time.Millisecond, KeyWait: time.Millisecond}
	if err := SignIn(ctx, &o, &d, rep, func(string, ...any) {}); err == nil {
		t.Fatal("a stopped installer passed step 7")
	}
	r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
	if r == nil || r.State != wire.MachineSetupStateFailed || r.Error == nil || !strings.Contains(*r.Error, "Run it again") {
		t.Fatalf("report %+v", r)
	}
}

// #6340: a daemon that answers slower than KeyWait still gets running, then needs you, then
// done, in order.
func TestSignInSaysEachStateInOrderWhenTheDaemonIsSlow(t *testing.T) {
	h := &smokeHost{}
	o, l := options(t)
	o.Runtimes = []string{"claude"}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	later := signInAfterAsked(t, h, l, 0)
	slow := func(method string, params any) (json.RawMessage, error) {
		time.Sleep(15 * time.Millisecond)
		return later(method, params)
	}
	d := Deps{Call: slow, Poll: time.Millisecond, KeyWait: time.Millisecond}
	if err := SignIn(signInContext(t), &o, &d, rep, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	want := []wire.MachineSetupState{wire.MachineSetupStateRunning, wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone}
	if got := signInStates(t, l); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// #8023: step 8 once told the session to call finish_turn, a tool the host does not serve.
// Grok looked for it and stopped on a permission card, so setup failed. The prompt must not
// name a tool.
func TestSmokePromptNamesNoTool(t *testing.T) {
	if strings.Contains(SmokePrompt, "finish_turn") || strings.Contains(SmokePrompt, "_") {
		t.Fatalf("the smoke prompt names a tool: %q", SmokePrompt)
	}
}
