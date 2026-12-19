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

// Ask for More of a budget (#5528): a person at a Stop budget asks its holder for an amount more,
// with a reason. The holder (a cost centre's, or the admins for a budget with none) approves
// an amount for the period or refuses it; an approved amount counts on top of the budget, so
// the stop is lifted on the machines. Every ask and answer is in the audit.
func TestAskForMoreOfABudgetIsAnsweredByItsHolder(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	users := &hostUsers{}
	p.told = users.heard
	p.host("OWNERS-MAC")
	_, admin := p.client("Owner's window")
	bea := p.invite(admin, "Bea", wire.UserRoleMember)
	sam := p.invite(admin, "Sam", wire.UserRoleMember)
	sams := p.machine(sam, "SAMS-MAC")
	host := sams.member.Host
	var shop wire.Project
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Shop"}), &shop))
	today := time.Now().UTC().Format(usageDayLayout)
	call(t, admin, "", "reports/setCostCentres", wire.CostCentres{
		Centres: []wire.CostCentre{{ID: "platform", Name: "Platform", Holders: []string{bea.id}}},
		Rules:   []wire.CostCentreRule{{From: today, Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "platform"}}})
	of := func(id string) *string { return &id }
	call(t, admin, "", "reports/setPolicy", wire.ReportPolicy{BudgetsUSD: map[string]float64{}, Budgets: []wire.Budget{
		{Scope: wire.BudgetScopeCentre, Of: of("platform"), Amount: 5, Period: wire.BudgetPeriodDay, Mode: wire.BudgetModeStop},
		{Scope: wire.BudgetScopeProject, Of: &shop.ID, Amount: 100, Period: wire.BudgetPeriodMonth},
	}})
	platform, shopMonth := "centre:platform:day", "project:"+shop.ID+":month"

	// $6 in the shop today: Platform's $5 a day Stop budget is reached, and Sam's machine stops.
	rollup, _ := json.Marshal(wire.UsageRollup{Hours: []wire.UsageRollupPeriod{}, Days: []wire.UsageRollupPeriod{{At: today, Rows: []wire.UsageRollupRow{
		{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 6}, Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect}}}}}})
	if _, err := p.s.methods.HostSaid(host, "usage/rollup", rollup); err != nil {
		t.Fatal(err)
	}
	p.s.checkBudgets(t.Context(), time.Now())
	p.waitFor(func() bool { u, _ := users.of(host); return len(u.BudgetStops) == 1 }, "told the shop is stopped")

	// An ask names a budget that is there and an amount more than nothing.
	for _, bad := range []struct {
		ask   wire.PolicyAskForMore
		words string
	}{
		{wire.PolicyAskForMore{Budget: of("nowhere"), Amount: optional(5.0)}, "no such budget"},
		{wire.PolicyAskForMore{Budget: &platform}, "more than 0"},
		{wire.PolicyAskForMore{Budget: &platform, Amount: optional(-1.0)}, "more than 0"},
	} {
		refusedWith(t, sam.window, "policy/askForMore", bad.ask, bad.words)
	}
	var asked, again wire.BudgetRequest
	must(t, json.Unmarshal(call(t, sam.window, "", "policy/askForMore",
		wire.PolicyAskForMore{Budget: &platform, Amount: optional(10.0), Why: optional(" the release ")}), &asked))
	if asked.State != wire.BudgetRequestStateWaiting || deref(asked.Budget) != platform || deref(asked.BudgetName) != "Platform" ||
		deref(asked.Amount) != 10 || deref(asked.Currency) != "USD" || deref(asked.Why) != "the release" || asked.Until == nil {
		t.Fatalf("%+v", asked)
	}
	must(t, json.Unmarshal(call(t, sam.window, "", "policy/askForMore", wire.PolicyAskForMore{Budget: &platform, Amount: optional(20.0)}), &again))
	if again.ID != asked.ID || deref(again.Amount) != 10 {
		t.Fatalf("asked twice: %+v", again)
	}

	// Bea holds Platform: she answers it, not the admin; Sam sees his own.
	seesRequests(t, bea.window, platform+" waiting")
	seesRequests(t, admin)
	seesRequests(t, sam.window, platform+" waiting")
	raise := wire.PolicyRaiseRequest{User: sam.id, Request: &asked.ID, Amount: optional(10.0)}
	for _, s := range []*controllink.Session{sam.window, admin} {
		refusedWith(t, s, "policy/raise", raise, "Only the budget's holder")
	}
	refusedWith(t, bea.window, "policy/raise", wire.PolicyRaiseRequest{User: sam.id, Request: &asked.ID, Amount: optional(-1.0)}, "more than 0")

	// Bea approves $10 more for today: $15 is the budget now, and Sam's machine starts again.
	var kept wire.PolicyKept
	must(t, json.Unmarshal(call(t, bea.window, "", "policy/raise", raise), &kept))
	if kept.Policy != nil || kept.Request == nil {
		t.Fatalf("a holder is sent the policy: %+v", kept)
	}
	raised := *kept.Request
	if raised.State != wire.BudgetRequestStateRaised || deref(raised.Granted) != 10 || deref(raised.DecidedBy) != "Bea" {
		t.Fatalf("%+v", raised)
	}
	p.waitFor(func() bool { u, _ := users.of(host); return len(u.BudgetStops) == 0 }, "told the stop is lifted")
	refusedWith(t, bea.window, "policy/refuseMore", wire.PolicyRefuseMore{Request: asked.ID}, "Somebody else")
	var usage wire.UsageReport
	scope := wire.ReportScope{Kind: wire.ReportScopeKindOrg}
	must(t, json.Unmarshal(call(t, bea.window, "", "reports/usage", wire.ReportQuery{Range: wire.ReportRangeMonth, Scope: &scope}), &usage))
	if len(usage.Budgets) != 1 || deref(usage.Budgets[0].Raised) != 10 || usage.Budgets[0].State != wire.BudgetStateUnder || usage.Budgets[0].Stopped {
		t.Fatalf("%+v", usage.Budgets)
	}

	// The shop's monthly budget has no holder and no centre: the admins answer, and refuse it.
	var monthly, refused wire.BudgetRequest
	must(t, json.Unmarshal(call(t, sam.window, "", "policy/askForMore", wire.PolicyAskForMore{Budget: &shopMonth, Amount: optional(50.0)}), &monthly))
	seesRequests(t, bea.window)
	seesRequests(t, admin, shopMonth+" waiting")
	refusedWith(t, bea.window, "policy/refuseMore", wire.PolicyRefuseMore{Request: monthly.ID}, "Only the budget's holder")
	must(t, json.Unmarshal(call(t, admin, "", "policy/refuseMore", wire.PolicyRefuseMore{Request: monthly.ID}), &refused))
	if refused.State != wire.BudgetRequestStateRefused || refused.Granted != nil {
		t.Fatalf("%+v", refused)
	}

	// Each ask and answer is in the audit, with the budget, the amount and the person.
	p.waitFor(func() bool {
		return slices.Equal(policyAudit(t, admin), []string{
			"Approved more of a budget: $10 more of Platform's budget for Sam",
			"Asked for more budget: $10 more of Platform's budget for Sam",
			"Asked for more budget: $50 more of Shop's budget for Sam",
			"Refused more budget: $50 more of Shop's budget for Sam",
		})
	}, "the asks and answers audited")
}

