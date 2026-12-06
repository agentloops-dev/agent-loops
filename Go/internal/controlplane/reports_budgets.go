package controlplane

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Budgets (#5522, spec #5519 question 4): one Budget record for the organisation, a project or
// a cost centre, a UTC day or a UTC calendar month, Warn only (the default) or Stop. They are
// kept in the report policy (v1/reports/policy.json) beside the seat prices; the organisation's
// monthly budget, budgetsUSD["org"] before #5522, is the budget org:month.
//
// A Stop budget that is reached goes to machines on machine/user, the road of a bot's
// capReachedUntil: the control plane resolves it to the projects it covers, and a machine
// refuses a new turn in one of them until the period ends. A running turn finishes. The control
// plane's count wins, as for a bot's cap: it adds up every machine's rows.

const (
	// mostBudgets bounds the budgets in the report policy.
	mostBudgets = 200
	// mostWarnAt bounds a budget's warning percentages.
	mostWarnAt = 4
	// mostBudgetHolder bounds a holder's id.
	mostBudgetHolder = 120
	// budgetsCheckEvery is how often at most the budgets are added up again for Stop: a
	// rollup from every machine each hour would otherwise read the month each time.
	budgetsCheckEvery = time.Minute
)

// defaultWarnAt is where Spend warns when a budget says nowhere.
var defaultWarnAt = []int64{80, 100}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

// budgetID is a budget's id: one budget for each scope, project or centre, and period.
func budgetID(b wire.Budget) string {
	if b.Scope == wire.BudgetScopeOrg {
		return "org:" + string(b.Period)
	}
	return string(b.Scope) + ":" + deref(b.Of) + ":" + string(b.Period)
}

// orgMonthBudget is the organisation's monthly budget in US dollars, the one before #5522.
func orgMonthBudget(usd float64) wire.Budget {
	b := wire.Budget{Scope: wire.BudgetScopeOrg, Amount: usd, Currency: "USD", Period: wire.BudgetPeriodMonth, Mode: wire.BudgetModeWarn}
	b.ID = budgetID(b)
	return b
}

// cleanBudget checks one budget and fills its defaults: USD, Warn only, its id.
func cleanBudget(b wire.Budget) (wire.Budget, error) {
	switch b.Scope {
	case wire.BudgetScopeOrg:
		b.Of = nil
	case wire.BudgetScopeProject, wire.BudgetScopeCentre:
		if deref(b.Of) == "" {
			return b, fail(invalidParams, "A %s budget says which %s.", b.Scope, b.Scope)
		}
	default:
		return b, fail(invalidParams, "A budget is the organisation's, a project's or a cost centre's.")
	}
	switch b.Period {
	case wire.BudgetPeriodDay, wire.BudgetPeriodMonth:
	default:
		return b, fail(invalidParams, "A budget is for a day or a month.")
	}
	switch b.Mode {
	case "":
		b.Mode = wire.BudgetModeWarn
	case wire.BudgetModeWarn, wire.BudgetModeStop:
	default:
		return b, fail(invalidParams, "A budget is Warn only or Stop.")
	}
	if b.Currency == "" {
		b.Currency = "USD"
	}
	if !currencyCode.MatchString(b.Currency) {
		return b, fail(invalidParams, "A budget's currency is a code such as USD.")
	}
	if math.IsNaN(b.Amount) || b.Amount <= 0 || b.Amount > mostBudgetUSD {
		return b, fail(invalidParams, "A budget is more than 0 and at most %d.", mostBudgetUSD)
	}
	if len(b.WarnAt) > mostWarnAt {
		return b, fail(invalidParams, "A budget warns at most at %d percentages.", mostWarnAt)
	}
	for _, at := range b.WarnAt {
		if at < 1 || at > 100 {
			return b, fail(invalidParams, "A budget warns from 1%% to 100%%.")
		}
	}
	if len(b.WarnAt) > 0 {
		b.WarnAt = slices.Compact(slices.Sorted(slices.Values(b.WarnAt)))
	} else {
		b.WarnAt = nil
	}
	if h := strings.TrimSpace(deref(b.Holder)); h == "" {
		b.Holder = nil
	} else if len(h) > mostBudgetHolder {
		return b, fail(invalidParams, "A budget's holder is a person's id.")
	} else {
		b.Holder = &h
	}
	b.ID = budgetID(b)
	return b, nil
}

// cleanBudgets checks an admin's budgets: at most mostBudgets, one for each id, of projects and
// centres that are there.
func (s *Service) cleanBudgets(in []wire.Budget, centres wire.CostCentres) ([]wire.Budget, error) {
	if len(in) > mostBudgets {
		return nil, fail(invalidParams, "There are at most %d budgets.", mostBudgets)
	}
	out := make([]wire.Budget, 0, len(in))
	seen := map[string]bool{}
	for _, b := range in {
		b, err := cleanBudget(b)
		if err != nil {
			return nil, err
		}
		switch b.Scope {
		case wire.BudgetScopeProject:
			if s.records.Project(*b.Of) == nil {
				return nil, fail(invalidParams, "There is no project %s for a budget.", *b.Of)
			}
		case wire.BudgetScopeCentre:
			if !slices.ContainsFunc(centres.Centres, func(c wire.CostCentre) bool { return c.ID == *b.Of }) {
				return nil, fail(invalidParams, "There is no cost centre %s for a budget.", *b.Of)
			}
		}
		if seen[b.ID] {
			return nil, fail(invalidParams, "There is one budget a %s for each %s.", b.Period, b.Scope)
		}
		seen[b.ID] = true
		out = append(out, b)
	}
	return out, nil
}

// readBudgets is the kept budgets, each cleaned again; one that no longer reads is let go, and
// with none kept, the organisation's monthly budget from before #5522.
func (s *Service) readBudgets(p *wire.ReportPolicy) {
	if p.Budgets == nil {
		if usd, ok := p.BudgetsUSD[orgBudget]; ok && usd > 0 {
			p.Budgets = []wire.Budget{orgMonthBudget(usd)}
		}
	}
	kept := []wire.Budget{}
	for _, b := range p.Budgets {
		if b, err := cleanBudget(b); err == nil && len(kept) < mostBudgets {
			kept = append(kept, b)
		}
	}
	p.Budgets = kept
	mirrorOrgBudget(p)
}

// mirrorOrgBudget sets budgetsUSD["org"] from the budget org:month in US dollars, for a client
// before #5522.
func mirrorOrgBudget(p *wire.ReportPolicy) {
	p.BudgetsUSD = map[string]float64{}
	for _, b := range p.Budgets {
		if b.ID == "org:month" && b.Currency == "USD" {
			p.BudgetsUSD[orgBudget] = b.Amount
		}
	}
}

// withOldOrgBudget is the budgets a client before #5522 means: the ones kept, with the
// organisation's monthly budget set from its budgetsUSD (removed when it sends none).
func withOldOrgBudget(kept []wire.Budget, usd float64) []wire.Budget {
	out := slices.DeleteFunc(slices.Clone(kept), func(b wire.Budget) bool { return b.ID == "org:month" })
	if usd > 0 {
		out = append([]wire.Budget{orgMonthBudget(usd)}, out...)
	}
	return out
}

// budgetPeriod is when a budget's period started and when it ends, UTC.
func budgetPeriod(b wire.Budget, now time.Time) (from, until time.Time) {
	y, m, d := now.UTC().Date()
	if b.Period == wire.BudgetPeriodDay {
		from = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return from, from.AddDate(0, 0, 1)
	}
	from = time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 1, 0)
}

