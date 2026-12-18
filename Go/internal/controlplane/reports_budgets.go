package controlplane

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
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
//
// Every budget at a warning or reached goes the same road (#5523), with the words of its notice
// and its holder: a machine posts it once as a notice when the person works on what it covers
// there, and its clients say it in the prompt bar and in New Session.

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
func budgetID(b *wire.Budget) string {
	if b.Scope == wire.BudgetScopeOrg {
		return "org:" + string(b.Period)
	}
	return string(b.Scope) + ":" + deref(b.Of) + ":" + string(b.Period)
}

// orgMonthBudget is the organisation's monthly budget in US dollars, the one before #5522.
func orgMonthBudget(usd float64) wire.Budget {
	b := wire.Budget{Scope: wire.BudgetScopeOrg, Amount: usd, Currency: "USD", Period: wire.BudgetPeriodMonth, Mode: wire.BudgetModeWarn}
	b.ID = budgetID(&b)
	return b
}

// cleanBudget checks one budget and fills its defaults: USD, Warn only, its id.
func cleanBudget(b wire.Budget) (wire.Budget, error) { //nolint:gocritic // hugeParam: it changes its own copy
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
	b.ID = budgetID(&b)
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
	for i := range in {
		b, err := cleanBudget(in[i])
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
		case wire.BudgetScopeOrg:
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
	for i := range p.Budgets {
		if b, err := cleanBudget(p.Budgets[i]); err == nil && len(kept) < mostBudgets {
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
	for i := range p.Budgets {
		b := &p.Budgets[i]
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
func budgetPeriod(b *wire.Budget, now time.Time) (from, until time.Time) {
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
func budgetState(b *wire.Budget, spent float64) wire.BudgetState {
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
	for i := range rows {
		row := &rows[i]
		centreOf[i] = rowCentre(resolve, row)
	}
	out := make([]wire.BudgetStatus, 0, len(budgets))
	for j := range budgets {
		b := &budgets[j]
		from, until := budgetPeriod(b, now)
		day := from.Format(usageDayLayout)
		spent := 0.0
		for i := range rows {
			row := &rows[i]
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
			case wire.BudgetScopeOrg:
			}
			spent += row.Cost[b.Currency]
		}
		// Ask for More's approved amounts count on top of the budget in this period (#5528).
		counted := *b
		counted.Amount += raised[b.ID]
		state := budgetState(&counted, spent)
		status := wire.BudgetStatus{Budget: *b, Name: s.budgetName(b, centres), Spent: spent, State: state,
			Until: wire.DateOf(until), Stopped: b.Mode == wire.BudgetModeStop && state == wire.BudgetStateReached}
		if more := raised[b.ID]; more > 0 {
			status.Raised = &more
		}
		out = append(out, status)
	}
	return out, nil
}

// budgetName is what a budget is of, in words.
func (s *Service) budgetName(b *wire.Budget, centres wire.CostCentres) string {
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
	for i := range budgets {
		b := &budgets[i]
		switch {
		case scope.Kind == wire.ReportScopeKindProject:
			if b.Scope == wire.BudgetScopeProject && deref(b.Of) == deref(scope.Project) {
				out = append(out, *b)
			}
		case scope.Kind == wire.ReportScopeKindOrg && held != nil:
			if _, ok := held[deref(b.Of)]; ok && b.Scope == wire.BudgetScopeCentre {
				out = append(out, *b)
			}
		case scope.Kind == wire.ReportScopeKindOrg && admin:
			if b.Scope != wire.BudgetScopeProject {
				out = append(out, *b)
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
	// stops are the reached Stop budgets; notices are every budget at a warning or reached
	// (#5523); rules are the cost centre rules they were resolved with; holders are the
	// holders' names, by budget id.
	stops   []budgetStop
	notices []budgetStop
	rules   []wire.CostCentreRule
	holders map[string]string
}

type budgetStop struct {
	status wire.BudgetStatus
}

// sameBudgetStops says two lists of budgets tell a machine the same: the same budgets, state,
// period, name and amount, and percent used to the ten (so a notice's figure is not sent again
// for each dollar).
func sameBudgetStops(x, y []budgetStop) bool {
	return slices.EqualFunc(x, y, func(x, y budgetStop) bool {
		return x.status.Budget.ID == y.status.Budget.ID && x.status.Until == y.status.Until && x.status.Name == y.status.Name &&
			countedAmount(&x.status) == countedAmount(&y.status) && x.status.State == y.status.State &&
			x.status.Stopped == y.status.Stopped && budgetPercent(&x.status)/10 == budgetPercent(&y.status)/10
	})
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

// checkBudgets adds the budgets up, and tells the machines held here when which are at a
// warning or reached changed.
func (s *Service) checkBudgets(ctx context.Context, now time.Time) {
	if !s.addBudgets(ctx, now) {
		return
	}
	for _, host := range s.router.HostsHeldHere() {
		s.sendHostUser(host)
	}
}

// addBudgets adds the budgets up and keeps which are at a warning or reached, and which Stop
// budgets are reached; it says whether that changed what a machine is told.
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
	// Every budget, Warn only too: the people who work on what it covers get a notice (#5523).
	statuses, err := s.budgetStatuses(ctx, policy.Budgets, policy, centres, now)
	if err != nil {
		s.log("reports: the budgets could not be added up: " + err.Error())
		return false
	}
	var stops, notices []budgetStop
	holders := map[string]string{}
	for i := range statuses {
		st := &statuses[i]
		if st.State == wire.BudgetStateUnder {
			continue
		}
		notices = append(notices, budgetStop{status: *st})
		if h := s.budgetHolders(&st.Budget, centres); h != "" {
			holders[st.Budget.ID] = h
		}
		if st.Stopped {
			stops = append(stops, budgetStop{status: *st})
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := !sameBudgetStops(b.stops, stops) || !sameBudgetStops(b.notices, notices) || !maps.Equal(b.holders, holders)
	// A rule moved a project between centres: what a centre's budget covers moved too.
	changed = changed || len(notices) > 0 && !slices.Equal(b.rules, centres.Rules)
	b.checked, b.stops, b.notices, b.rules, b.holders = now, stops, notices, centres.Rules, holders
	if changed {
		for i := range stops {
			st := &stops[i]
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
	stops, _, rules, holders := s.budgetsTold(now)
	resolve := spendreport.NewResolver(rules)
	projects := s.records.Projects()
	var out []wire.BudgetStop
	for i := range stops {
		st := &stops[i]
		if !now.Before(st.status.Until.Time()) {
			continue
		}
		all, covered, noProject, ok := budgetCovers(&st.status.Budget, user, resolve, projects, now)
		if !ok {
			continue
		}
		stop := wire.BudgetStop{Budget: st.status.Budget.ID, Words: stopWords(&st.status, holders[st.status.Budget.ID]), Until: st.status.Until,
			Projects: covered}
		if all {
			stop.All = &all
		}
		if noProject {
			stop.NoProject = &noProject
		}
		out = append(out, stop)
	}
	return out
}

// budgetsTold is what the machines are told: the reached Stop budgets, the budgets at a warning
// or reached, the cost centre rules and the holders' names. A copy that just started adds them
// up first, so a restart does not lift a stop; the machine being told is told then, not again.
func (s *Service) budgetsTold(now time.Time) (stops, notices []budgetStop, rules []wire.CostCentreRule, holders map[string]string) {
	b := &s.budgetStops
	b.mu.Lock()
	checked := !b.checked.IsZero()
	b.mu.Unlock()
	if !checked {
		ctx, cancel := context.WithTimeout(context.Background(), userDeliveryTimeout)
		s.addBudgets(ctx, now)
		cancel()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stops, b.notices, b.rules, b.holders
}

// budgetCovers is what a budget covers of a user's turns: every turn (the organisation's), the
// projects, and their turns in no project. A cost centre covers the projects whose rule names it
// today and, when the user's own rule names it, the user's turns in no project or in a project
// with no rule. ok is false when it covers none of theirs.
func budgetCovers(b *wire.Budget, user string, resolve spendreport.Resolver, projects []records.Project, now time.Time) (all bool, covered []string, noProject, ok bool) {
	switch b.Scope {
	case wire.BudgetScopeOrg:
		return true, nil, false, true
	case wire.BudgetScopeProject:
		return false, []string{deref(b.Of)}, false, true
	case wire.BudgetScopeCentre:
		day := now.UTC().Format(usageDayLayout)
		centre := deref(b.Of)
		own := resolve.Centre(day, "", "", user) == centre
		for i := range projects {
			p := &projects[i]
			switch resolve.Centre(day, "", p.ID, "") {
			case centre:
				covered = append(covered, p.ID)
			case "":
				if own {
					covered = append(covered, p.ID)
				}
			}
		}
		return false, covered, own, len(covered) > 0 || own
	}
	return false, nil, false, false
}

// budgetNoticesFor is the budgets at a warning or reached for a user's machines (#5523), each
// with what it covers of the user's turns. A machine posts the notice when it has a folder of a
// project it covers (the person works on it there), or for every turn.
func (s *Service) budgetNoticesFor(user string, now time.Time) []wire.BudgetNotice {
	_, notices, rules, holders := s.budgetsTold(now)
	resolve := spendreport.NewResolver(rules)
	projects := s.records.Projects()
	var out []wire.BudgetNotice
	for i := range notices {
		st := &notices[i]
		if !now.Before(st.status.Until.Time()) {
			continue
		}
		all, covered, noProject, ok := budgetCovers(&st.status.Budget, user, resolve, projects, now)
		if !ok {
			continue
		}
		holder := holders[st.status.Budget.ID]
		n := wire.BudgetNotice{Budget: st.status.Budget.ID, State: st.status.State, Percent: int64(budgetPercent(&st.status)),
			Words: noticeWords(&st.status, holder), Line: noticeLine(&st.status), Until: st.status.Until, Projects: covered}
		if st.status.Stopped {
			n.Stopped = new(st.status.Stopped)
		}
		if holder != "" {
			n.Holder = &holder
		}
		if all {
			n.All = &all
		}
		if noProject {
			n.NoProject = &noProject
		}
		out = append(out, n)
	}
	return out
}

// countedAmount is a budget's amount with what Ask for More approved for this period (#5528).
func countedAmount(st *wire.BudgetStatus) float64 {
	return st.Budget.Amount + deref(st.Raised)
}

// budgetPercent is how much of a budget is used, in whole percent, at most 999.
func budgetPercent(st *wire.BudgetStatus) int {
	amount := countedAmount(st)
	if amount <= 0 {
		return 0
	}
	return min(int(math.Floor(st.Spent*100/amount+1e-9)), 999)
}

// budgetHolders is the names of who holds a budget: its own holder, else its cost centre's
// holders. "" with none, or none with a name.
func (s *Service) budgetHolders(b *wire.Budget, centres wire.CostCentres) string {
	ids := []string{}
	if h := deref(b.Holder); h != "" {
		ids = append(ids, h)
	} else if b.Scope == wire.BudgetScopeCentre {
		for _, c := range centres.Centres {
			if c.ID == deref(b.Of) {
				ids = c.Holders
			}
		}
	}
	var names []string
	for _, id := range ids {
		if name := s.personName(id); name != "" {
			names = append(names, name)
		}
	}
	return andWords(names)
}

// andWords is names as a list in words: "Bea", "Bea and Cal", "Ann, Bea and Cal".
func andWords(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// budgetOfWords is what a budget is of, to start a sentence: "The project Shop".
func budgetOfWords(st *wire.BudgetStatus) string {
	switch st.Budget.Scope {
	case wire.BudgetScopeProject:
		return "The project " + st.Name
	case wire.BudgetScopeCentre:
		return "The cost centre " + st.Name
	case wire.BudgetScopeOrg:
	}
	return st.Name
}

// budgetPeriodWords is the period and when it starts again: "this month's" and "on 1 January at
// 00:00 UTC".
func budgetPeriodWords(st *wire.BudgetStatus) (period, when string) {
	if st.Budget.Period == wire.BudgetPeriodDay {
		return "today's", "at 00:00 UTC"
	}
	return "this month's", "on " + st.Until.Time().UTC().Format("2 January") + " at 00:00 UTC"
}

// untilWords is when a budget starts again after "until": "00:00 UTC", "1 January at 00:00 UTC".
func untilWords(when string) string {
	return strings.TrimPrefix(strings.TrimPrefix(when, "on "), "at ")
}

// holderWords is the sentence that names who holds a budget.
func holderWords(holder string) string {
	if holder == "" {
		return "It has no holder: an admin can raise it."
	}
	return "Its holder is " + holder + "."
}

// noticeWords is the notice for a budget at a warning or reached (#5523).
func noticeWords(st *wire.BudgetStatus, holder string) string {
	period, when := budgetPeriodWords(st)
	words := fmt.Sprintf("%s has used %d%% of %s budget of %s.", budgetOfWords(st), budgetPercent(st), period, moneyWords(countedAmount(st), st.Budget.Currency))
	if st.Stopped {
		words += " No new turn starts until " + untilWords(when) + "."
	} else {
		words += " It starts again " + when + "."
	}
	return words + " " + holderWords(holder)
}

// noticeLine is New Session's short line for a budget at a warning or reached (#5523).
func noticeLine(st *wire.BudgetStatus) string {
	period, when := budgetPeriodWords(st)
	if st.Stopped {
		return fmt.Sprintf("%s budget of %s is used: no new turn starts until %s.", upperFirst(period), moneyWords(countedAmount(st), st.Budget.Currency), untilWords(when))
	}
	return fmt.Sprintf("%d%% of %s budget of %s is used. It starts again %s.", budgetPercent(st), period, moneyWords(countedAmount(st), st.Budget.Currency), when)
}

// upperFirst is words with a capital first letter.
func upperFirst(words string) string {
	if words == "" {
		return words
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

// stopWords is why a machine refuses a new turn at a Stop budget, and who holds it (#5523).
func stopWords(st *wire.BudgetStatus, holder string) string {
	period, when := budgetPeriodWords(st)
	return fmt.Sprintf("%s has used %s budget of %s, so no new turn starts. It starts again %s. %s", budgetOfWords(st), period,
		moneyWords(countedAmount(st), st.Budget.Currency), when, holderWords(holder))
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
