package controlplane

import (
	"context"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The monthly statement (#5526): reports/statement and the Read API's report=statement. A
// month of a scope's spend, or of one cost centre's, for finance, with a FOCUS 1.3 CSV of its
// lines (spendreport.Statement). It is made from the days kept (13 months) each time it is
// asked for, and kept nowhere (Principle 7).

// statementClosesAfter is how many days after its month a month is final (spec #5519).
const statementClosesAfter = 5

// statementReport is reports/statement for user.
func (s *Service) statementReport(ctx context.Context, q wire.ReportStatementQuery, user string, now time.Time) (wire.ReportStatement, error) {
	month, err := time.Parse("2006-01", q.Month)
	if err != nil {
		return wire.ReportStatement{}, fail(invalidParams, "Say a month as 2006-01: %q is not one.", q.Month)
	}
	now = now.UTC()
	if q.Month > now.Format("2006-01") {
		return wire.ReportStatement{}, fail(invalidParams, "%s has not started.", month.Format("January 2006"))
	}
	if q.Month < now.AddDate(0, -12, -now.Day()+1).Format("2006-01") {
		return wire.ReportStatement{}, fail(invalidParams, "Records older than 13 months are not kept.")
	}
	admin := s.isAdmin(user)
	centres, err := s.costCentres(ctx)
	if err != nil {
		return wire.ReportStatement{}, err
	}
	// A holder who is not an admin has the organisation's scope of their centres (#5520).
	var held map[string]wire.CostCentre
	if !admin && q.Scope != nil && q.Scope.Kind == wire.ReportScopeKindOrg {
		if held = heldCentres(centres, user); len(held) == 0 {
			held = nil
		}
	}
	scope, keep, err := s.reportScope(ctx, q.Scope, user, admin || held != nil)
	if err != nil {
		return wire.ReportStatement{}, err
	}
	centre, err := statementCentre(q.Centre, scope, centres, held)
	if err != nil {
		return wire.ReportStatement{}, err
	}
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return wire.ReportStatement{}, err
	}
	first := q.Month + "-01"
	next := month.AddDate(0, 1, 0)
	rows, err := s.reportBetween(ctx, usageDaysPrefix, first, next.Format(usageDayLayout), keep)
	if err != nil {
		return wire.ReportStatement{}, err
	}
	if rows, err = s.withSeats(ctx, rows, usageDaysPrefix, first, keep, policy.SeatsUSD, now); err != nil {
		return wire.ReportStatement{}, err
	}
	rows = projectRows(rows, scope)
	accountID, accountName := s.billingAccount()
	in := spendreport.StatementInput{Month: q.Month, Rows: rows, Resolve: spendreport.NewResolver(centres.Rules), AccountID: accountID, AccountName: accountName}
	switch {
	case q.Centre != nil:
		id := *q.Centre
		in.Keep = func(c string) bool { return c == id }
		in.ShareTo = id
	case held != nil:
		in.Keep = func(c string) bool { _, ok := held[c]; return ok }
	}
	if held != nil {
		// A holder sees no Unassigned, and people only of a centre that shows them.
		in.Rows = holderStatementRows(rows)
		in.ShowPeople = func(c string) bool { return held[c].ShowPeople }
	}
	tables, text, count := spendreport.Statement(in)
	closes := next.AddDate(0, 0, statementClosesAfter-1)
	out := wire.ReportStatement{Month: q.Month, Scope: *scope, Centre: q.Centre, Closed: !now.Before(closes.AddDate(0, 0, 1)),
		ClosesOn: closes.Format(usageDayLayout), Tables: tables, Csv: text, Count: int64(count), FocusVersion: spendreport.FOCUSVersion}
	if centre != nil {
		out.CentreName, out.CentreCode = &centre.Name, centre.Code
	}
	return out, nil
}

// statementCentre is the cost centre a statement is asked of, or why it may not be: a
// centre's statement is of the organisation, and a holder's of a centre they hold. Nil for
// none asked, or no cost centre.
func statementCentre(id *string, scope *wire.ReportScope, centres wire.CostCentres, held map[string]wire.CostCentre) (*wire.CostCentre, error) {
	if id == nil {
		return nil, nil
	}
	if scope.Kind != wire.ReportScopeKindOrg {
		return nil, fail(invalidParams, "A cost centre's statement is of the organisation.")
	}
	if _, ok := held[*id]; held != nil && !ok {
		return nil, fail(notPermitted, "You do not hold that cost centre.")
	}
	if *id == "" {
		return nil, nil
	}
	for i := range centres.Centres {
		if centres.Centres[i].ID == *id {
			return &centres.Centres[i], nil
		}
	}
	return nil, fail(invalidParams, "No cost centre is called %s.", *id)
}

// holderStatementRows is the rows less Unassigned, which a holder never sees (#5520).
func holderStatementRows(rows []wire.ReportRow) []wire.ReportRow {
	out := make([]wire.ReportRow, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		if r.Charge == nil || r.Charge.Method != wire.ChargeMethodUnassigned {
			out = append(out, *r)
		}
	}
	return out
}

// billingAccount is FOCUS's billing account of the statement: this control plane, by its
// machine id, and the organisation's name.
func (s *Service) billingAccount() (id, name string) {
	id = s.cfg.MachineID
	if settings := s.records.Settings(); settings != nil && settings.MachineID != "" {
		id = settings.MachineID
	}
	if id == "" {
		id = "agent-loops"
	}
	return id, s.orgName()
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