// budgetState is where spent is against a budget: reached at 100%, a warning at a warnAt
// below that.
func budgetState(b wire.Budget, spent float64) wire.BudgetState {
	if spent >= b.Amount {
		return wire.BudgetStateReached
	}
	warnAt := b.WarnAt
	if len(warnAt) == 0 {
		warnAt = defaultWarnAt
	}
	for _, at := range warnAt {
		if at < 100 && spent*100 >= b.Amount*float64(at) {
			return wire.BudgetStateWarning
		}
	}
	return wire.BudgetStateUnder
}

// budgetStatuses is what each budget's scope spent in its period so far, from this month's rows
// of every person, seats too. A centre's budget counts the shares that resolve to it on their
// own day (its direct spend, not a part of shared overhead).
func (s *Service) budgetStatuses(ctx context.Context, budgets []wire.Budget, policy wire.ReportPolicy, centres wire.CostCentres, now time.Time) ([]wire.BudgetStatus, error) {
	if len(budgets) == 0 {
		return nil, nil
	}
	first := now.UTC().Format("2006-01") + "-01"
	all := func(string) bool { return true }
	rows, err := s.reportFrom(ctx, usageDaysPrefix, first, all)
	if err != nil {
		return nil, err
	}
	if rows, err = s.withSeats(ctx, rows, usageDaysPrefix, first, all, policy.SeatsUSD, now); err != nil {
		return nil, err
	}
	raised, err := s.budgetRaised(ctx, budgets, now)
	if err != nil {
		return nil, err
	}
	resolve := spendreport.NewResolver(centres.Rules)
	centreOf := make([]string, len(rows))
	for i, row := range rows {
		centreOf[i] = rowCentre(resolve, row)
	}
	out := make([]wire.BudgetStatus, 0, len(budgets))
	for _, b := range budgets {
		from, until := budgetPeriod(b, now)
		day := from.Format(usageDayLayout)
		spent := 0.0
		for i, row := range rows {
			if len(row.At) < len(day) || row.At[:len(day)] < day {
				continue
			}
			switch b.Scope {
			case wire.BudgetScopeProject:
				if deref(row.Project) != deref(b.Of) {
					continue
				}
			case wire.BudgetScopeCentre:
				if centreOf[i] != deref(b.Of) {
					continue
				}
			}
			spent += row.Cost[b.Currency]
		}
		// Ask for More's approved amounts count on top of the budget in this period (#5528).
		counted := b
		counted.Amount += raised[b.ID]
		state := budgetState(counted, spent)
		status := wire.BudgetStatus{Budget: b, Name: s.budgetName(b, centres), Spent: spent, State: state,
			Until: wire.DateOf(until), Stopped: b.Mode == wire.BudgetModeStop && state == wire.BudgetStateReached}
		if more := raised[b.ID]; more > 0 {
			status.Raised = &more
		}
		out = append(out, status)
	}
	return out, nil
}

