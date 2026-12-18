package controlplane

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const outputMonth = "2006-01"

func checkOutputBaselines(centres wire.CostCentres, baselines map[string]wire.OutputBaseline) error {
	ids := map[string]bool{}
	for _, centre := range centres.Centres {
		ids[centre.ID] = true
	}
	for id, period := range baselines {
		if !ids[id] {
			return fail(invalidParams, "The baseline must name an existing cost centre.")
		}
		from, startErr := time.Parse(time.DateOnly, period.From)
		through, endErr := time.Parse(time.DateOnly, period.Through)
		if startErr != nil || endErr != nil || through.Before(from) || through.After(time.Now().UTC().Truncate(24*time.Hour)) {
			return fail(invalidParams, "Enter a baseline from its first through its last UTC day, up to today.")
		}
	}
	return nil
}

func (s *Service) outputReport(ctx context.Context, q wire.OutputQuery, user string, now time.Time) (wire.OutputReport, error) {
	var out wire.OutputReport
	month, err := time.Parse(outputMonth, q.Month)
	if err != nil || q.Month > now.UTC().Format(outputMonth) ||
		q.Month < now.UTC().AddDate(0, -7, 0).Format(outputMonth) || (q.Months != 1 && q.Months != 3 && q.Months != 6) {
		return out, fail(invalidParams, "Select a recent month and a range of 1, 3 or 6 months.")
	}
	if q.By != "centre" && q.By != "project" && q.By != "feature" && q.By != "epic" {
		return out, fail(invalidParams, "Group output by cost centre, project, feature or epic.")
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return out, err
	}
	admin := s.isAdmin(user)
	held := heldCentres(centres, user)
	holderOrg := q.Scope.Kind == wire.ReportScopeKindOrg && !admin && len(held) > 0
	scope, keep, err := s.reportScope(ctx, &q.Scope, user, admin || holderOrg)
	if err != nil {
		return out, err
	}
	visible := map[string]string{}
	for _, centre := range centres.Centres {
		if admin || held[centre.ID].ID != "" {
			visible[centre.ID] = centre.Name
		}
	}
	if q.Centre != nil && visible[*q.Centre] == "" {
		return out, fail(notPermitted, "Select a cost centre you can see.")
	}
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return out, err
	}
	rows, err := s.reportFrom(ctx, usageDaysPrefix, usageDayCutoff(now), keep)
	if err != nil {
		return out, err
	}
	// Output uses the recorded share prices. The current seat policy does not reprice historic work.
	rows = projectRows(rows, scope)
	resolve := spendreport.NewResolver(centres.Rules)
	if holderOrg {
		rows = slices.DeleteFunc(rows, func(row wire.ReportRow) bool {
			return row.Charge != nil && row.Charge.Method == wire.ChargeMethodUnassigned ||
				held[rowCentre(resolve, row)].ID == ""
		})
	}
	nodes, err := s.scopeLineage(ctx, keep)
	if err != nil {
		return out, err
	}
	names := map[string]string{}
	projects := s.records.Projects()
	for i := range projects {
		p := &projects[i]
		names[p.ID] = p.Name
	}
	return outputOf(q, month, rows, nodes, resolve, visible, names, policy.OutputBaselines), nil
}

type outputBucket struct {
	counts wire.OutputCounts
	seen   map[wire.LineageNode]bool
}

func (b *outputBucket) add(node wire.LineageNode, share wire.ReportRow) {
	pr := node.Kind == lineage.KindPR
	if !b.seen[node] {
		b.seen[node] = true
		if pr {
			b.counts.Merged++
		} else {
			b.counts.Closed++
		}
	}
	if pr {
		addOutputCost(b.counts.PrCost, share.Cost)
		b.counts.PrUnpriced = b.counts.PrUnpriced || share.UnpricedTurns > 0
	} else {
		addOutputCost(b.counts.IssueCost, share.Cost)
		b.counts.IssueUnpriced = b.counts.IssueUnpriced || share.UnpricedTurns > 0
	}
}

func newOutputBucket() *outputBucket {
	return &outputBucket{
		counts: wire.OutputCounts{PrCost: map[string]float64{}, IssueCost: map[string]float64{}},
		seen:   map[wire.LineageNode]bool{},
	}
}

func addOutputCost(dst, cost map[string]float64) {
	for currency, value := range cost {
		dst[currency] += value
	}
}

type outputGroup struct {
	name     string
	current  *outputBucket
	baseline *outputBucket
	period   *wire.OutputBaseline
}

func (g outputGroup) row(key string) wire.OutputRow {
	r := wire.OutputRow{Key: key, Name: g.name, Current: g.current.counts, Period: g.period}
	if g.baseline != nil {
		r.Baseline = &g.baseline.counts
	}
	return r
}

func makeOutputGroup(name, centre string, baselines map[string]wire.OutputBaseline) outputGroup {
	g := outputGroup{name: name, current: newOutputBucket()}
	if baseline, ok := baselines[centre]; ok {
		g.baseline, g.period = newOutputBucket(), &baseline
	}
	return g
}

