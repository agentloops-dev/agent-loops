package controlplane

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Report scopes (#1804): Me is the caller's own machines; the organisation is every
// machine, for an admin; a project is its folders on every machine (#5277). There is no group
// scope (#5278).
//
// The policy is the budgets (#5522) and seat prices (#5524), one object, v1/reports/policy.json, read on each call, so every copy of
// the control plane answers the same.

// scopeMethods are the scopes', their policy's (#1804) and the saved views' (#2019): each
// names no machine and checks its caller itself; reports/policy and reports/setPolicy are
// an admin's.
var scopeMethods = map[string]bool{"reports/scopes": true, "reports/policy": true, "reports/setPolicy": true,
	"reports/costCentres": true, "reports/setCostCentres": true,
	"reports/views": true, "reports/saveView": true, "reports/deleteView": true}

// store-bounds: kind=key-value; count=1; size=64KiB a record; age=until-deleted; applied=on write (at most 200 budgets)
const reportPolicyKey = "v1/reports/policy.json"

// reportPolicyMostBytes is the largest reportPolicyKey record (#6778): at most mostBudgets
// budgets (#5522), mostSeats seat prices and one baseline per cost centre.
const reportPolicyMostBytes = 64 << 10

// orgBudget is the organisation's key among the budgets.
const orgBudget = "org"

// mostBudgetUSD bounds a budget, so a slip of the keyboard is refused.
const mostBudgetUSD = 10_000_000

func (s *Service) reportPolicy(ctx context.Context) (wire.ReportPolicy, error) {
	policy := wire.ReportPolicy{BudgetsUSD: map[string]float64{}}
	object, err := s.cfg.Store.Get(ctx, reportPolicyKey)
	if err != nil {
		return policy, fail(storeUnavailable, "The report policy could not be read: %v", err)
	}
	if object != nil {
		if err := json.Unmarshal(object.Data, &policy); err != nil {
			s.log("reports: the report policy does not read, so it is the default: " + err.Error())
		}
	}
	s.readBudgets(&policy)
	if seats, err := cleanSeats(policy.SeatsUSD); err == nil {
		policy.SeatsUSD = seats
	} else {
		policy.SeatsUSD = nil
	}
	return policy, nil
}

// setReportPolicy keeps an admin's policy: the budgets (#5522) and the seat prices (#5524). A
// group's budget or lead from before #5278 is dropped. A client before #5522 sends only
// budgetsUSD: its "org" is the organisation's monthly budget, and the other budgets stay.
func (s *Service) setReportPolicy(ctx context.Context, p wire.ReportPolicy) (wire.ReportPolicy, error) {
	out := wire.ReportPolicy{BudgetsUSD: map[string]float64{}}
	budgets := p.Budgets
	if budgets == nil {
		usd := p.BudgetsUSD[orgBudget]
		if math.IsNaN(usd) || usd < 0 || usd > mostBudgetUSD {
			return out, fail(invalidParams, "A budget is from $0 to $%d a month.", mostBudgetUSD)
		}
		kept, err := s.reportPolicy(ctx)
		if err != nil {
			return out, err
		}
		budgets = withOldOrgBudget(kept.Budgets, usd)
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return out, err
	}
	if out.Budgets, err = s.cleanBudgets(budgets, centres); err != nil {
		return out, err
	}
	mirrorOrgBudget(&out)
	seats, err := cleanSeats(p.SeatsUSD)
	if err != nil {
		return out, err
	}
	out.SeatsUSD = seats
	object, err := s.cfg.Store.Get(ctx, reportPolicyKey)
	if err != nil {
		return out, fail(storeUnavailable, "The report policy could not be read: %v", err)
	}
	when := store.Absent
	if object != nil {
		when = store.Matching(object.ETag)
		var previous wire.ReportPolicy
		if p.OutputBaselines == nil && json.Unmarshal(object.Data, &previous) == nil {
			out.OutputBaselines = previous.OutputBaselines
		}
	}
	if p.OutputBaselines != nil {
		if err := checkOutputBaselines(centres, p.OutputBaselines); err != nil {
			return out, err
		}
		out.OutputBaselines = p.OutputBaselines
	}
	data, err := records.Encode(out)
	if err != nil {
		return out, err
	}
	if err := records.Fits(ctx, s.cfg.Store, reportPolicyKey, "The report policy", data, reportPolicyMostBytes); err != nil {
		return out, err
	}
	if _, err := s.cfg.Store.Put(ctx, reportPolicyKey, data, when); err != nil {
		return out, fail(storeUnavailable, "The report policy could not be kept: %v", err)
	}
	// A Stop budget may be reached, or no longer, at once.
	s.checkBudgets(ctx, time.Now())
	return out, nil
}

// reportScopes is reports/scopes: Me, every project, and the organisation for an admin or a
// cost centre's holder.
func (s *Service) reportScopes(ctx context.Context, user string) (wire.ReportScopes, error) {
	admin := s.isAdmin(user)
	out := wire.ReportScopes{Admin: admin, Scopes: []wire.ReportScopeOption{{Scope: wire.ReportScope{Kind: wire.ReportScopeKindMe}, Name: "Me"}}}
	// Anyone who can see a project sees its lens (Alex, 2026-11-13, #5277): every project.
	for _, p := range s.records.Projects() {
		id := p.ID
		out.Scopes = append(out.Scopes, wire.ReportScopeOption{Scope: wire.ReportScope{Kind: wire.ReportScopeKindProject, Project: &id}, Name: p.Name})
	}
	// A cost centre's holder sees the organisation's lens, of their centres only (#5520).
	var held map[string]wire.CostCentre
	if centres, err := s.costCentres(ctx); err == nil {
		held = heldCentres(centres, user)
		out.HolderOf = append(out.HolderOf, slices.Sorted(maps.Keys(held))...)
	}
	if admin || len(held) > 0 {
		name := s.cfg.Name
		if settings := s.records.Settings(); settings != nil && settings.Name != "" {
			name = settings.Name
		}
		if name == "" {
			name = "Everyone"
		}
		out.Scopes = append(out.Scopes, wire.ReportScopeOption{Scope: wire.ReportScope{Kind: wire.ReportScopeKindOrg}, Name: name})
	}
	return out, nil
}

// reportScope is whose rows a scope keeps, or why the caller may not see it. With no scope,
// an admin's is the organisation and a member's their own.
func (s *Service) reportScope(ctx context.Context, scope *wire.ReportScope, user string, admin bool) (*wire.ReportScope, func(person string) bool, error) {
	if scope == nil {
		// Before scopes (#1811): an admin every person, a member their own.
		kind := wire.ReportScopeKindMe
		if admin {
			kind = wire.ReportScopeKindOrg
		}
		scope = &wire.ReportScope{Kind: kind}
	}
	switch scope.Kind {
	case wire.ReportScopeKindMe:
		return scope, func(person string) bool { return person == user }, nil
	case wire.ReportScopeKindOrg:
		if !admin {
			return nil, nil, fail(notPermitted, "Only an admin sees the whole organisation's reports.")
		}
		return scope, func(string) bool { return true }, nil
	case wire.ReportScopeKindProject:
		// Every person's machines: the lens keeps the rows of the project's folders
		// (projectRows, projectNodes), not people.
		if scope.Project == nil || s.records.Project(*scope.Project) == nil {
			return nil, nil, fail(invalidParams, "Say a project that is there.")
		}
		return scope, func(string) bool { return true }, nil
	}
	return nil, nil, fail(invalidParams, "Say a scope: me, org or project.")
}

// scopedReport is reports/usage for a scope: the rows the caller may see, and the budget of
// the organisation for an admin.
func (s *Service) scopedReport(ctx context.Context, r wire.ReportRange, scope *wire.ReportScope, user string) (wire.UsageReport, error) {
	admin := s.isAdmin(user)
	centres, err := s.costCentres(ctx)
	if err != nil {
		return wire.UsageReport{}, err
	}
	// A holder who is not an admin sees the organisation's shares of their centres (#5520):
	// every person's rows are read, then all but those shares are let go.
	var held map[string]wire.CostCentre
	if !admin && scope != nil && scope.Kind == wire.ReportScopeKindOrg {
		if held = heldCentres(centres, user); len(held) == 0 {
			held = nil
		}
	}
	scope, keep, err := s.reportScope(ctx, scope, user, admin || held != nil)
	if err != nil {
		return wire.UsageReport{}, err
	}
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return wire.UsageReport{}, err
	}
	rows, err := s.report(ctx, r, keep, policy.SeatsUSD, time.Now())
	if err != nil {
		return wire.UsageReport{}, err
	}
	rows = projectRows(rows, scope)
	resolve := spendreport.NewResolver(centres.Rules)
	if held != nil {
		rows = holderRows(rows, resolve, held)
	}
	spend := spendreport.NewWithCentres()
	for _, row := range rows {
		var project string
		if row.Project != nil {
			project = *row.Project
		}
		spend.Add(row.Runtime, project, row.Charge, row.Cost)
		spend.AddCentre(row.At, rowCentre(resolve, row), row.Charge, row.Cost)
	}
	totals := spend.Totals()
	out := wire.UsageReport{Range: r, Rows: rows, Admin: admin, Scope: scope, Spend: &totals}
	// The lens's budgets (#5522): a holder's are their centres', never the organisation's.
	if budgets := lensBudgets(policy.Budgets, scope, admin, held); len(budgets) > 0 {
		if out.Budgets, err = s.budgetStatuses(ctx, budgets, policy, centres, time.Now()); err != nil {
			return wire.UsageReport{}, err
		}
	}
	// A holder has no organisation budget.
	if scope.Kind == wire.ReportScopeKindOrg && held == nil {
		if usd, ok := policy.BudgetsUSD[orgBudget]; ok {
			out.BudgetUSD = &usd
			if spent, err := s.monthSpentUSD(ctx, keep, policy.SeatsUSD, time.Now()); err == nil {
				out.MonthSpentUSD = &spent
			}
		}
	}
	return out, nil
}