// budgetName is what a budget is of, in words.
func (s *Service) budgetName(b wire.Budget, centres wire.CostCentres) string {
	switch b.Scope {
	case wire.BudgetScopeProject:
		if p := s.records.Project(deref(b.Of)); p != nil && p.Name != "" {
			return p.Name
		}
	case wire.BudgetScopeCentre:
		for _, c := range centres.Centres {
			if c.ID == deref(b.Of) {
				return c.Name
			}
		}
	case wire.BudgetScopeOrg:
		if settings := s.records.Settings(); settings != nil && settings.Name != "" {
			return settings.Name
		}
		if s.cfg.Name != "" {
			return s.cfg.Name
		}
		return "The organisation"
	}
	return deref(b.Of)
}

// lensBudgets is the budgets of a lens: a project's own; for an admin, the organisation's and
// every centre's; for a holder, their centres'. Me has none.
func lensBudgets(budgets []wire.Budget, scope *wire.ReportScope, admin bool, held map[string]wire.CostCentre) []wire.Budget {
	var out []wire.Budget
	for _, b := range budgets {
		switch {
		case scope.Kind == wire.ReportScopeKindProject:
			if b.Scope == wire.BudgetScopeProject && deref(b.Of) == deref(scope.Project) {
				out = append(out, b)
			}
		case scope.Kind == wire.ReportScopeKindOrg && held != nil:
			if _, ok := held[deref(b.Of)]; ok && b.Scope == wire.BudgetScopeCentre {
				out = append(out, b)
			}
		case scope.Kind == wire.ReportScopeKindOrg && admin:
			if b.Scope != wire.BudgetScopeProject {
				out = append(out, b)
			}
		}
	}
	return out
}

