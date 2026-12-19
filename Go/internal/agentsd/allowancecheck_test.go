package agentsd

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	sdk "github.com/coder/acp-go-sdk"
)

func setProbe(d *Daemon, probe func(context.Context, string, *wire.AccountProfile, map[string]bool) bool) {
	d.allowMu.Lock()
	d.allowProbe = probe
	d.allowMu.Unlock()
}

func putOut(d *Daemon, s wire.AllowanceState) { //nolint:gocritic // hugeParam: callers pass values that have no address
	d.allowMu.Lock()
	d.allowancesLocked()[s.CredentialKey] = s
	d.saveAllowancesLocked()
	d.allowMu.Unlock()
}

func outState(key string, changedAt, retry time.Time) wire.AllowanceState {
	c, r := wire.DateOf(changedAt), wire.DateOf(retry)
	return wire.AllowanceState{
		CredentialKey: key,
		Status: wire.AllowanceStateStatus{Out: &wire.AllowanceStateStatusOut{
			Why: wire.AllowanceStateOutReasonAllowanceSpent, RetryAfter: &r,
		}},
		Since: c, ChangedAt: c, LearnedFrom: wire.AllowanceStateSourceTypedFailure,
		RateLimitStreak: []wire.Date{},
	}
}

func allowanceOf(d *Daemon, key string) (wire.AllowanceState, bool) {
	d.allowMu.Lock()
	defer d.allowMu.Unlock()
	s, ok := d.allowancesLocked()[key]
	return s, ok
}

func waitCheckDone(t *testing.T, d *Daemon, key string) {
	t.Helper()
	waitFor(t, "the allowance check to finish", func() bool {
		d.allowMu.Lock()
		defer d.allowMu.Unlock()
		return !d.allowChecking[key]
	})
}

func near(t *testing.T, got, want time.Time) {
	t.Helper()
	if d := got.Sub(want); d > 3*time.Second || d < -3*time.Second {
		t.Fatalf("got %s, want about %s", got.UTC().Format(time.RFC3339), want.UTC().Format(time.RFC3339))
	}
}

func backHow(d *Daemon, runtime string) string {
	list := logged(d)
	for i := range list {
		e := &list[i]
		if e.Name == "cost.allowance_back" && e.Details["runtime"] == runtime {
			return e.Details["how"]
		}
	}
	return ""
}

func TestAllowanceCheckMarksAvailable(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	setProbe(d, func(context.Context, string, *wire.AccountProfile, map[string]bool) bool { return true })
	at := time.Now()
	key := ownKey("grok")
	// The baseline is the seeded state, not a read after putOut: the host's startup
	// look can ask the credential first, and either look gives the same end state (#8513).
	before := outState(key, at.Add(-5*time.Hour), at.Add(-time.Minute))
	putOut(d, before)
	d.checkDueAllowances(at)
	waitCheckDone(t, d, key)
	s, _ := allowanceOf(d, key)
	if s.Status.Available == nil || s.Status.Out != nil {
		t.Fatalf("status %+v", s.Status)
	}
	if s.LearnedFrom != before.LearnedFrom || len(s.RateLimitStreak) != 0 {
		t.Fatalf("learned %s streak %v", s.LearnedFrom, s.RateLimitStreak)
	}
	if s.ChangedAt == before.ChangedAt || s.Since == before.Since {
		t.Fatal("a pass keeps the old stamps")
	}
	// The check raises cost.allowance_back after it clears allowChecking and unlocks,
	// so the entry can come after waitCheckDone returns (#8427).
	waitFor(t, `cost.allowance_back with how "check"`, func() bool { return backHow(d, "grok") == "check" })
}

func TestAllowanceCheckDefersOnFail(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	setProbe(d, func(context.Context, string, *wire.AccountProfile, map[string]bool) bool { return false })
	at := time.Now()
	key := ownKey("codex")
	putOut(d, outState(key, at.Add(-5*time.Hour), at.Add(-time.Minute)))
	before, _ := allowanceOf(d, key)
	d.checkDueAllowances(at)
	waitCheckDone(t, d, key)
	s, _ := allowanceOf(d, key)
	if s.Status.Out == nil || s.Status.Out.RetryAfter == nil {
		t.Fatalf("status %+v", s.Status)
	}
	if s.ChangedAt != before.ChangedAt || s.Since != before.Since {
		t.Fatal("a fail moves the stamps")
	}
	near(t, s.Status.Out.RetryAfter.Time(), time.Now().Add(retryWithoutATime))
	if how := backHow(d, "codex"); how != "" {
		t.Fatalf("allowance back how %q", how)
	}
}

