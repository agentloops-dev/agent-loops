package agentsd

import (
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestWeightedAutoDrawAndEligibility(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	d, _ := start(t, t.TempDir())
	weighted := wire.AutoSelectionModeWeighted
	settings := wire.AutoSettings{
		SelectionMode: &weighted,
		Order:         []string{"codex", "claude"},
		Weights:       map[string]int64{"claude": 3, "codex": 2, "grok": 0, "unknown": 100},
	}
	for _, rt := range catalog {
		switch rt.ID {
		case "claude", "codex", "grok":
		default:
			settings.Excluded = append(settings.Excluded, rt.ID)
		}
	}
	var needs wire.ACPPromptCapabilities
	check := func(ticket, total int64, want string) []wire.AutoSkip {
		t.Helper()
		id, _, skipped := d.pickRuntime(d.autoLevels(nil), nil, needs, "", settings, false, func(sum int64) int64 {
			if sum != total || total == 0 {
				t.Fatalf("draw total = %d, want %d", sum, total)
			}
			return ticket
		})
		if id != want {
			t.Fatalf("ticket %d of %d picked %q, want %q: %+v", ticket, total, id, want, skipped)
		}
		return skipped
	}
	for ticket, want := range []string{"claude", "claude", "claude", "codex", "codex"} {
		check(int64(ticket), 5, want)
	}
	yes, no := true, false
	d.noteAccount("claude", false, wire.ACPPromptCapabilities{Image: &no})
	d.noteAccount("codex", false, wire.ACPPromptCapabilities{Image: &yes})
	needs.Image = &yes
	check(1, 2, "codex")
	needs.Image = nil
	slices.Reverse(settings.Order)
	check(3, 5, "codex")
	out(d, "codex", true)
	check(2, 3, "claude")
	out(d, "claude", false)
	check(1, 2, "codex")
	settings.Excluded = append(settings.Excluded, "codex")
	skipped := check(0, 0, "")
	for _, reason := range []string{"Claude: out", "Codex: left out", "Grok: weight is 0"} {
		if msg := noRuntime(skipped).Error(); !strings.Contains(msg, reason) {
			t.Fatalf("missing %q in %q", reason, msg)
		}
	}
}

func TestWeightedAutoSettingsAndPickSurviveRestart(t *testing.T) {
	t.Parallel()
	fakeRuntimes(t)
	root := t.TempDir()
	d, c := start(t, root)
	mode := wire.AutoSelectionModeWeighted
	settings := wire.AutoSettings{
		SelectionMode: &mode,
		Order:         []string{"claude", "codex", "unknown"},
		Weights:       map[string]int64{"claude": 0, "codex": 2, "unknown": 7},
	}
	for _, rt := range catalog {
		if rt.ID != "claude" && rt.ID != "codex" {
			settings.Excluded = append(settings.Excluded, rt.ID)
		}
	}
	if err := d.applyAutoPart(mustJSON(settings)); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{
		"runtimeID": "auto", "cwd": "file://" + t.TempDir(), "prompt": "hello",
		"requestID": "018f3e7a-a123-7234-8456-123456789abc",
	}
	var id wire.UUID
	mustUnmarshal(t, c.call(t, 1, "agents/start", request), &id)
	waitFor(t, "the first turn's end", func() bool { return d.Store.Agent(id).State == wire.AgentStateFinished })
	d.Shutdown()

	d, c = start(t, root)
	var saved wire.AutoSettings
	mustUnmarshal(t, c.call(t, 2, "auto/state", map[string]any{}), &saved)
	if saved.SelectionMode == nil || *saved.SelectionMode != mode || saved.Weights["unknown"] != 7 ||
		saved.Weights["claude"] != 0 || saved.Weights["codex"] != 2 || !slices.Equal(saved.Order, settings.Order) {
		t.Fatalf("Auto settings after restart: %+v", saved)
	}
	if a := d.Store.Agent(id); a == nil || a.Auto == nil || a.Auto.RuntimeID != "codex" {
		t.Fatalf("Auto pick after restart: %+v", a)
	}

	settings.Weights["codex"] = 0
	if err := d.applyAutoPart(mustJSON(settings)); err != nil {
		t.Fatal(err)
	}
	var retried wire.UUID
	mustUnmarshal(t, c.call(t, 3, "agents/start", request), &retried)
	if retried != id {
		t.Fatalf("start retry returned %s, want %s", retried, id)
	}
	delete(request, "requestID")
	err := c.callError(t, 4, "agents/start", request)
	if err == nil || err.Code != wire.FailureAutoNoRuntime || !strings.Contains(err.Message, "weight is 0") {
		t.Fatalf("start with zero eligible weight: %+v", err)
	}
}
