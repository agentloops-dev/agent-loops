package controlplane

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Cost centres (#5520, spec #5519): the organisation's centres and their dated rules, one
// object an admin sets as a whole, read on each report so every copy of the control plane
// answers the same. Spend keeps no centre: the rules are applied when it is read
// (spendreport.Resolver), so a new rule does not move past spend.

// store-bounds: kind=key-value; count=1; size=512KiB a record; age=until-deleted; applied=on write (at most 200 centres and 2,000 rules)
const costCentresKey = "v1/reports/cost-centres.json"

const (
	costCentresMostBytes = 512 << 10
	mostCostCentres      = 200
	mostCostCentreRules  = 2000
	mostCentreHolders    = 100
	mostCentreText       = 120
)

var costCentreID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// costCentresMethod is reports/costCentres and reports/setCostCentres: an admin's.
func (m *Methods) costCentresMethod(ctx context.Context, method string, params json.RawMessage, user string) (any, error) {
	if !m.s.isAdmin(user) {
		return nil, fail(notPermitted, "Only an admin can see or change the cost centres.")
	}
	if method == "reports/costCentres" {
		return m.s.costCentres(ctx)
	}
	centres, err := require[wire.CostCentres](params, "CostCentres")
	if err != nil {
		return nil, err
	}
	return m.s.setCostCentres(ctx, centres)
}

// costCentres is the organisation's centres and rules; none when none were set.
func (s *Service) costCentres(ctx context.Context) (wire.CostCentres, error) {
	out := wire.CostCentres{Centres: []wire.CostCentre{}, Rules: []wire.CostCentreRule{}}
	object, err := s.cfg.Store.Get(ctx, costCentresKey)
	if err != nil {
		return out, fail(storeUnavailable, "The cost centres could not be read: %v", err)
	}
	if object == nil {
		return out, nil
	}
	if err := json.Unmarshal(object.Data, &out); err != nil {
		s.log("reports: the cost centres do not read, so there are none: " + err.Error())
		return wire.CostCentres{Centres: []wire.CostCentre{}, Rules: []wire.CostCentreRule{}}, nil
	}
	if out.Centres == nil {
		out.Centres = []wire.CostCentre{}
	}
	if out.Rules == nil {
		out.Rules = []wire.CostCentreRule{}
	}
	return out, nil
}

// setCostCentres keeps an admin's centres and rules, checked.
func (s *Service) setCostCentres(ctx context.Context, c wire.CostCentres) (wire.CostCentres, error) {
	if err := checkCostCentres(c); err != nil {
		return wire.CostCentres{}, err
	}
	if c.Centres == nil {
		c.Centres = []wire.CostCentre{}
	}
	if c.Rules == nil {
		c.Rules = []wire.CostCentreRule{}
	}
	for i := range c.Centres {
		if c.Centres[i].Holders == nil {
			c.Centres[i].Holders = []string{}
		}
	}
	data, err := records.Encode(c)
	if err != nil {
		return wire.CostCentres{}, err
	}
	if err := records.Fits(ctx, s.cfg.Store, costCentresKey, "The cost centres", data, costCentresMostBytes); err != nil {
		return wire.CostCentres{}, err
	}
	if _, err := s.cfg.Store.Put(ctx, costCentresKey, data, store.Always); err != nil {
		return wire.CostCentres{}, fail(storeUnavailable, "The cost centres could not be kept: %v", err)
	}
	// A rule moved a project to or from a centre at its Stop budget (#5522).
	s.checkBudgets(ctx, time.Now())
	return c, nil
}

// checkCostCentres refuses centres and rules that do not make sense together.
func checkCostCentres(c wire.CostCentres) error {
	if len(c.Centres) > mostCostCentres {
		return fail(invalidParams, "At most %d cost centres.", mostCostCentres)
	}
	if len(c.Rules) > mostCostCentreRules {
		return fail(invalidParams, "At most %d cost centre rules.", mostCostCentreRules)
	}
	ids := map[string]bool{}
	for _, centre := range c.Centres {
		if err := checkCostCentre(centre, ids); err != nil {
			return err
		}
		ids[centre.ID] = true
	}
	for _, rule := range c.Rules {
		if _, err := time.Parse(time.DateOnly, rule.From); err != nil {
			return fail(invalidParams, "A rule starts on a UTC day, 2006-01-02: %q is not.", rule.From)
		}
		if !slices.Contains([]wire.CostCentreMatch{wire.CostCentreMatchFeature, wire.CostCentreMatchProject, wire.CostCentreMatchPerson}, rule.Match) {
			return fail(invalidParams, "A rule matches a feature, a project or a person.")
		}
		if rule.Value == "" || len(rule.Value) > mostCentreText {
			return fail(invalidParams, "Say which %s the rule from %s is for.", rule.Match, rule.From)
		}
		if rule.Centre != "" && !ids[rule.Centre] {
			return fail(invalidParams, "No cost centre is called %s.", rule.Centre)
		}
	}
	return nil
}

// checkCostCentre refuses a centre that is not well made, or whose id is in ids already.
func checkCostCentre(centre wire.CostCentre, ids map[string]bool) error {
	if !costCentreID.MatchString(centre.ID) {
		return fail(invalidParams, "A cost centre's id is letters, digits, - and _, at most 64: %q is not.", centre.ID)
	}
	if ids[centre.ID] {
		return fail(invalidParams, "Two cost centres are called %s.", centre.ID)
	}
	if centre.Name == "" || len(centre.Name) > mostCentreText {
		return fail(invalidParams, "Give cost centre %s a name of at most %d characters.", centre.ID, mostCentreText)
	}
	if centre.Code != nil && len(*centre.Code) > mostCentreText {
		return fail(invalidParams, "Cost centre %s's code is longer than %d characters.", centre.ID, mostCentreText)
	}
	if len(centre.Holders) > mostCentreHolders {
		return fail(invalidParams, "Cost centre %s has more than %d holders.", centre.ID, mostCentreHolders)
	}
	if slices.Contains(centre.Holders, "") {
		return fail(invalidParams, "Cost centre %s has a holder with no id.", centre.ID)
	}
	return nil
}

// heldCentres is the centres user holds, by id.
func heldCentres(c wire.CostCentres, user string) map[string]wire.CostCentre {
	out := map[string]wire.CostCentre{}
	if user == "" {
		return out
	}
	for _, centre := range c.Centres {
		if slices.Contains(centre.Holders, user) {
			out[centre.ID] = centre
		}
	}
	return out
}

// holderRows is the rows of a holder's organisation lens: the shares whose centre the holder
// holds, never Unassigned, and the people and their machines only of a centre that shows them.
func holderRows(rows []wire.ReportRow, resolve spendreport.Resolver, held map[string]wire.CostCentre) []wire.ReportRow {
	out := rows[:0]
	for _, row := range rows { //nolint:gocritic // rangeValCopy: the loop changes its own copy, not the list
		if row.Charge != nil && row.Charge.Method == wire.ChargeMethodUnassigned {
			continue
		}
		centre, ok := held[rowCentre(resolve, &row)]
		if !ok {
			continue
		}
		if !centre.ShowPeople {
			// A machine is one person's (#994), so its name goes too.
			row.Person, row.PersonName, row.Host, row.HostName = "", "", "", ""
		}
		out = append(out, row)
	}
	return out
}

// rowCentre is a report row's cost centre on its own day.
func rowCentre(resolve spendreport.Resolver, row *wire.ReportRow) string {
	project := ""
	if row.Project != nil {
		project = *row.Project
	}
	return resolve.ShareCentre(row.At, project, row.Person, row.Charge)
}