func TestAllowanceCheckWaitsUntilDue(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	called := 0
	setProbe(d, func(context.Context, string, *wire.AccountProfile, map[string]bool) bool {
		called++
		return true
	})
	at := time.Now()
	waiting := ownKey("cursor")
	putOut(d, outState(waiting, at, at.Add(retryWithoutATime)))
	early := ownKey("copilot")
	putOut(d, outState(early, at, at.Add(-time.Hour)))
	goneID := "gone"
	missing := accountKey("claude", &goneID)
	putOut(d, outState(missing, at.Add(-5*time.Hour), at.Add(-time.Minute)))
	d.checkDueAllowances(at)
	waitCheckDone(t, d, missing)
	if called != 0 {
		t.Fatalf("probe called %d times", called)
	}
	if s, _ := allowanceOf(d, waiting); s.Status.Out == nil || s.Status.Out.RetryAfter.Time().Before(at.Add(retryWithoutATime-time.Second)) {
		t.Fatalf("waiting retry %+v", s.Status.Out)
	}
	s, _ := allowanceOf(d, early)
	near(t, s.Status.Out.RetryAfter.Time(), at.Add(retryWithoutATime))
	gone, _ := allowanceOf(d, missing)
	if gone.Status.Out == nil || gone.ChangedAt != outState(missing, at.Add(-5*time.Hour), at).ChangedAt {
		t.Fatalf("missing account %+v", gone)
	}
	near(t, gone.Status.Out.RetryAfter.Time(), time.Now().Add(retryWithoutATime))
}

func TestAllowanceCheckDropsAStaleResult(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	setProbe(d, func(ctx context.Context, _ string, _ *wire.AccountProfile, _ map[string]bool) bool {
		close(started)
		select {
		case <-release:
			return true
		case <-ctx.Done():
			return false
		}
	})
	at := time.Now()
	key := ownKey("gemini")
	putOut(d, outState(key, at.Add(-5*time.Hour), at.Add(-time.Minute)))
	d.checkDueAllowances(at)
	select {
	case <-started:
	case <-afterLimit(t):
		waitFailed(t, "probe did not start")
	}
	d.markOut(key, wire.AllowanceStateOutReasonAllowanceSpent, nil, wire.AllowanceStateSourceTypedFailure, nil)
	letGo()
	waitCheckDone(t, d, key)
	s, _ := allowanceOf(d, key)
	if s.Status.Out == nil {
		t.Fatal("a stale pass marked the runtime available")
	}
	if how := backHow(d, "gemini"); how != "" {
		t.Fatalf("allowance back how %q", how)
	}
}

func TestAllowanceCheckSkipsModelsStillOut(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	var got map[string]bool
	setProbe(d, func(_ context.Context, _ string, _ *wire.AccountProfile, skip map[string]bool) bool {
		got = maps.Clone(skip)
		return false
	})
	at := time.Now()
	key := ownKey("antigravity")
	s := outState(key, at.Add(-5*time.Hour), at.Add(-time.Minute))
	s.ModelsOut = []wire.AllowanceStateModelOut{
		{Model: "big", RetryAfter: wire.DateOf(at.Add(time.Hour))},
		{Model: "old", RetryAfter: wire.DateOf(at.Add(-time.Hour))},
	}
	putOut(d, s)
	d.checkDueAllowances(at)
	waitCheckDone(t, d, key)
	if !got["big"] || got["old"] {
		t.Fatalf("skip %v", got)
	}
}

