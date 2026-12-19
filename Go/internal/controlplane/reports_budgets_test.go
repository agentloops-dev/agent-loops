package controlplane

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Budgets (#5522): an admin sets budgets of the organisation, a project or a cost centre, a day
// or a month, Warn only or Stop; Spend shows each under its lens; a Stop budget reached goes to
// the machines on machine/user with the projects it covers, and is lifted when it is no longer.
func TestBudgets(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	users := &hostUsers{}
	p.told = users.heard
	p.host("OWNERS-MAC")
	_, admin := p.client("Owner's window")
	bea := p.invite(admin, "Bea", wire.UserRoleMember)
	beas := p.machine(bea, "BEAS-MAC")
	host := beas.member.Host
	var shop, docs wire.Project
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Shop"}), &shop))
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Docs"}), &docs))
	today := time.Now().UTC().Format(usageDayLayout)
	call(t, admin, "", "reports/setCostCentres", wire.CostCentres{
		Centres: []wire.CostCentre{{ID: "platform", Name: "Platform", Holders: []string{bea.id}}},
		Rules:   []wire.CostCentreRule{{From: today, Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "platform"}}})

	setPolicy := func(policy wire.ReportPolicy) wire.ReportPolicy {
		t.Helper()
		var out wire.ReportPolicy
		must(t, json.Unmarshal(call(t, admin, "", "reports/setPolicy", policy), &out))
		return out
	}
	of := func(id string) *string { return &id }

	// A client before #5522 sends only budgetsUSD: the organisation's monthly budget, Warn only.
	got := setPolicy(wire.ReportPolicy{BudgetsUSD: map[string]float64{"org": 400}})
	if len(got.Budgets) != 1 || got.Budgets[0].ID != "org:month" || got.Budgets[0].Mode != wire.BudgetModeWarn || got.BudgetsUSD["org"] != 400 {
		t.Fatalf("%+v", got)
	}

	// Budgets name a project or centre that is there, one for each period, more than nothing.
	for _, bad := range []struct {
		budgets []wire.Budget
		words   string
	}{
		{[]wire.Budget{{Scope: wire.BudgetScopeProject, Of: of("nowhere"), Amount: 5, Period: wire.BudgetPeriodDay}}, "no project nowhere"},
		{[]wire.Budget{{Scope: wire.BudgetScopeCentre, Of: of("nowhere"), Amount: 5, Period: wire.BudgetPeriodDay}}, "no cost centre"},
		{[]wire.Budget{{Scope: wire.BudgetScopeOrg, Amount: 0, Period: wire.BudgetPeriodDay}}, "more than 0"},
		{[]wire.Budget{{Scope: wire.BudgetScopeOrg, Amount: 1, Period: wire.BudgetPeriodDay}, {Scope: wire.BudgetScopeOrg, Amount: 2, Period: wire.BudgetPeriodDay}}, "one budget a day"},
	} {
		if e := callError(t, admin, "", "reports/setPolicy", wire.ReportPolicy{BudgetsUSD: map[string]float64{}, Budgets: bad.budgets}); !strings.Contains(e, bad.words) {
			t.Fatalf("%q: %s", bad.words, e)
		}
	}
	if e := callError(t, bea.window, "", "reports/setPolicy", wire.ReportPolicy{BudgetsUSD: map[string]float64{}}); !strings.Contains(e, "admin") {
		t.Fatal(e)
	}

	budgets := []wire.Budget{ //nolint:prealloc // the four budgets a policy starts with; one more comes later
		{Scope: wire.BudgetScopeOrg, Amount: 400, Period: wire.BudgetPeriodMonth},
		{Scope: wire.BudgetScopeProject, Of: &shop.ID, Amount: 5, Period: wire.BudgetPeriodDay, Mode: wire.BudgetModeStop},
		{Scope: wire.BudgetScopeProject, Of: &docs.ID, Amount: 9, Period: wire.BudgetPeriodMonth},
		{Scope: wire.BudgetScopeCentre, Of: of("platform"), Amount: 100, Period: wire.BudgetPeriodMonth},
	}
	got = setPolicy(wire.ReportPolicy{BudgetsUSD: map[string]float64{}, Budgets: budgets})
	if len(got.Budgets) != 4 || got.Budgets[1].ID != "project:"+shop.ID+":day" || got.Budgets[1].Currency != "USD" || got.BudgetsUSD["org"] != 400 {
		t.Fatalf("%+v", got)
	}
	// A client before #5522 changes the organisation's budget; the others stay.
	got = setPolicy(wire.ReportPolicy{BudgetsUSD: map[string]float64{"org": 500}})
	if len(got.Budgets) != 4 || got.BudgetsUSD["org"] != 500 {
		t.Fatalf("%+v", got)
	}

	// Nothing spent: Bea's machine is told of no stop.
	p.waitFor(func() bool { u, ok := users.of(host); return ok && len(u.BudgetStops) == 0 }, "told it has no stop")

	// $6 in the shop today, $8 in docs: the shop's $5 a day Stop budget is reached.
	rollup, _ := json.Marshal(wire.UsageRollup{Hours: []wire.UsageRollupPeriod{}, Days: []wire.UsageRollupPeriod{{At: today, Rows: []wire.UsageRollupRow{
		{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 6, "EUR": 50}, Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect}},
		{Folder: "docs", Runtime: "claude", Cost: map[string]float64{"USD": 8}, Charge: &wire.ChargeWork{Project: docs.ID, Method: wire.ChargeMethodUnassigned}}}}}})
	if _, err := p.s.methods.HostSaid(host, "usage/rollup", rollup); err != nil {
		t.Fatal(err)
	}
	// The rollup came within a minute of the last count, so it is counted when the minute ends;
	// the test does not wait for it.
	p.s.checkBudgets(t.Context(), time.Now())
	p.waitFor(func() bool {
		u, _ := users.of(host)
		return len(u.BudgetStops) == 1 && slices.Equal(u.BudgetStops[0].Projects, []string{shop.ID}) && u.BudgetStops[0].All == nil
	}, "told the shop is stopped")
	u, _ := users.of(host)
	if stop := u.BudgetStops[0]; !strings.Contains(stop.Words, "The project Shop has used today's budget of $5") || !stop.Until.Time().After(time.Now()) {
		t.Fatalf("%+v", stop)
	}

	// The notices (#5523): the shop's budget reached and stopped, docs' at a warning (88%); the
	// organisation's and Platform's are under, so not said.
	expectShopAndDocsNotices(t, u.BudgetNotices, shop.ID, docs.ID)

	usage := func(s *controllink.Session, scope wire.ReportScope) []wire.BudgetStatus {
		t.Helper()
		var r wire.UsageReport
		must(t, json.Unmarshal(call(t, s, "", "reports/usage", wire.ReportQuery{Range: wire.ReportRangeMonth, Scope: &scope}), &r))
		return r.Budgets
	}
	ids := func(list []wire.BudgetStatus) (out []string) {
		for _, st := range list {
			out = append(out, st.Budget.ID)
		}
		return out
	}

	// A project's lens shows its own budgets; EUR is not counted against a USD budget.
	if st := usage(bea.window, wire.ReportScope{Kind: wire.ReportScopeKindProject, Project: &shop.ID}); len(st) != 1 || st[0].Spent != 6 ||
		st[0].State != wire.BudgetStateReached || !st[0].Stopped || st[0].Name != "Shop" {
		t.Fatalf("%+v", st)
	}
	if st := usage(bea.window, wire.ReportScope{Kind: wire.ReportScopeKindProject, Project: &docs.ID}); len(st) != 1 || st[0].State != wire.BudgetStateWarning || st[0].Stopped {
		t.Fatalf("%+v", st)
	}
	// The admin's organisation: its own and every centre's, not the projects'.
	if st := usage(admin, wire.ReportScope{Kind: wire.ReportScopeKindOrg}); !slices.Equal(ids(st), []string{"org:month", "centre:platform:month"}) ||
		st[0].Spent != 14 || st[1].Spent != 6 || st[1].Name != "Platform" {
		t.Fatalf("%+v", st)
	}
	// Bea holds Platform: her organisation's lens has its budget alone.
	if st := usage(bea.window, wire.ReportScope{Kind: wire.ReportScopeKindOrg}); !slices.Equal(ids(st), []string{"centre:platform:month"}) {
		t.Fatalf("%+v", st)
	}
	// Me has none.
	if st := usage(bea.window, wire.ReportScope{Kind: wire.ReportScopeKindMe}); len(st) != 0 {
		t.Fatalf("%+v", st)
	}

	// The shop's budget raised to $50: the stop is lifted.
	budgets[1].Amount = 50
	setPolicy(wire.ReportPolicy{BudgetsUSD: map[string]float64{}, Budgets: budgets})
	p.waitFor(func() bool { u, _ := users.of(host); return len(u.BudgetStops) == 0 }, "told the stop is lifted")

	// Platform's $1 a day Stop budget: it covers the shop, by its project rule. With Bea's own rule
	// it covers her turns in no project and in docs, which has no rule, too.
	budgets = append(budgets, wire.Budget{Scope: wire.BudgetScopeCentre, Of: of("platform"), Amount: 1, Period: wire.BudgetPeriodDay, Mode: wire.BudgetModeStop})
	setPolicy(wire.ReportPolicy{BudgetsUSD: map[string]float64{}, Budgets: budgets})
	p.waitFor(func() bool {
		u, _ := users.of(host)
		return len(u.BudgetStops) == 1 && slices.Equal(u.BudgetStops[0].Projects, []string{shop.ID}) && u.BudgetStops[0].NoProject == nil
	}, "told Platform's projects are stopped")
	// Bea holds Platform: the refusal and the notice name her.
	u, _ = users.of(host)
	expectHolderNamed(t, &u, "centre:platform:day", "Bea")
	call(t, admin, "", "reports/setCostCentres", wire.CostCentres{
		Centres: []wire.CostCentre{{ID: "platform", Name: "Platform", Holders: []string{bea.id}}},
		Rules: []wire.CostCentreRule{{From: today, Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "platform"},
			{From: today, Match: wire.CostCentreMatchPerson, Value: bea.id, Centre: "platform"}}})
	p.waitFor(func() bool {
		u, _ := users.of(host)
		return len(u.BudgetStops) == 1 && len(u.BudgetStops[0].Projects) == 2 && u.BudgetStops[0].NoProject != nil && *u.BudgetStops[0].NoProject
	}, "told Bea's own turns are stopped")
}