func (g outputGroup) add(node wire.LineageNode, share wire.ReportRow, day, first, end string) {
	if day >= first && day < end {
		g.current.add(node, share)
	}
	if g.period != nil && day >= g.period.From && day <= g.period.Through {
		g.baseline.add(node, share)
	}
}

func outputOf(q wire.OutputQuery, month time.Time, rows []wire.ReportRow, nodes []wire.LineageCostNode,
	resolve spendreport.Resolver, centres, projects map[string]string, baselines map[string]wire.OutputBaseline) wire.OutputReport {
	first := month.AddDate(0, 1-int(q.Months), 0)
	start, end := first.Format(time.DateOnly), month.AddDate(0, 1, 0).Format(time.DateOnly)
	out := wire.OutputReport{Months: []wire.OutputRow{}, Groups: []wire.OutputRow{}, Centres: []wire.OutputCentre{}, Excluded: map[string]float64{}}
	for _, id := range slices.Sorted(maps.Keys(centres)) {
		out.Centres = append(out.Centres, wire.OutputCentre{ID: id, Name: centres[id]})
	}
	dates, epics := outputNodeDetails(nodes)
	selected := deref(q.Centre)
	if q.Scope.Kind == wire.ReportScopeKindMe {
		baselines = nil
	}
	total := makeOutputGroup("Total", selected, baselines)
	months := map[string]*outputBucket{}
	for at := first; !at.After(month); at = at.AddDate(0, 1, 0) {
		months[at.Format(outputMonth)] = newOutputBucket()
	}
	groups := map[string]outputGroup{}
	for i := range rows {
		share := &rows[i]
		centre := rowCentre(resolve, *share)
		if q.Centre != nil && selected != centre {
			continue
		}
		node := wire.LineageNode{}
		if share.Charge != nil && share.Charge.Node != nil && share.Charge.Method == wire.ChargeMethodDirect {
			node = *share.Charge.Node
		}
		day, done := dates[node]
		if !done {
			if share.At >= start && share.At < end {
				addOutputCost(out.Excluded, share.Cost)
				out.ExcludedUnpriced = out.ExcludedUnpriced || share.UnpricedTurns > 0
			}
			continue
		}
		total.add(node, *share, day, start, end)
		if bucket := months[day[:7]]; bucket != nil {
			bucket.add(node, *share)
		}
		key, name := outputGroupName(q.By, *share, centre, centres, projects, epics)
		baselineID := selected
		if q.By == "centre" {
			baselineID = key
		}
		period, comparing := baselines[baselineID]
		if (day < start || day >= end) && (!comparing || day < period.From || day > period.Through) {
			continue
		}
		g, ok := groups[key]
		if !ok {
			g = makeOutputGroup(name, baselineID, baselines)
		}
		g.add(node, *share, day, start, end)
		groups[key] = g
	}
	for _, key := range slices.Sorted(maps.Keys(months)) {
		out.Months = append(out.Months, wire.OutputRow{Key: key, Name: key, Current: months[key].counts})
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		out.Groups = append(out.Groups, groups[key].row(key))
	}
	out.Summary = total.row("")
	return out
}

// outputNodeDetails indexes completion dates and known titles by their Lineage refs.
func outputNodeDetails(nodes []wire.LineageCostNode) (map[wire.LineageNode]string, map[string]string) {
	dates := map[wire.LineageNode]string{}
	epics := map[string]string{}
	for i := range nodes {
		n := &nodes[i]
		if done := outputEnd(*n); done != nil {
			dates[n.Node] = done.Time().UTC().Format(time.DateOnly)
		}
		if n.Resolved != nil {
			epics[n.Node.Ref] = n.Resolved.Title
		}
	}
	return dates, epics
}

func outputGroupName(by string, share wire.ReportRow, centre string, centres, projects, epics map[string]string) (key, name string) {
	switch by {
	case "project":
		key = deref(share.Project)
		name = projects[key]
	case "feature":
		key = deref(share.Charge.Feature)
	case "epic":
		key = deref(share.Charge.Epic)
		name = epics[key]
	default:
		if centre != "" && centres[centre] == "" {
			return "\x00", "Other cost centres"
		}
		key, name = centre, centres[centre]
	}
	if name == "" {
		name = key
	}
	if name == "" {
		name = "No " + by
		if by == "centre" {
			name = "No cost centre"
		}
	}
	return key, name
}

func outputEnd(n wire.LineageCostNode) *wire.Date {
	state := ""
	if n.Resolved != nil {
		state = deref(n.Resolved.State)
	}
	switch n.Node.Kind {
	case lineage.KindPR:
		if state == "merged" && n.Resolved.ClosedAt != nil {
			return n.Resolved.ClosedAt
		}
		if deref(n.Outcome) == lineage.OutcomeMerged || deref(n.Outcome) == lineage.OutcomeReverted {
			return n.EndedAt
		}
	case lineage.KindIssue:
		if state == "closed" {
			return n.Resolved.ClosedAt
		}
	}
	return nil
}