// MARK: Stop

// budgetStops is the Stop budgets reached, as this copy of the control plane last added them up.
type budgetStops struct {
	// adding is held while the budgets are added up, so two do not read the month at once.
	adding sync.Mutex
	mu     sync.Mutex
	// checked is when they were last added up; zero before the first time.
	checked time.Time
	// later says a check waits for budgetsCheckEvery to pass.
	later bool
	// stops are the reached Stop budgets; rules are the cost centre rules they were resolved with.
	stops []budgetStop
	rules []wire.CostCentreRule
}

type budgetStop struct {
	status wire.BudgetStatus
}

// checkBudgetsNow is checkBudgets at most once each budgetsCheckEvery: each machine's rollup
// asks, and a month's rows are read each time. A rollup within it is added up when it passes.
func (s *Service) checkBudgetsNow(ctx context.Context, now time.Time) {
	b := &s.budgetStops
	b.mu.Lock()
	wait := budgetsCheckEvery - now.Sub(b.checked)
	if b.checked.IsZero() || wait <= 0 {
		b.mu.Unlock()
		s.checkBudgets(ctx, now)
		return
	}
	if b.later {
		b.mu.Unlock()
		return
	}
	b.later = true
	b.mu.Unlock()
	time.AfterFunc(wait, func() {
		b.mu.Lock()
		b.later = false
		b.mu.Unlock()
		select {
		case <-s.stop:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), userDeliveryTimeout)
		defer cancel()
		s.checkBudgets(ctx, time.Now())
	})
}

// checkBudgets adds the Stop budgets up, and tells the machines held here when which are
// reached changed.
func (s *Service) checkBudgets(ctx context.Context, now time.Time) {
	if !s.addBudgets(ctx, now) {
		return
	}
	for _, host := range s.router.HostsHeldHere() {
		s.sendHostUser(host)
	}
}

