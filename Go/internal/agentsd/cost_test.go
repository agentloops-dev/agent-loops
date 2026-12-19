package agentsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports SpendLedgerTests, LimitStoreTests and UsageLedgerTests: a session's running cost
// banked by what it rose, a turn's tokens on the day and the charts, and limits set, kept
// and taken away. cost/setLimits now writes your layer, not limits.json (#2957, FR-012):
// limits.json is not read for enforcement any more, so a corrupt copy of it no longer
// fails anything closed (policy_test.go covers your layer's own signature checks instead).

func TestCostIsBankedAndLimitsKept(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, c := start(t, root)
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	a := seeded(t, d, t.TempDir(), nil)
	d.bankSessionCost(a.ID, wire.Cost{Amount: 0.25, Currency: "USD"})
	d.bankSessionCost(a.ID, wire.Cost{Amount: 0.75, Currency: "USD"}) // the session's total: 0.5 more
	read := int64(100)
	d.bankTurnUsage(a.ID, wire.TurnUsage{TotalTokens: 1300, InputTokens: 1000, OutputTokens: 300, CachedReadTokens: &read})
	var st wire.CostState
	mustUnmarshal(t, c.call(t, 1, "cost/state", nil), &st)
	if st.Today["USD"] != 0.75 || st.TokensToday != 1200 || st.Day != time.Now().Format("2006-01-02") {
		t.Fatalf("%+v", st)
	}
	got := d.Store.Agent(a.ID)
	if got.CostToDate["USD"] != 0.75 || *got.TokensToDate != 1200 || got.LastTurnUsage.InputTokens != 1000 {
		t.Fatalf("%+v", got)
	}
	b, _ := os.ReadFile(filepath.Join(root, "spend.json"))
	if !strings.Contains(string(b), `"days":{"`+st.Day+`":{"USD":0.75}}`) {
		t.Fatalf("%s", b)
	}
	var h wire.UsageHistory
	mustUnmarshal(t, c.call(t, 2, "usage/history", nil), &h)
	day := h.Days[st.Day]["claude"]
	if day.Cost["USD"] != 0.75 || day.InputTokens != 1000 || day.Turns != 1 || h.Now == "" || !sameZone(h.TimeZone) {
		t.Fatalf("%+v", h)
	}
	// Limits: set, a key left alone when absent, taken away with null.
	mustUnmarshal(t, c.call(t, 3, "cost/setLimits", map[string]any{"daily": map[string]any{"amount": 5, "currency": "USD"}, "perAgentTokens": 100000}), &st)
	if st.Limits.Daily == nil || st.Limits.Daily.Amount != 5 || *st.Limits.PerAgentTokens != 100000 {
		t.Fatalf("%+v", st.Limits)
	}
	st = wire.CostState{}
	mustUnmarshal(t, c.call(t, 4, "cost/setLimits", map[string]any{"daily": nil}), &st)
	if st.Limits.Daily != nil || st.Limits.PerAgentTokens == nil {
		t.Fatalf("%+v", st.Limits)
	}
	var m wire.Achievements
	mustUnmarshal(t, c.call(t, 5, "achievements/state", nil), &m)
	var th wire.TimeHistory
	mustUnmarshal(t, c.call(t, 6, "time/history", nil), &th)
	if m.Earned == nil || th.Hours == nil || th.Now == "" || !sameZone(th.TimeZone) {
		t.Fatalf("%+v %+v", m, th)
	}
}

func sameZone(z *string) bool {
	want := zoneName()
	return (z == nil) == (want == nil) && (z == nil || *z == *want)
}

