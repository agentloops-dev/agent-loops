package controlplane

import (
	"context"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Report scopes (#1804): Me is the caller's own machines; the organisation is every
// machine, for an admin; a project is its folders on every machine (#5277). There is no group
// scope (#5278).

// scopeMethods are the scopes' (#1804) and the saved views' (#2019): each names no machine
// and checks its caller itself.
var scopeMethods = map[string]bool{"reports/scopes": true,
	"reports/views": true, "reports/saveView": true, "reports/deleteView": true}

// reportScopes is reports/scopes: Me, every project, and the organisation for an admin.
func (s *Service) reportScopes(_ context.Context, user string) (wire.ReportScopes, error) {
	admin := s.isAdmin(user)
	out := wire.ReportScopes{Admin: admin, Scopes: []wire.ReportScopeOption{{Scope: wire.ReportScope{Kind: wire.ReportScopeKindMe}, Name: "Me"}}}
	// Anyone who can see a project sees its lens (Alex, 2026-11-13, #5277): every project.
	projects := s.records.Projects()
	for i := range projects {
		p := &projects[i]
		id := p.ID
		out.Scopes = append(out.Scopes, wire.ReportScopeOption{Scope: wire.ReportScope{Kind: wire.ReportScopeKindProject, Project: &id}, Name: p.Name})
	}
	if admin {
		out.Scopes = append(out.Scopes, wire.ReportScopeOption{Scope: wire.ReportScope{Kind: wire.ReportScopeKindOrg}, Name: s.orgName()})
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

// scopedReport is reports/usage for a scope: the rows the caller may see.
func (s *Service) scopedReport(ctx context.Context, r wire.ReportRange, scope *wire.ReportScope, user string) (wire.UsageReport, error) {
	admin := s.isAdmin(user)
	scope, keep, err := s.reportScope(ctx, scope, user, admin)
	if err != nil {
		return wire.UsageReport{}, err
	}
	rows, err := s.report(ctx, r, keep, time.Now())
	if err != nil {
		return wire.UsageReport{}, err
	}
	rows = projectRows(rows, scope)
	spend := spendreport.New()
	for i := range rows {
		row := &rows[i]
		var project string
		if row.Project != nil {
			project = *row.Project
		}
		spend.Add(row.Runtime, project, row.Charge, row.Cost)
	}
	totals := spend.Totals()
	return wire.UsageReport{Range: r, Rows: rows, Admin: admin, Scope: scope, Spend: &totals}, nil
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

// orgName is the organisation's name as Reports shows it.
func (s *Service) orgName() string {
	name := s.cfg.Name
	if settings := s.records.Settings(); settings != nil && settings.Name != "" {
		name = settings.Name
	}
	if name == "" {
		name = "Everyone"
	}
	return name
}