// addBudgets adds the Stop budgets up and keeps which are reached; it says whether that
// changed what a machine is told.
func (s *Service) addBudgets(ctx context.Context, now time.Time) bool {
	b := &s.budgetStops
	b.adding.Lock()
	defer b.adding.Unlock()
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return false
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return false
	}
	stopping := slices.DeleteFunc(slices.Clone(policy.Budgets), func(b wire.Budget) bool { return b.Mode != wire.BudgetModeStop })
	statuses, err := s.budgetStatuses(ctx, stopping, policy, centres, now)
	if err != nil {
		s.log("reports: the Stop budgets could not be added up: " + err.Error())
		return false
	}
	var stops []budgetStop
	for _, st := range statuses {
		if st.Stopped {
			stops = append(stops, budgetStop{status: st})
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := !slices.EqualFunc(b.stops, stops, func(x, y budgetStop) bool {
		return x.status.Budget.ID == y.status.Budget.ID && x.status.Until == y.status.Until && x.status.Name == y.status.Name &&
			x.status.Budget.Amount == y.status.Budget.Amount && deref(x.status.Raised) == deref(y.status.Raised)
	})
	// A rule moved a project between centres: what a centre's stop covers moved too.
	changed = changed || len(stops) > 0 && !slices.Equal(b.rules, centres.Rules)
	b.checked, b.stops, b.rules = now, stops, centres.Rules
	if changed {
		for _, st := range stops {
			s.log(fmt.Sprintf("reports: Stop budget %s reached: %.2f of %.2f %s", st.status.Budget.ID, st.status.Spent, st.status.Budget.Amount, st.status.Budget.Currency))
		}
	}
	return changed
}

// budgetStopsFor is the reached Stop budgets for a user's machines: each with the projects it
// covers. A cost centre covers the projects whose rule names it today and, when the user's own
// rule names it, the user's turns in no project or in a project with no rule. A feature rule is
// not resolved here: a machine does not know a turn's feature before it is charged.
func (s *Service) budgetStopsFor(user string, now time.Time) []wire.BudgetStop {
	b := &s.budgetStops
	b.mu.Lock()
	checked := !b.checked.IsZero()
	b.mu.Unlock()
	if !checked {
		// A copy that just started: add them up before the first machine is told, so a restart
		// does not lift a stop. The machine being told is told here, not again.
		ctx, cancel := context.WithTimeout(context.Background(), userDeliveryTimeout)
		s.addBudgets(ctx, now)
		cancel()
	}
	b.mu.Lock()
	stops, rules := b.stops, b.rules
	b.mu.Unlock()
	resolve := spendreport.NewResolver(rules)
	var out []wire.BudgetStop
	day := now.UTC().Format(usageDayLayout)
	for _, st := range stops {
		until := st.status.Until.Time()
		if !now.Before(until) {
			continue
		}
		stop := wire.BudgetStop{Budget: st.status.Budget.ID, Words: stopWords(st.status), Until: st.status.Until}
		switch st.status.Budget.Scope {
		case wire.BudgetScopeOrg:
			yes := true
			stop.All = &yes
		case wire.BudgetScopeProject:
			stop.Projects = []string{deref(st.status.Budget.Of)}
		case wire.BudgetScopeCentre:
			centre := deref(st.status.Budget.Of)
			own := resolve.Centre(day, "", "", user) == centre
			for _, p := range s.records.Projects() {
				switch resolve.Centre(day, "", p.ID, "") {
				case centre:
					stop.Projects = append(stop.Projects, p.ID)
				case "":
					if own {
						stop.Projects = append(stop.Projects, p.ID)
					}
				}
			}
			if own {
				yes := true
				stop.NoProject = &yes
			}
			if len(stop.Projects) == 0 && !own {
				continue
			}
		}
		out = append(out, stop)
	}
	return out
}

// stopWords is why a machine refuses a new turn at a Stop budget.
func stopWords(st wire.BudgetStatus) string {
	b := st.Budget
	period, when := "this month's", "on "+st.Until.Time().UTC().Format("2 January")+" at 00:00 UTC"
	if b.Period == wire.BudgetPeriodDay {
		period, when = "today's", "at 00:00 UTC"
	}
	of := st.Name
	switch b.Scope {
	case wire.BudgetScopeProject:
		of = "The project " + st.Name
	case wire.BudgetScopeCentre:
		of = "The cost centre " + st.Name
	}
	return fmt.Sprintf("%s has used %s budget of %s, so no new turn starts. It starts again %s.", of, period, moneyWords(b.Amount+deref(st.Raised), b.Currency), when)
}

// moneyWords is an amount in its currency: $4,000 or 38.20 EUR.
func moneyWords(amount float64, currency string) string {
	whole := amount == math.Trunc(amount)
	text := fmt.Sprintf("%.2f", amount)
	if whole {
		text = fmt.Sprintf("%.0f", amount)
	}
	// Thousands, for the whole part.
	intPart, frac, _ := strings.Cut(text, ".")
	var grouped []string
	for len(intPart) > 3 {
		grouped = append([]string{intPart[len(intPart)-3:]}, grouped...)
		intPart = intPart[:len(intPart)-3]
	}
	grouped = append([]string{intPart}, grouped...)
	text = strings.Join(grouped, ",")
	if frac != "" {
		text += "." + frac
	}
	if currency == "USD" {
		return "$" + text
	}
	return text + " " + currency
}