// The histories say the zone their stamps are in, so a viewer elsewhere can move them into
// its own day (#1267).
func TestNamedZone(t *testing.T) {
	t.Parallel()

	utc := func() time.Time { return time.Date(2026, 10, 17, 2, 41, 0, 0, time.UTC) }
	pdt := func() time.Time { return time.Date(2026, 10, 16, 19, 41, 0, 0, time.FixedZone("PDT", -7*3600)) }
	noLink := func(string) (string, error) { return "", os.ErrNotExist }
	link := func(to string) func(string) (string, error) { return func(string) (string, error) { return to, nil } }
	env := func(tz string, set bool) func(string) (string, bool) {
		return func(string) (string, bool) { return tz, set }
	}
	for _, c := range []struct {
		name     string
		env      func(string) (string, bool)
		readlink func(string) (string, error)
		now      func() time.Time
		want     string
	}{
		{"TZ names a zone", env("America/Los_Angeles", true), noLink, pdt, "America/Los_Angeles"},
		{"TZ with a colon", env(":Europe/London", true), noLink, utc, "Europe/London"},
		{"TZ empty is UTC", env("", true), noLink, utc, "UTC"},
		{"TZ a path", env("/usr/share/zoneinfo/Asia/Kolkata", true), noLink, utc, "Asia/Kolkata"},
		{"macOS link", env("", false), link("/var/db/timezone/zoneinfo/America/Los_Angeles"), pdt, "America/Los_Angeles"},
		{"Linux link", env("", false), link("../usr/share/zoneinfo/Etc/UTC"), utc, "Etc/UTC"},
		{"container with no zone", env("", false), noLink, utc, "UTC"},
		{"nothing to name", env("", false), noLink, pdt, ""},
	} {
		got := namedZone(c.env, c.readlink, c.now)
		if (got == nil) != (c.want == "") || (got != nil && *got != c.want) {
			t.Errorf("%s: %v, want %q", c.name, got, c.want)
		}
	}
}

// A turn with tokens and no price is priced from the model price table, marked estimated, and
// is not a turn without a price (#5524). It does not count against the dollar budget. A model
// the table lacks stays not priced.
func TestTokensOnlyTurnIsEstimated(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, c := start(t, root)
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	codex := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.RuntimeID = "codex"
		a.StartOptions.Values["model"] = wire.JSONValue(`"gpt-5-codex/high"`)
	})
	unknown := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.RuntimeID = "cursor"
		a.StartOptions.Values["model"] = wire.JSONValue(`"no-such-model"`)
	})
	read := int64(200_000)
	// 1M in (200k of it from cache), 100k out: gpt-5-codex is $1.25 in, $0.125 cache read, $10 out a million.
	d.bankTurnUsage(codex.ID, wire.TurnUsage{TotalTokens: 1_100_000, InputTokens: 1_000_000, OutputTokens: 100_000, CachedReadTokens: &read})
	d.bankTurnUsage(unknown.ID, wire.TurnUsage{TotalTokens: 10, InputTokens: 5, OutputTokens: 5})
	want := 0.8*1.25 + 0.2*0.125 + 0.1*10

	var h wire.UsageHistory
	mustUnmarshal(t, c.call(t, 1, "usage/history", nil), &h)
	day := h.Days[time.Now().Format("2006-01-02")]
	got := day["codex"]
	if !nearUSD(got.Cost["USD"], want) || !nearUSD(got.EstimatedCost["USD"], want) || got.EstimatedTurns == nil || *got.EstimatedTurns != 1 || got.UnpricedTurns != 0 {
		t.Fatalf("codex: %+v, want $%v estimated", got, want)
	}
	if other := day["cursor"]; other.UnpricedTurns != 1 || len(other.Cost) != 0 || other.EstimatedTurns != nil {
		t.Fatalf("cursor: %+v", other)
	}
	// The usage and estimated charge rows the control plane gets say the same.
	d.lineageSettle(2 * time.Second)
	d.reportMu.Lock()
	var row wire.UsageRollupRow
	for _, rows := range d.reportLocked().Hours {
		for _, r := range rows {
			if r.Runtime == "codex" {
				addRollupRow(&row, &r)
			}
		}
	}
	d.reportMu.Unlock()
	if !nearUSD(row.EstimatedCost["USD"], want) || row.EstimatedTurns == nil || *row.EstimatedTurns != 1 {
		t.Fatalf("report row: %+v", row)
	}
	// Not a dollar budget's spend.
	var st wire.CostState
	mustUnmarshal(t, c.call(t, 2, "cost/state", nil), &st)
	if st.Today["USD"] != 0 {
		t.Fatalf("spend today %+v", st.Today)
	}
}

func nearUSD(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