// projectRows is the rows of a project lens (#5277): those whose folder is in the project,
// on every machine. Any other scope keeps them all.
func projectRows(rows []wire.ReportRow, scope *wire.ReportScope) []wire.ReportRow {
	if scope == nil || scope.Kind != wire.ReportScopeKindProject || scope.Project == nil {
		return rows
	}
	return slices.DeleteFunc(rows, func(r wire.ReportRow) bool { return r.Project == nil || *r.Project != *scope.Project })
}

// projectNodes is the nodes of a project lens: those in the repo ref of one of the
// project's folders (folder:repo:#<name>, as a node of a folder with no repo says it).
// Any other scope keeps them all. A node does not name its project (#3275), so a node
// whose repo is a forge's is kept out until the machines stamp one.
func (s *Service) projectNodes(ctx context.Context, nodes []wire.LineageCostNode, scope *wire.ReportScope) []wire.LineageCostNode {
	if scope == nil || scope.Kind != wire.ReportScopeKindProject || scope.Project == nil {
		return nodes
	}
	repos := map[string]bool{}
	if joined, err := s.joinedFolders(ctx); err == nil {
		for _, folders := range joined {
			for _, f := range folders {
				if f.Project == *scope.Project {
					repos["folder:repo:#"+f.Name] = true
				}
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(nodes), func(n wire.LineageCostNode) bool { return n.Repo == nil || !repos[*n.Repo] })
}