func TestReadOnlyChoiceAndProbeModel(t *testing.T) {
	t.Parallel()
	mode := "mode"
	model := "model"
	modes := func(raw string) []wire.ConfigOption {
		return []wire.ConfigOption{{ID: "mode", Type: "select", Category: &mode, Options: wire.JSONValue(raw)}}
	}
	id, value, hasMode, ok := readOnlyChoice(modes(`[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"}]`))
	if id != "mode" || value != "plan" || !hasMode || !ok {
		t.Fatalf("plan: %s %s %v %v", id, value, hasMode, ok)
	}
	_, value, _, ok = readOnlyChoice(modes(`[{"value":"acceptEdits#read-only","name":"Read only"}]`))
	if value != "acceptEdits#read-only" || !ok {
		t.Fatalf("hashed read-only: %s %v", value, ok)
	}
	_, _, hasMode, ok = readOnlyChoice(modes(`[{"value":"plan#default","name":"Plan"}]`))
	if !hasMode || ok {
		t.Fatalf("no read-only mode: has %v ok %v", hasMode, ok)
	}
	_, _, hasMode, ok = readOnlyChoice(nil)
	if hasMode || !ok {
		t.Fatalf("no mode option: has %v ok %v", hasMode, ok)
	}
	models := func(raw string) []wire.ConfigOption {
		return []wire.ConfigOption{{ID: "model", Type: "select", Category: &model, Options: wire.JSONValue(raw)}}
	}
	id, value, ok = probeModel(models(`[{"value":"gemini-flash","name":"Flash"},{"value":"gemini-flash-lite","name":"Flash lite"}]`), nil)
	if id != "model" || value != "gemini-flash-lite" || !ok {
		t.Fatalf("rank %s %s %v", id, value, ok)
	}
	_, value, ok = probeModel(models(`[{"value":"opus","name":"Opus","description":"Fast and affordable"},{"value":"huge","name":"Huge"}]`), nil)
	if value != "opus" || !ok {
		t.Fatalf("description %s %v", value, ok)
	}
	_, value, ok = probeModel(models(`[{"name":"group","options":[{"value":"gpt-5-nano","name":"Nano"},{"value":"gpt-5","name":"GPT-5"}]}]`), nil)
	if value != "gpt-5-nano" || !ok {
		t.Fatalf("group %s %v", value, ok)
	}
	_, _, ok = probeModel(models(`[{"value":"gpt-5-nano","name":"Nano"},{"value":"gpt-5-mini","name":"Mini"}]`), map[string]bool{"gpt-5-nano": true})
	if !ok {
		t.Fatal("skip left no model")
	}
	_, value, _ = probeModel(models(`[{"value":"gpt-5-nano","name":"Nano"},{"value":"gpt-5-mini","name":"Mini"}]`), map[string]bool{"gpt-5-nano": true})
	if value != "gpt-5-mini" {
		t.Fatalf("skip %s", value)
	}
	_, _, ok = probeModel(models(`[{"value":"opus","name":"Opus"}]`), nil)
	if ok {
		t.Fatal("no small model still picks one")
	}
	_, _, ok = probeModel(modes(`[{"value":"plan","name":"Plan"}]`), nil)
	if ok {
		t.Fatal("a mode option is not a model")
	}
}

func TestAllowanceCheckPassed(t *testing.T) {
	t.Parallel()
	if !allowanceCheckPassed("grok", sdk.StopReasonEndTurn, nil, nil, " OK. ") {
		t.Fatal("OK. passes")
	}
	if allowanceCheckPassed("grok", sdk.StopReasonEndTurn, nil, nil, "okay") {
		t.Fatal("okay passes")
	}
	if allowanceCheckPassed("grok", sdk.StopReasonCancelled, nil, nil, "ok") {
		t.Fatal("a cancelled turn passes")
	}
	failure := &sessionFailure{ID: "1", Category: "limit", Severity: "error", Title: "out"}
	if allowanceCheckPassed("grok", sdk.StopReasonEndTurn, failure, nil, "ok") {
		t.Fatal("a failure passes")
	}
	warning := &sessionFailure{ID: "2", Category: "limit", Severity: "warning", Title: "retrying"}
	if !allowanceCheckPassed("grok", sdk.StopReasonEndTurn, warning, nil, "ok") {
		t.Fatal("a warning fails the check")
	}
	other := &sessionFailure{ID: "3", Category: "access", Severity: "error", Title: "sign in"}
	if allowanceCheckPassed("grok", sdk.StopReasonEndTurn, other, nil, "ok") {
		t.Fatal("an error that is not a limit passes")
	}
	status := "rejected"
	window := &wire.RateLimitInfo{Status: &status}
	if allowanceCheckPassed("claude", sdk.StopReasonEndTurn, nil, window, "ok") {
		t.Fatal("a rejected window passes")
	}
}
