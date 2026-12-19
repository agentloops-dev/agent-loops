package spendreport

import (
	"encoding/csv"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// statementRows is a month of two people on two projects in two centres: direct AI with an
// estimate and a seat fee, compute, overhead of no centre, Unassigned and a correction.
func statementRows() []wire.ReportRow {
	agents, docs := "agents", "docs"
	epic := "github:acme/agents#10"
	compute := wire.ChargeKindCompute
	model := "claude-opus-5-5"
	return []wire.ReportRow{
		{At: "2026-10-31", Person: "u1", Runtime: "claude", Project: &agents, Cost: map[string]float64{"USD": 99},
			Charge: &wire.ChargeWork{Project: agents, Method: wire.ChargeMethodDirect}},
		{At: "2026-11-03", Person: "u1", PersonName: "Ann", Host: "M1", HostName: "ann-mac", Folder: "agents", Runtime: "claude",
			Project: &agents, Cost: map[string]float64{"USD": 10}, EstimatedCost: map[string]float64{"USD": 2}, SeatCost: map[string]float64{"USD": 3},
			InputTokens: 1000, OutputTokens: 200,
			Charge: &wire.ChargeWork{Project: agents, Method: wire.ChargeMethodDirect, Epic: &epic, Model: &model, Node: &wire.LineageNode{Kind: "issue", Ref: "github:acme/agents#11"}}},
		{At: "2026-11-03", Person: "u2", PersonName: "Bo", Host: "M2", HostName: "bo-box", Folder: "docs", Runtime: "codex",
			Project: &docs, Cost: map[string]float64{"USD": 30, "EUR": 4}, OutputTokens: 50,
			Charge: &wire.ChargeWork{Project: docs, Method: wire.ChargeMethodDirect}},
		{At: "2026-11-03", Person: "u2", Host: "M2", HostName: "bo-box", Folder: "docs", Project: &docs, Cost: map[string]float64{"USD": 1},
			Charge: &wire.ChargeWork{Project: docs, Method: wire.ChargeMethodDirect, Kind: &compute}},
		{At: "2026-11-03", Person: "u3", Host: "M3", HostName: "lead-box", Runtime: "claude", Cost: map[string]float64{"USD": 8},
			Charge: &wire.ChargeWork{Method: wire.ChargeMethodOverhead}},
		{At: "2026-11-03", Person: "u3", Host: "M3", HostName: "lead-box", Cost: map[string]float64{"USD": 2},
			Charge: &wire.ChargeWork{Method: wire.ChargeMethodIdle, Kind: &compute}},
		{At: "2026-11-04", Person: "u1", Host: "M1", HostName: "ann-mac", Runtime: "claude", Cost: map[string]float64{"USD": 5},
			Charge: &wire.ChargeWork{Method: wire.ChargeMethodUnassigned}},
		{At: "2026-11-05", Person: "u1", Host: "M1", HostName: "ann-mac", Runtime: "claude", Project: &agents, Cost: map[string]float64{"USD": -1},
			Charge: &wire.ChargeWork{Project: agents, Method: wire.ChargeMethodDirect, Adjustment: new(true)}},
		{At: "2026-12-01", Person: "u1", Runtime: "claude", Project: &agents, Cost: map[string]float64{"USD": 77},
			Charge: &wire.ChargeWork{Project: agents, Method: wire.ChargeMethodDirect}},
	}
}

func statementResolver() Resolver {
	return NewResolver([]wire.CostCentreRule{
		{From: "2026-01-01", Match: wire.CostCentreMatchProject, Value: "agents", Centre: "platform"},
		{From: "2026-01-01", Match: wire.CostCentreMatchProject, Value: "docs", Centre: "content"},
	})
}

func table(t *testing.T, tables []wire.ReportStatementTable, currency string) wire.ReportStatementTable {
	t.Helper()
	for i := range tables {
		if tables[i].Currency == currency {
			return tables[i]
		}
	}
	t.Fatalf("no %s table in %+v", currency, tables)
	return wire.ReportStatementTable{}
}

func line(t *testing.T, lines []wire.ReportStatementLine, key string) wire.ReportStatementLine {
	t.Helper()
	for _, l := range lines {
		if l.Key == key {
			return l
		}
	}
	t.Fatalf("no line %q in %+v", key, lines)
	return wire.ReportStatementLine{}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestStatementOfTheWholeScopeAddsUpTheMonthOnly(t *testing.T) {
	tables, text, count := Statement(StatementInput{Month: "2026-11", Rows: statementRows(), Resolve: statementResolver(), AccountID: "acme", AccountName: "Acme"})
	usd := table(t, tables, "USD")
	// 10 + 30 + 1 + 8 + 2 + 5 - 1; October and December are not in it.
	if !near(usd.Total.Total, 55) || usd.Total.Shared != 0 {
		t.Fatalf("total = %+v, want 55 direct", usd.Total)
	}
	claude := line(t, usd.Lines, "ai:claude")
	if !near(claude.Direct, 7) || claude.Estimated == nil || claude.Name != "AI: Anthropic (claude)" {
		t.Errorf("claude = %+v, want 7 with an estimate", claude)
	}
	if seat := line(t, usd.Lines, "seat:claude"); !near(seat.Direct, 3) || seat.SeatSpread == nil {
		t.Errorf("seat = %+v", seat)
	}
	if c := line(t, usd.Lines, "correction"); !near(c.Direct, -1) {
		t.Errorf("correction = %+v", c)
	}
	if u := line(t, usd.Lines, "unassigned"); !near(u.Direct, 5) {
		t.Errorf("unassigned = %+v", u)
	}
	if last := usd.Work[len(usd.Work)-1]; last.Key != ":unassigned" {
		t.Errorf("work ends with %+v, want Unassigned last", last)
	}
	if eur := table(t, tables, "EUR"); !near(eur.Total.Total, 4) {
		t.Errorf("EUR = %+v", eur.Total)
	}
	records, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records)-1 != count {
		t.Fatalf("count %d, csv has %d lines", count, len(records)-1)
	}
	col := map[string]int{}
	for i, name := range records[0] {
		col[name] = i
	}
	sum := 0.0
	corrections := 0
	for _, r := range records[1:] {
		if r[col["BillingCurrency"]] != "USD" {
			continue
		}
		n, _ := strconv.ParseFloat(r[col["BilledCost"]], 64)
		sum += n
		if r[col["ChargeClass"]] == "Correction" {
			corrections++
		}
	}
	if !near(sum, 55) || corrections != 1 {
		t.Errorf("csv adds up to %v with %d corrections, want 55 and 1", sum, corrections)
	}
}

func TestCentreStatementTakesItsPartOfSharedSpend(t *testing.T) {
	// On 3 Nov platform's direct is 10 and content's 31 (USD): of the 8 overhead and 2 idle of
	// no centre, platform takes 10/41.
	tables, text, _ := Statement(StatementInput{Month: "2026-11", Rows: statementRows(), Resolve: statementResolver(),
		Keep: func(c string) bool { return c == "platform" }, ShareTo: "platform", ShowPeople: func(string) bool { return false }})
	usd := table(t, tables, "USD")
	if !near(usd.Total.Direct, 9) || !near(usd.Total.Shared, 10*10.0/41) {
		t.Fatalf("total = %+v, want 9 direct and %v shared", usd.Total, 10*10.0/41)
	}
	if o := line(t, usd.Lines, "overhead"); o.Direct != 0 || !near(o.Shared, 8*10.0/41) {
		t.Errorf("overhead = %+v", o)
	}
	if s := line(t, usd.Work, ":shared"); s.Name != "Shared cost" || !near(s.Shared, 10*10.0/41) {
		t.Errorf("shared work = %+v", s)
	}
	if strings.Contains(text, "ann-mac") || strings.Contains(text, "lead-box") || strings.Contains(text, ",u1,") {
		t.Errorf("a centre with totals only names people:\n%s", text)
	}
	if !strings.Contains(text, SharedMethod) {
		t.Errorf("no shared line in\n%s", text)
	}
	if _, ok := tablesHas(tables, "EUR"); ok {
		t.Errorf("platform has no EUR spend: %+v", tables)
	}
}

func TestEmptyStatementHasTheHeaderOnly(t *testing.T) {
	tables, text, count := Statement(StatementInput{Month: "2025-01", Rows: statementRows(), Resolve: statementResolver()})
	if len(tables) != 0 || count != 0 || strings.Count(text, "\n") != 1 {
		t.Fatalf("tables %+v, count %d, csv %q", tables, count, text)
	}
}

func tablesHas(tables []wire.ReportStatementTable, currency string) (wire.ReportStatementTable, bool) {
	for i := range tables {
		if tables[i].Currency == currency {
			return tables[i], true
		}
	}
	return wire.ReportStatementTable{}, false
}

// TestStatementFOCUSValidator checks the CSV with the FinOps Foundation's FOCUS validator
// (focus-validator on PyPI, MIT), against FOCUS 1.3. scripts/focus-validator.sh installs the
// pinned version in a venv of its own and runs this test with FOCUS_VALIDATOR set; with none it
// is skipped.
func TestStatementFOCUSValidator(t *testing.T) {
	validator := os.Getenv("FOCUS_VALIDATOR")
	if validator == "" {
		t.Skip("FOCUS_VALIDATOR is not set: scripts/focus-validator.sh runs this test")
	}
	_, text, _ := Statement(StatementInput{Month: "2026-11", Rows: statementRows(), Resolve: statementResolver(),
		Keep: func(c string) bool { return c == "platform" || c == "" }, ShareTo: "platform", AccountID: "acme", AccountName: "Acme"})
	dir := t.TempDir()
	data := filepath.Join(dir, "statement.csv")
	if err := os.WriteFile(data, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	// What a statement has: named accounts, split cost (shared spend), usage, runtime accounts,
	// machines and tags. No commitment discount, reservation, contract, region or price list.
	args := []string{"--data-file", data, "--validate-version", "1.3.0.1", "--show-violations", "--applicability-criteria",
		"ACCOUNT_NAMING_SUPPORTED,DATA_GENERATOR_SPLIT_COST_ALLOCATION_SUPPORTED,USAGE_MEASUREMENT_SUPPORTED,SUB_ACCOUNT_SUPPORTED," +
			"BILLING_BASED_ON_PROVISIONED_RESOURCES_SUPPORTED,TAGGING_SUPPORTED"}
	if rules := os.Getenv("FOCUS_RULES"); rules != "" {
		args = append(args, "--rule-set-path", rules, "--block-download")
	}
	cmd := exec.Command(validator, args...) //nolint:gosec // G702: the validator the test's runner named
	cmd.Dir = os.Getenv("FOCUS_VALIDATOR_DIR")
	out, err := cmd.CombinedOutput()
	var failed []string
	for l := range strings.SplitSeq(string(out), "\n") {
		if strings.HasPrefix(l, "❌") && !validatorBug(l) {
			failed = append(failed, l)
		}
	}
	if len(failed) > 0 {
		t.Fatalf("focus-validator: %v\n%s", err, strings.Join(failed, "\n"))
	}
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		t.Fatalf("focus-validator: %v\n%s", err, strings.Join(lines[max(0, len(lines)-30):], "\n"))
	}
}

// validatorBug says whether a failed rule is one that focus-validator 2.2.1's FOCUS 1.3.0.1 rule
// file gets wrong for every dataset with no capacity reservation or SKU price:
// CapacityReservationStatus-C-004-C keeps its condition under "AND", which the tool does not
// read, so it applies to every line; PricingCurrencyContractedUnitPrice-C-012-C's condition is
// "SkuPriceId is null", the opposite of its own text ("when SkuPriceId is not null").
func validatorBug(line string) bool {
	for _, rule := range []string{"CAU-CapacityReservationStatus-C-002-C", "CAU-CapacityReservationStatus-C-004-C",
		"CAU-PricingCurrencyContractedUnitPrice-C-003-M", "CAU-PricingCurrencyContractedUnitPrice-C-012-C"} {
		if strings.Contains(line, rule+":") {
			return true
		}
	}
	return false
}