// expectShopAndDocsNotices checks the notices (#5523) when the shop's day budget is reached and
// stopped (120%) and docs' month budget is at a warning (88%).
func expectShopAndDocsNotices(t *testing.T, n []wire.BudgetNotice, shop, docs string) {
	t.Helper()
	if len(n) != 2 || n[0].Budget != "project:"+shop+":day" || n[0].State != wire.BudgetStateReached ||
		n[0].Stopped == nil || !*n[0].Stopped || n[0].Percent != 120 || !slices.Equal(n[0].Projects, []string{shop}) ||
		n[1].Budget != "project:"+docs+":month" || n[1].State != wire.BudgetStateWarning || n[1].Stopped != nil || n[1].Percent != 88 {
		t.Fatalf("%+v", n)
	}
	if w := n[1].Words; !strings.HasPrefix(w, "The project Docs has used 88% of this month's budget of $9. It starts again on ") ||
		!strings.HasSuffix(w, "It has no holder: an admin can raise it.") {
		t.Fatal(w)
	}
}

// expectHolderNamed checks that a Stop budget's refusal and its notice name its holder (#5523).
func expectHolderNamed(t *testing.T, u *wire.MachineUser, budget, holder string) {
	t.Helper()
	if len(u.BudgetStops) == 0 || !strings.HasSuffix(u.BudgetStops[0].Words, "Its holder is "+holder+".") ||
		!slices.ContainsFunc(u.BudgetNotices, func(n wire.BudgetNotice) bool { return n.Budget == budget && deref(n.Holder) == holder }) {
		t.Fatalf("%+v", *u)
	}
}

