package agentsd

import (
	"bytes"
	"encoding/csv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// bankCharge fixes the folder's project and the work at banking. Each share holds
// its spend already allocated, so summing rows gives the full cost.
func (d *Daemon) bankCharge(a *wire.Agent, runtime string, at time.Time, cost wire.LineageCost, estimated bool) {
	var base wire.ChargeWork
	if a != nil {
		base.Project = projectOfFolder(folderPath(a))
		if account := deref(a.AccountID); account != "" && account != "default" {
			base.Account = &account
		}
		if model := agentModel(a); model != "" {
			base.Model = &model
		}
	}
	workflow := chargeWorkflow(a)
	base.Method = wire.ChargeMethodUnassigned
	if workflow != "" {
		base.Method = wire.ChargeMethodOverhead
	} else if a != nil {
		base.Node = new(d.sessionNode(a.ID))
	}
	folder, route, hour := reportFolder(a), reportRoute(a), utcHour(at)
	d.bankWorkWithReport(a, cost, func(work []wire.LineageNode, shares []wire.LineageCost) {
		lines := d.chargeShares(&base, work, shares, cost.Cost)
		d.reportMu.Lock()
		defer d.reportMu.Unlock()
		if a != nil {
			if current := d.Store.Agent(a.ID); current != nil && current.ChargeAssignment != nil {
				lines = []spendShare{{charge: assignedCharge(base, current.ChargeAssignment), cost: cost.Cost}}
			}
		}
		for _, line := range lines {
			line.charge = withChargeFeature(line.charge, a)
			row := rowForProject(wire.UsageRollupRow{Charge: &line.charge, Cost: line.cost}, base.Project)
			if estimated {
				row.EstimatedCost = line.cost
			}
			d.addReportLocked(folder, runtime, workflow, route, hour, row)
		}
		d.reportChangedLocked()
	})
}

type spendShare struct {
	charge wire.ChargeWork
	cost   map[string]float64
}

func (d *Daemon) chargeShares(base *wire.ChargeWork, work []wire.LineageNode, shares []wire.LineageCost, cost map[string]float64) []spendShare {
	if len(work) == 0 {
		return []spendShare{{charge: *base, cost: cost}}
	}
	var lines []spendShare
	for i, node := range work {
		issues := d.chargeIssues(node)
		if len(issues) == 0 {
			lines = append(lines, spendShare{charge: *base, cost: shares[i].Cost})
			continue
		}
		line := *base
		line.Node, line.Method = &node, wire.ChargeMethodDirect
		for j, share := range lineage.Split(shares[i], len(issues)) {
			line.Epic, line.Feature = d.chargeInitiative(issues[j])
			lines = append(lines, spendShare{charge: line, cost: share.Cost})
		}
	}
	return lines
}

func withChargeFeature(line wire.ChargeWork, a *wire.Agent) wire.ChargeWork { //nolint:gocritic // hugeParam: the body changes its own copy
	if line.Method == wire.ChargeMethodUnassigned {
		if feature := chargeFeature(a); feature != nil {
			line.Method, line.Node, line.Feature = wire.ChargeMethodDirect, nil, feature
		}
	}
	return line
}

// chargeWorkflow names the workflow or helper role for overhead.
func chargeWorkflow(a *wire.Agent) string {
	workflow := reportWorkflow(a)
	if a == nil || workflow != "" {
		return workflow
	}
	for _, label := range a.Labels {
		if label.Value == "lead" {
			return "lead"
		}
	}
	switch role := deref(a.Persona); role {
	case "lead", "merge-wave", "fix-failed-checks":
		return role
	}
	return ""
}

func (d *Daemon) chargeIssues(node wire.LineageNode) []wire.LineageNode {
	if node.Kind == lineage.KindIssue {
		return []wire.LineageNode{node}
	}
	var issues []wire.LineageNode
	if node.Kind == lineage.KindPR {
		for _, l := range d.lineage().Links(node).Links {
			if l.From == node && l.To.Kind == lineage.KindIssue && (l.Rel == lineage.RelFixes || l.Rel == lineage.RelCloses) {
				issues = append(issues, l.To)
			}
		}
	}
	slices.SortFunc(issues, func(a, b wire.LineageNode) int { return strings.Compare(a.Ref, b.Ref) })
	return slices.Compact(issues)
}

func (d *Daemon) chargeInitiative(issue wire.LineageNode) (epic, feature *string) {
	d.resolveSoon(issue)
	d.resolveMu.Lock()
	entry := d.resolveCache[issue]
	d.resolveMu.Unlock()
	parent := entry.parent
	for _, l := range d.lineage().Links(issue).Links {
		if l.From == issue && l.EndedAt == nil && l.Rel == lineage.RelPartOf && l.To.Kind == lineage.KindIssue {
			parent = &l.To
			break
		}
	}
	if lineage.LevelOf(entry.resolved.Labels) == "epic" {
		parent = &issue
	}
	name := lineage.LabelValue(entry.resolved.Labels, "feature:")
	if parent != nil {
		epic = &parent.Ref
		if *parent != issue {
			d.resolveSoon(*parent)
			d.resolveMu.Lock()
			p := d.resolveCache[*parent]
			d.resolveMu.Unlock()
			if parentFeature := lineage.LabelValue(p.resolved.Labels, "feature:"); parentFeature != "" {
				name = parentFeature
			}
		}
	}
	if name != "" {
		feature = &name
	}
	return epic, feature
}

func (d *Daemon) localSpend(r wire.SpendRequest, now time.Time) (wire.SpendBreakdown, error) {
	first, hours, ok := spendreport.Span(r.Range, now)
	if !ok {
		return wire.SpendBreakdown{}, Invalid("usage/spend: unknown range.")
	}
	d.lineageSettle(2 * time.Second)
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	f := d.reportLocked()
	periods, last := f.Days, now.UTC().Format(time.DateOnly)
	if hours {
		periods, last = f.Hours, utcHour(now)
	}
	b := spendreport.New()
	var buf bytes.Buffer
	var export *csv.Writer
	if r.ExportCSV != nil && *r.ExportCSV {
		export = csv.NewWriter(&buf)
		_ = export.Write([]string{"Period (UTC)", "Runtime", "Project", "Feature", "Epic", "Allocation", "Adjustment", "Currency", "Cost"})
	}
	for _, at := range slices.Sorted(maps.Keys(periods)) {
		if at < first || at > last {
			continue
		}
		list := rows(periods[at])
		for i := range list {
			row := &list[i]
			b.Add(row.Runtime, "", row.Charge, row.Cost)
			if export != nil && row.Charge != nil {
				c := row.Charge
				for _, currency := range slices.Sorted(maps.Keys(row.Cost)) {
					_ = export.Write([]string{at, row.Runtime, c.Project, deref(c.Feature), deref(c.Epic),
						string(c.Method), strconv.FormatBool((c.Adjustment != nil && *c.Adjustment)), currency,
						strconv.FormatFloat(row.Cost[currency], 'f', -1, 64)})
				}
			}
		}
	}
	result := b.Totals()
	if export != nil {
		export.Flush()
		result.Csv = new(buf.String())
	}
	return result, nil
}

func (d *Daemon) initiativeCost(of wire.LineageNode) wire.LineageCostRollup {
	byNode := map[wire.LineageNode]wire.LineageCostNode{}
	graph := d.lineage()
	if of.Kind == lineage.KindEpic {
		of.Ref = graph.Canon(wire.LineageNode{Kind: lineage.KindIssue, Ref: of.Ref}).Ref
	}
	d.reportMu.Lock()
	oldest := reportDayCutoff(time.Now())
	for day, rows := range d.reportLocked().Days {
		if day < oldest {
			continue
		}
		at, _ := time.Parse(time.DateOnly, day)
		for _, row := range rows { //nolint:gocritic // Read charge and cost from a single map lookup.
			c := row.Charge
			if c == nil || c.Node == nil {
				continue
			}
			match := deref(c.Feature) == of.Ref
			if of.Kind == lineage.KindEpic {
				match = c.Epic != nil && graph.Canon(wire.LineageNode{Kind: lineage.KindIssue, Ref: *c.Epic}).Ref == of.Ref
			}
			if !match {
				continue
			}
			id := graph.Canon(*c.Node)
			n := byNode[id]
			n.Node = id
			n.LastAt = max(n.LastAt, wire.DateOf(at))
			lineage.AddCost(&n.Banked, wire.LineageCost{Cost: row.Cost})
			byNode[id] = n
		}
	}
	d.reportMu.Unlock()
	d.workMu.Lock()
	defer d.workMu.Unlock()
	d.refreshCostLinksLocked()
	f := d.costLedgerLocked()
	nodes := make([]wire.LineageCostNode, 0, len(byNode))
	for id, n := range byNode { //nolint:gocritic // rangeValCopy: the body changes its own copy
		if kept, ok := f.Nodes[costKey(id)]; ok {
			kept.Banked = n.Banked
			n = kept
		}
		nodes = append(nodes, n)
	}
	return lineage.InitiativeRollup(nodes, of)
}
