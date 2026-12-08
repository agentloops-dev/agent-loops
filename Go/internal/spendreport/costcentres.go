package spendreport

import (
	"maps"
	"slices"
	"sort"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Cost centres (#5520, spec #5519): a share of spend keeps the work it was banked for, never
// a centre. A centre is a dated rule applied when spend is read, so a rule made today does
// not move the spend of the days before it.

// Resolver gives a share its cost centre from an organisation's dated rules.
type Resolver struct {
	rules map[wire.CostCentreMatch]map[string][]datedCentre
}

type datedCentre struct{ from, centre string }

// NewResolver is a resolver of rules. Of two rules for the same thing on the same day, the
// later in the list wins.
func NewResolver(rules []wire.CostCentreRule) Resolver {
	r := Resolver{rules: map[wire.CostCentreMatch]map[string][]datedCentre{}}
	for _, rule := range rules {
		if r.rules[rule.Match] == nil {
			r.rules[rule.Match] = map[string][]datedCentre{}
		}
		r.rules[rule.Match][rule.Value] = append(r.rules[rule.Match][rule.Value], datedCentre{rule.From, rule.Centre})
	}
	for _, byValue := range r.rules {
		for _, list := range byValue {
			sort.SliceStable(list, func(i, j int) bool { return list[i].from < list[j].from })
		}
	}
	return r
}

// Centre is the cost centre of a share of the period at (a UTC hour or day) whose work was
// feature, project and person: the rule of that day for its feature, else its project, else
// its person (feature > project > person). Empty is no cost centre. A rule whose centre is
// empty ends the one before it, and the next match is tried.
func (r Resolver) Centre(at, feature, project, person string) string {
	day := at
	if len(day) > len(dayLayout) {
		day = day[:len(dayLayout)]
	}
	for _, m := range []struct {
		match wire.CostCentreMatch
		value string
	}{{wire.CostCentreMatchFeature, feature}, {wire.CostCentreMatchProject, project}, {wire.CostCentreMatchPerson, person}} {
		if m.value == "" {
			continue
		}
		if centre := r.on(m.match, m.value, day); centre != "" {
			return centre
		}
	}
	return ""
}

// ShareCentre is Centre for a report row's share: an Other share (the spend over a machine's
// line limit) has no one work, so only its person's rule applies.
func (r Resolver) ShareCentre(at, project, person string, charge *wire.ChargeWork) string {
	feature := ""
	if charge != nil {
		feature = deref(charge.Feature)
		if charge.Method == wire.ChargeMethodOther {
			feature, project = "", ""
		}
	}
	return r.Centre(at, feature, project, person)
}

// on is the centre of the last rule for value from on or before day.
func (r Resolver) on(match wire.CostCentreMatch, value, day string) string {
	centre := ""
	for _, rule := range r.rules[match][value] {
		if rule.from > day {
			break
		}
		centre = rule.centre
	}
	return centre
}

const dayLayout = "2006-01-02"

// centreSpend adds up spend by cost centre, and what of it is shared: overhead and idle of
// no centre, spread over the centres by their direct spend in the same period (spec #5519,
// question 3). Unassigned is never spread.
type centreSpend struct {
	total  totals
	direct map[string]totals             // period, centre, currency
	shared map[string]map[string]float64 // period, currency
}

func newCentreSpend() *centreSpend {
	return &centreSpend{total: totals{}, direct: map[string]totals{}, shared: map[string]map[string]float64{}}
}

// AddCentre adds a share of the period at to its cost centre (Resolver.ShareCentre). A
// share with no charge comes from a machine before #5531 and counts as direct.
func (b Breakdown) AddCentre(at, centre string, charge *wire.ChargeWork, cost map[string]float64) {
	if b.centres == nil || len(cost) == 0 {
		return
	}
	c := b.centres
	c.total.add(centre, cost)
	method := wire.ChargeMethodDirect
	if charge != nil {
		method = charge.Method
	}
	switch {
	case centre != "" && method == wire.ChargeMethodDirect:
		if c.direct[at] == nil {
			c.direct[at] = totals{}
		}
		c.direct[at].add(centre, cost)
	case centre == "" && (method == wire.ChargeMethodOverhead || method == wire.ChargeMethodIdle):
		if c.shared[at] == nil {
			c.shared[at] = map[string]float64{}
		}
		for currency, amount := range cost {
			c.shared[at][currency] += amount
		}
	}
}

// rows is spend by centre, with each centre's part of the shared spend; the empty key's
// shared is minus what it gave, so cost plus shared adds up to the same total.
func (c *centreSpend) rows() []wire.SpendTotal {
	shared := totals{}
	for _, at := range slices.Sorted(maps.Keys(c.shared)) {
		for currency, amount := range c.shared[at] {
			base := 0.0
			for _, byCurrency := range c.direct[at] {
				base += byCurrency[currency]
			}
			if base <= 0 || amount == 0 {
				continue
			}
			for _, centre := range slices.Sorted(maps.Keys(c.direct[at])) {
				if part := c.direct[at][centre][currency]; part > 0 {
					shared.add(centre, map[string]float64{currency: amount * part / base})
				}
			}
			shared.add("", map[string]float64{currency: -amount})
		}
	}
	out := c.total.rows()
	for i := range out {
		if s := shared[out[i].Key]; len(s) > 0 {
			out[i].Shared = s
		}
	}
	return out
}
