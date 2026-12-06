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

// The monthly statement (#5526): of a lens or a cost centre, with its part of shared spend; a
// holder's of their centres alone, with no Unassigned and no people; 13 months back at most.
func TestStatement(t *testing.T) {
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
	today, month := now.Format(usageDayLayout), now.Format("2006-01")
	send := func(h *fakeHost, rows ...wire.UsageRollupRow) {
		params, _ := json.Marshal(wire.UsageRollup{Days: []wire.UsageRollupPeriod{{At: today, Rows: rows}}})
		if _, err := p.s.methods.HostSaid(h.member.Host, "usage/rollup", params); err != nil {
			t.Fatal(err)
		}
	}
	send(beas,
		wire.UsageRollupRow{Folder: "shop", Runtime: "claude", Cost: map[string]float64{"USD": 3}, Turns: 1,
			Charge: &wire.ChargeWork{Project: shop.ID, Method: wire.ChargeMethodDirect}},
		wire.UsageRollupRow{Folder: "scratch", Runtime: "claude", Cost: map[string]float64{"USD": 5}, Turns: 1,
			Charge: &wire.ChargeWork{Method: wire.ChargeMethodUnassigned}})
	send(cys,
		wire.UsageRollupRow{Folder: "docs", Runtime: "codex", Cost: map[string]float64{"USD": 1}, Turns: 1,
			Charge: &wire.ChargeWork{Project: docs.ID, Method: wire.ChargeMethodDirect}},
		wire.UsageRollupRow{Folder: "lead", Runtime: "claude", Cost: map[string]float64{"USD": 8}, Turns: 1,
			Charge: &wire.ChargeWork{Method: wire.ChargeMethodOverhead}})
	call(t, admin, "", "reports/setCostCentres", wire.CostCentres{
		Centres: []wire.CostCentre{{ID: "platform", Name: "Platform", Holders: []string{bea.id}}, {ID: "content", Name: "Content", Holders: []string{}}},
		Rules: []wire.CostCentreRule{
			{From: "2020-01-01", Match: wire.CostCentreMatchProject, Value: shop.ID, Centre: "platform"},
			{From: "2020-01-01", Match: wire.CostCentreMatchProject, Value: docs.ID, Centre: "content"}}})

	org := &wire.ReportScope{Kind: wire.ReportScopeKindOrg}
	statement := func(s *controllink.Session, q wire.ReportStatementQuery) wire.ReportStatement {
		t.Helper()
		var st wire.ReportStatement
		must(t, json.Unmarshal(call(t, s, "", "reports/statement", q), &st))
		return st
	}
	usd := func(st wire.ReportStatement) wire.ReportStatementTable {
		t.Helper()
		if len(st.Tables) != 1 || st.Tables[0].Currency != "USD" {
			t.Fatalf("%+v", st.Tables)
		}
		return st.Tables[0]
	}

	// The organisation: every line, direct only, as FOCUS 1.3, open until the 5th of next month.
	all := statement(admin, wire.ReportStatementQuery{Month: month, Scope: org})
	if got := usd(all).Total; got.Total != 17 || got.Shared != 0 || all.Closed || all.FocusVersion != "1.3" || all.Count != 4 {
		t.Fatalf("%+v %+v", got, all)
	}
	if !strings.HasPrefix(all.Csv, "BillingAccountId,") || strings.Count(all.Csv, "\n") != 5 {
		t.Fatalf("%q", all.Csv)
	}

	// Platform takes 3/4 of the 8 overhead: its direct spend is 3 of the day's 4.
	centre := "platform"
	platform := statement(admin, wire.ReportStatementQuery{Month: month, Scope: org, Centre: &centre})
	if got := usd(platform).Total; got.Direct != 3 || got.Shared != 6 || platform.CentreName == nil || *platform.CentreName != "Platform" {
		t.Fatalf("%+v %+v", got, platform)
	}

	// Bea holds Platform: hers, with no Unassigned and no names; never Content's.
	held := statement(bea.window, wire.ReportStatementQuery{Month: month, Scope: org})
	if got := usd(held).Total; got.Total != 3 || strings.Contains(held.Csv, "BEAS-MAC") {
		t.Fatalf("%+v\n%s", got, held.Csv)
	}
	content := "content"
	if e := callError(t, bea.window, "", "reports/statement", wire.ReportStatementQuery{Month: month, Scope: org, Centre: &content}); !strings.Contains(e, "do not hold") {
		t.Fatal(e)
	}
	if e := callError(t, cy.window, "", "reports/statement", wire.ReportStatementQuery{Month: month, Scope: org}); !strings.Contains(e, "Only an admin") {
		t.Fatal(e)
	}

	// Me: Bea's own, Unassigned too, with no cost centre asked.
	me := statement(bea.window, wire.ReportStatementQuery{Month: month})
	if got := usd(me).Total; got.Total != 8 || me.Scope.Kind != wire.ReportScopeKindMe {
		t.Fatalf("%+v", got)
	}
	if e := callError(t, bea.window, "", "reports/statement", wire.ReportStatementQuery{Month: month, Centre: &centre}); !strings.Contains(e, "of the organisation") {
		t.Fatal(e)
	}

	// 13 months back at most, and none ahead; an empty month has the header only.
	old := now.AddDate(0, -13, -now.Day()+1).Format("2006-01")
	if e := callError(t, admin, "", "reports/statement", wire.ReportStatementQuery{Month: old, Scope: org}); !strings.Contains(e, "13 months") {
		t.Fatal(e)
	}
	ahead := now.AddDate(0, 1, -now.Day()+1).Format("2006-01")
	if e := callError(t, admin, "", "reports/statement", wire.ReportStatementQuery{Month: ahead, Scope: org}); !strings.Contains(e, "has not started") {
		t.Fatal(e)
	}
	last := now.AddDate(0, -12, -now.Day()+1).Format("2006-01")
	if empty := statement(admin, wire.ReportStatementQuery{Month: last, Scope: org}); len(empty.Tables) != 0 || empty.Count != 0 || !empty.Closed || strings.Count(empty.Csv, "\n") != 1 {
		t.Fatalf("%+v", empty)
	}
}
