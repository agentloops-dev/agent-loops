package agentsd

import (
	"maps"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAllowanceEventsAcrossRestart(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, _ := start(t, root)
	first := accountKey("claude", new("first"))
	second := accountKey("claude", new("second"))
	at := time.Now().UTC().Truncate(time.Second)
	reset := at.Add(time.Hour)
	report := func(d *Daemon, key, window string, used float64, resets time.Time) {
		d.notePlanWindow(&live{}, key, &wire.RateLimitInfo{
			RateLimitType: &window, Utilization: &used, ResetsAt: new(wire.DateOf(resets)),
		})
	}
	check := func(d *Daemon, want ...map[string]string) {
		t.Helper()
		var got []wire.Event
		for _, e := range logged(d) {
			switch e.Name {
			case "cost.allowance_low", "cost.allowance_ok":
				got = append(got, e)
			case "cost.allowance_out", "cost.allowance_back":
				t.Fatalf("unexpected event %s", e.Name)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("got %d allowance events, want %d: %+v", len(got), len(want), got)
		}
		for i, fields := range want {
			event := got[len(got)-1-i]
			name := "cost.allowance_ok"
			if fields["reason"] != "" {
				name = "cost.allowance_low"
			}
			if event.Name != name || event.Count != 1 || !maps.Equal(event.Details, fields) {
				t.Fatalf("event %d = %s (count %d) %v, want %s %v", i, event.Name, event.Count, event.Details, name, fields)
			}
		}
	}

	report(d, first, "five_hour", 0.9, reset)
	check(d)
	report(d, first, "five_hour", 0.91, reset)
	report(d, first, "five_hour", 0.85, reset)
	report(d, first, "seven_day", 0.1, at.Add(7*24*time.Hour))
	report(d, second, "five_hour", 0.6, reset)
	firstLow := map[string]string{"runtime": "claude", "account": "first", "left": "0.09",
		"reason": "low", "resets_at": reset.Format(time.RFC3339)}
	check(d, firstLow)
	d.Shutdown()

	d, _ = start(t, root)
	report(d, first, "five_hour", 0.91, reset)
	check(d, firstLow)

	report(d, second, "five_hour", 0.95, reset)
	secondLow := map[string]string{"runtime": "claude", "account": "second", "left": "0.05",
		"reason": "low", "resets_at": reset.Format(time.RFC3339)}
	newReset := reset.Add(5 * time.Hour)
	report(d, first, "five_hour", 0.8, newReset)
	report(d, first, "five_hour", 0.65, newReset)
	firstOK := map[string]string{"runtime": "claude", "account": "first", "left": "0.2",
		"resets_at": newReset.Format(time.RFC3339)}
	check(d, firstLow, secondLow, firstOK)
}

func TestAllowanceForecastRecoveryMargin(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	reading := wire.AllowanceReading{Window: new("seven_day"), At: wire.DateOf(at),
		ResetsAt: new(wire.DateOf(at.Add(4 * 24 * time.Hour)))}
	key := ownKey("claude")
	reading.Used = new(0.65)
	low, event := allowanceCrossing(key, nil, reading)
	if event == nil || event.Name != "cost.allowance_low" || event.Details["reason"] != "on_course" ||
		event.Details["account"] != "sign-in" {
		t.Fatalf("forecast warning = %+v", event)
	}
	// With four days left, recovery requires a forecast of at least 4.4 days to exhaustion.
	reading.Used = new(0.42) // 4.14 days.
	low, event = allowanceCrossing(key, low, reading)
	if event != nil || len(low) != 1 {
		t.Fatalf("recovered before the forecast cleared the margin: %+v", event)
	}
	reading.Used = new(0.40) // 4.5 days.
	low, event = allowanceCrossing(key, low, reading)
	if len(low) != 0 || event == nil || event.Name != "cost.allowance_ok" {
		t.Fatalf("forecast recovery = %+v, low windows = %v", event, low)
	}
}

func TestAllowanceEventsFilterByCredential(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"cost.allowance_low", "cost.allowance_ok", "cost.allowance_out", "cost.allowance_back"} {
		filter, problem := parsePattern(name, map[string][]string{"runtime": {"claude"}, "account": {"first"}})
		if problem != "" {
			t.Fatalf("%s: %s", name, problem)
		}
		for _, key := range []string{"claude:account:first", "claude:account:second", "codex:account:first", ownKey("claude")} {
			event := wire.Event{Name: name, Scope: macScope(), Details: allowanceEventDetails(key)}
			if filter.matches(event) != (key == "claude:account:first") {
				t.Errorf("%s: unexpected match result for %s", name, key)
			}
		}
	}
}