// A budget's state and the words a refused turn shows (#5522).
func TestBudgetStateAndWords(t *testing.T) {
	t.Parallel()
	b := wire.Budget{Amount: 100, Currency: "USD", Period: wire.BudgetPeriodMonth}
	for spent, want := range map[float64]wire.BudgetState{0: wire.BudgetStateUnder, 79.9: wire.BudgetStateUnder, 80: wire.BudgetStateWarning, 100: wire.BudgetStateReached} {
		if got := budgetState(&b, spent); got != want {
			t.Errorf("%v: %s, not %s", spent, got, want)
		}
	}
	b.WarnAt = []int64{50}
	if budgetState(&b, 60) != wire.BudgetStateWarning || budgetState(&b, 40) != wire.BudgetStateUnder {
		t.Error("warnAt 50")
	}
	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	from, until := budgetPeriod(&b, now)
	if from != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) || until != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) {
		t.Fatal(from, until)
	}
	b.Scope, b.Amount = wire.BudgetScopeCentre, 4000
	st := wire.BudgetStatus{Budget: b, Name: "Platform", Until: wire.DateOf(until)}
	if w := stopWords(&st, "Bea"); w != "The cost centre Platform has used this month's budget of $4,000, so no new turn starts. It starts again on 1 January at 00:00 UTC. Its holder is Bea." {
		t.Fatal(w)
	}
	st.Spent, st.State = 3300, wire.BudgetStateWarning
	if w := noticeWords(&st, "Bea and Cal"); w != "The cost centre Platform has used 82% of this month's budget of $4,000. It starts again on 1 January at 00:00 UTC. Its holder is Bea and Cal." {
		t.Fatal(w)
	}
	if w := noticeLine(&st); w != "82% of this month's budget of $4,000 is used. It starts again on 1 January at 00:00 UTC." {
		t.Fatal(w)
	}
	st.Spent, st.State, st.Stopped, st.Budget.Period = 4100, wire.BudgetStateReached, true, wire.BudgetPeriodDay
	if w := noticeLine(&st); w != "Today's budget of $4,000 is used: no new turn starts until 00:00 UTC." {
		t.Fatal(w)
	}
	if w := andWords([]string{"Ann", "Bea", "Cal"}); w != "Ann, Bea and Cal" {
		t.Fatal(w)
	}
	if w := moneyWords(1234567.5, "EUR"); w != "1,234,567.50 EUR" {
		t.Fatal(w)
	}
}
