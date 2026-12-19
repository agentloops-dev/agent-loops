package agentsd

import (
	"context"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A start from Work already supplies an exact ref. A pasted issue link can
// supply the same ref without asking the forge before the session starts.
func (d *Daemon) promptChargeRefs(prompt string, labels []string) []wire.SessionRefInput {
	for _, label := range labels {
		if refLabel(label) || strings.HasPrefix(label, "feature:") {
			return nil
		}
	}
	for _, raw := range urlSaid.FindAllString(prompt, filedIssuesMax) {
		raw = strings.TrimRight(raw, ".,;:!?")
		node, _, ok := d.nodeOfURLHere(raw)
		if !ok || node.Kind != lineage.KindIssue {
			continue
		}
		for _, ref := range forgeWorkRefs(&wire.ForgeItem{Node: node, URL: &raw}) {
			if ref, err := normalizedRef(ref); err == nil {
				return []wire.SessionRefInput{ref}
			}
		}
	}
	return nil
}

func (d *Daemon) chargeSession(ctx context.Context, c *Client, req wire.ChargeSessionRequest) (wire.Agent, error) {
	if actor := c.actor(); actor != nil {
		if owner := d.user(); owner == nil || owner.User != actor.User {
			return wire.Agent{}, Invalid("You can charge only your own sessions.")
		}
	}
	a := d.Store.Agent(req.AgentID)
	if a == nil {
		return wire.Agent{}, noSuchAgent()
	}
	if current := a.ChargeAssignment; current != nil && current.Target == req.Target {
		d.correctSessionCharge(a)
		return *a, nil
	}
	assignment, err := d.chargeAssignment(ctx, a, req.Target)
	if err != nil {
		return wire.Agent{}, err
	}
	d.lineageSettle(2 * time.Second)
	got, err := d.editAgentRecord(a.ID, false, false, func(a *wire.Agent) (bool, error) {
		if !d.canCharge(a) {
			return false, Invalid("This session already has work to charge to.")
		}
		a.ChargeAssignment = &assignment
		return true, nil
	})
	if err != nil {
		return wire.Agent{}, err
	}
	d.correctSessionCharge(got)
	d.goJob("send charge adjustment", d.sendReport)
	return *got, nil
}

func (d *Daemon) canCharge(a *wire.Agent) bool {
	if a.Purpose != nil || a.State == wire.AgentStateArchived || a.ChargeAssignment != nil || chargeWorkflow(a) != "" || chargeFeature(a) != nil {
		return false
	}
	for _, node := range d.workOf(a.ID) {
		if len(d.chargeIssues(node)) > 0 {
			return false
		}
	}
	for i := range a.WorksOn {
		node := refNode(&a.WorksOn[i].Ref)
		if len(d.chargeIssues(node)) > 0 {
			return false
		}
	}
	return true
}

func (d *Daemon) chargeAssignment(ctx context.Context, a *wire.Agent, node wire.LineageNode) (wire.ChargeAssignment, error) {
	assignment := wire.ChargeAssignment{Target: node, At: wire.DateOf(nowFunc())}
	if !chargeTargetValid(node) {
		return assignment, Invalid("Choose an issue, epic or feature.")
	}
	switch node.Kind {
	case lineage.KindIssue:
		item, err := d.forgeItem(ctx, lineage.KindIssue, wire.ForgeItemRequest{Node: node})
		if err != nil {
			return assignment, err
		}
		if item.Item.State != "open" {
			return assignment, Invalid("Choose an open issue or epic.")
		}
		assignment.Epic, assignment.Feature = d.chargeInitiative(node)
	case lineage.KindFeature:
		list, err := d.forgeList(ctx, false, &wire.ForgeListRequest{
			Folder: new(folderPath(a)), State: new("open"), Feature: &node.Ref, Limit: new(int64(1)),
		})
		if err != nil {
			return assignment, err
		}
		if len(list.Items) == 0 {
			return assignment, Invalid("Choose a feature with open work in this folder.")
		}
		assignment.Feature = &node.Ref
	default:
		return assignment, Invalid("Choose an issue, epic or feature.")
	}
	return assignment, nil
}

func chargeFeature(a *wire.Agent) *string {
	if a != nil {
		for _, label := range a.Labels {
			if feature, ok := strings.CutPrefix(label.Value, "feature:"); ok && feature != "" {
				return &feature
			}
		}
	}
	return nil
}

func assignedCharge(base wire.ChargeWork, a *wire.ChargeAssignment) wire.ChargeWork { //nolint:gocritic // hugeParam: the body changes its own copy
	base.Method = wire.ChargeMethodDirect
	base.Node, base.Epic, base.Feature = &a.Target, a.Epic, a.Feature
	return base
}

// An assignment made from the first through the fourth UTC day can still correct
// the previous month. Its original periods keep the correction in their own reports.
func openChargeStart(at time.Time) string {
	at = at.UTC()
	first := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	if at.Day() < 5 {
		first = first.AddDate(0, -1, 0)
	}
	return first.Format(time.DateOnly)
}

func (d *Daemon) correctSessionCharge(a *wire.Agent) {
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	if d.correctSessionChargeLocked(a) {
		d.saveReportLocked(nowFunc())
	}
}

func (d *Daemon) correctSessionChargeLocked(a *wire.Agent) bool {
	f := d.reportLocked()
	first := openChargeStart(a.ChargeAssignment.At.Time())
	session := d.sessionNode(a.ID)
	hours := correctChargePeriods(f, f.Hours, f.Unsent, first, session, a.ChargeAssignment, reportRows, reportRowsMost)
	days := correctChargePeriods(f, f.Days, f.UnsentDays, first, session, a.ChargeAssignment, reportDayRows, reportDayRows)
	return hours || days
}

func correctChargePeriods(f *reportFile, periods map[string]map[string]wire.UsageRollupRow, unsent map[string]int64,
	first string, session wire.LineageNode, a *wire.ChargeAssignment, regular, most int) bool {
	changed := false
	last := utcHour(a.At.Time())
	for period, rows := range periods {
		if period < first || period > last {
			continue
		}
		for _, row := range rows { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
			c := row.Charge
			if c == nil || c.Method != wire.ChargeMethodUnassigned || c.Node == nil || *c.Node != session || c.Adjustment != nil {
				continue
			}
			if !addChargeCorrection(rows, &row, a, regular, most) {
				continue
			}
			f.Seq++
			unsent[period] = f.Seq
			changed = true
		}
	}
	return changed
}

// Check room for both rows before adding either. This keeps the period total
// intact and leaves the original row in place.
func addChargeCorrection(rows map[string]wire.UsageRollupRow, row *wire.UsageRollupRow,
	a *wire.ChargeAssignment, regular, most int) bool {
	debit := *row.Charge
	debit.Adjustment = new(true)
	credit := assignedCharge(debit, a)
	workflow, route := deref(row.Workflow), deref(row.Route)
	project := deref(row.Project)
	debitKey := projectReportKey(chargeReportKey(row.Folder, row.Runtime, workflow, route, &debit), project)
	creditKey := projectReportKey(chargeReportKey(row.Folder, row.Runtime, workflow, route, &credit), project)
	missing := 0
	for _, key := range []string{debitKey, creditKey} {
		if len(key) > reportKeyBytes {
			return false
		}
		if _, ok := rows[key]; !ok {
			missing++
		}
	}
	if missing > 0 && len(rows)+missing >= regular {
		return false
	}
	previous := rows[debitKey]
	cost := remainingCharge(row.Cost, previous.Cost, -1)
	if len(cost) == 0 {
		return false
	}
	addReportPeriodRow(rows, row.Folder, row.Runtime, workflow, route, &wire.UsageRollupRow{
		Charge: &debit, Cost: cost, EstimatedCost: remainingCharge(row.EstimatedCost, previous.EstimatedCost, -1),
		Project: row.Project,
	}, regular, most)
	addReportPeriodRow(rows, row.Folder, row.Runtime, workflow, route, &wire.UsageRollupRow{
		Charge: &credit, Cost: remainingCharge(row.Cost, previous.Cost, 1),
		EstimatedCost: remainingCharge(row.EstimatedCost, previous.EstimatedCost, 1),
		Project:       row.Project,
	}, regular, most)
	return true
}

func remainingCharge(original, correction map[string]float64, sign float64) map[string]float64 {
	out := map[string]float64{}
	for currency, amount := range original {
		if delta := sign * (amount + correction[currency]); delta != 0 {
			out[currency] = delta
		}
	}
	return out
}

func chargeTargetValid(node wire.LineageNode) bool {
	return len(node.Ref) <= maxSessionRefBytes && strings.TrimSpace(node.Ref) == node.Ref && node.Ref != ""
}
