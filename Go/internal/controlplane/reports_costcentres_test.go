package controlplane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Cost centres (#5520): an admin sets them; reports add up by centre on each share's own
// day; a holder sees the organisation's shares of their centre, with no Unassigned and no
// people unless the centre shows them.
func TestCostCentres(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.host("OWNERS-MAC")
	_, admin := p.client("Owner's window")
	bea := p.invite(admin, "Bea", wire.UserRoleMember)
	cy := p.invite(admin, "Cy", wire.UserRoleMember)
	beas, cys := p.machine(bea, "BEAS-MAC"), p.machine(cy, "CYS-MAC")
	var shop, docs wire.Project
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Shop"}), &shop))
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Docs"}), &docs))

	now := time.Now().UTC()
	today, yesterday := now.Format(usageDayLayout), now.AddDate(0, 0, -1).Format(usageDayLayout)
	feature := "feature:cost"
	for _, h := range []*fakeHost{beas, cys} {
		r := wire.UsageRollup{Days: []wire.UsageRollupPeriod{
			{At: yesterday, Rows: []wire.UsageRollupRow{
				{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 1}, Turns: 1,
					Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect}}}},
			{At: today, Rows: []wire.UsageRollupRow{
				{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 2}, Turns: 1,
					Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect}},
				{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 4}, Turns: 1,
					Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect, Feature: &feature}},
				{Folder: "docs", Runtime: "claude", Cost: map[string]float64{"USD": 8}, Turns: 1,
					Charge: &wire.ChargeWork{Project: docs.ID, Method: wire.ChargeMethodUnassigned}}}}}}
		params, _ := json.Marshal(r)
		if _, err := p.s.methods.HostSaid(h.member.Host, "usage/rollup", params); err != nil {
			t.Fatal(err)
		}
	}

	// Only an admin sees or sets them, and a rule names a centre that is there.
	if e := callError(t, bea.window, "", "reports/costCentres", map[string]any{}); !strings.Contains(e, "Only an admin") {
		t.Fatal(e)
	}
	if e := callError(t, admin, "", "reports/setCostCentres", wire.CostCentres{Centres: []wire.CostCentre{},
		Rules: []wire.CostCentreRule{{From: today, Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "nowhere"}}}); !strings.Contains(e, "nowhere") {
		t.Fatal(e)
	}
	code := "P-1042"
	set := wire.CostCentres{
		Centres: []wire.CostCentre{
			{ID: "platform", Name: "Platform", Code: &code, Holders: []string{bea.id}},
			{ID: "finance", Name: "Finance", Holders: []string{}}},
		// The shop is Platform's from today: yesterday's spend stays where it was.
		Rules: []wire.CostCentreRule{
			{From: today, Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "platform"},
			{From: yesterday, Match: wire.CostCentreMatchFeature, Value: feature, Centre: "finance"}}}
	call(t, admin, "", "reports/setCostCentres", set)
	var got wire.CostCentres
	must(t, json.Unmarshal(call(t, admin, "", "reports/costCentres", map[string]any{}), &got))
	if len(got.Centres) != 2 || got.Centres[0].Code == nil || *got.Centres[0].Code != code || len(got.Rules) != 2 {
		t.Fatalf("%+v", got)
	}

	org := &wire.ReportScope{Kind: wire.ReportScopeKindOrg}
	usage := func(s *controllink.Session) wire.UsageReport {
		t.Helper()
		var r wire.UsageReport
		must(t, json.Unmarshal(call(t, s, "", "reports/usage", wire.ReportQuery{Range: wire.ReportRangeWeek, Scope: org}), &r))
		return r
	}
	byCentre := func(r wire.UsageReport) map[string]float64 {
		out := map[string]float64{}
		for _, row := range r.Spend.ByCostCentre {
			out[row.Key] = row.Cost["USD"]
		}
		return out
	}

	// The admin: feature before project, and yesterday's shop spend in no centre.
	all := byCentre(usage(admin))
	if all["platform"] != 4 || all["finance"] != 8 || all[""] != 18 || len(all) != 3 {
		t.Fatalf("%+v", all)
	}

	// Bea holds Platform: she has the organisation's lens, of Platform's shares alone, with no
	// people, no machines and no budget.
	var scopes wire.ReportScopes
	must(t, json.Unmarshal(call(t, bea.window, "", "reports/scopes", map[string]any{}), &scopes))
	if len(scopes.HolderOf) != 1 || scopes.HolderOf[0] != "platform" || scopes.Scopes[len(scopes.Scopes)-1].Scope.Kind != wire.ReportScopeKindOrg {
		t.Fatalf("%+v", scopes)
	}
	r := usage(bea.window)
	if len(r.Rows) != 2 || r.BudgetUSD != nil {
		t.Fatalf("%+v", r)
	}
	for _, row := range r.Rows {
		if row.Person != "" || row.PersonName != "" || row.HostName != "" || row.Cost["USD"] != 2 {
			t.Fatalf("%+v", row)
		}
	}
	if held := byCentre(r); held["platform"] != 4 || len(held) != 1 {
		t.Fatalf("%+v", held)
	}
	// Cy holds nothing and is refused the organisation; a holder is refused its lineage.
	if e := callError(t, cy.window, "", "reports/usage", wire.ReportQuery{Range: wire.ReportRangeWeek, Scope: org}); !strings.Contains(e, "Only an admin") {
		t.Fatal(e)
	}
	if e := callError(t, bea.window, "", "reports/value", wire.ReportQuery{Range: wire.ReportRangeWeek, Scope: org}); !strings.Contains(e, "Only an admin") {
		t.Fatal(e)
	}

	// With showPeople, Bea sees who.
	set.Centres[0].ShowPeople = true
	call(t, admin, "", "reports/setCostCentres", set)
	if r := usage(bea.window); len(r.Rows) != 2 || r.Rows[0].PersonName == "" {
		t.Fatalf("%+v", r.Rows)
	}
}