// refusedWith says a call is refused with words.
func refusedWith(t *testing.T, s *controllink.Session, method string, params any, words string) {
	t.Helper()
	if e := callError(t, s, "", method, params); !strings.Contains(e, words) {
		t.Fatalf("%s %q: %s", method, words, e)
	}
}

// seesRequests says policy/requests lists, to s, the requests named "<budget> <state>".
func seesRequests(t *testing.T, s *controllink.Session, want ...string) {
	t.Helper()
	var list wire.BudgetRequestList
	must(t, json.Unmarshal(call(t, s, "", "policy/requests", wire.Empty{}), &list))
	got := make([]string, 0, len(list.Requests))
	for i := range list.Requests {
		r := &list.Requests[i]
		got = append(got, deref(r.Budget)+" "+string(r.State))
	}
	if !slices.Equal(got, append([]string{}, want...)) {
		t.Fatalf("sees %v, not %v", got, want)
	}
}

// policyAudit is the policy entries of the audit, sorted, as "<action>: <target>".
func policyAudit(t *testing.T, s *controllink.Session) []string {
	t.Helper()
	var list wire.AuditList
	must(t, json.Unmarshal(call(t, s, "", "audit/list", wire.AuditQuery{}), &list))
	var got []string
	for i := range list.Entries {
		e := &list.Entries[i]
		if strings.HasPrefix(e.Method, "policy/") {
			got = append(got, e.Action+": "+deref(e.Target))
		}
	}
	slices.Sort(got)
	return got
}
