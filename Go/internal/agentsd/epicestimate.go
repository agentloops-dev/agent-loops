package agentsd

import (
	"context"
	"math"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const epicEstimateChanged = "lineage.epic_estimate_changed"

func (d *Daemon) setEpicEstimate(ctx context.Context, c *Client, r wire.LineageSetEpicEstimateRequest) (wire.LineageEstimateKept, error) {
	seconds := r.Hours * 3600
	if r.Dollars <= 0 || math.IsNaN(r.Dollars) || math.IsInf(r.Dollars, 0) ||
		seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return wire.LineageEstimateKept{}, Invalid("Give a positive amount in US dollars and zero or more hours.")
	}
	plan, err := d.forgePlan(ctx, wire.ForgePlanRequest{Node: r.Node})
	if err != nil {
		return wire.LineageEstimateKept{}, err
	}
	if plan.Item.State != "open" || (len(plan.Children) == 0 && lineage.LevelOf(forgeLabelNames(plan.Item.Labels)) != "epic") {
		return wire.LineageEstimateKept{}, Invalid("Give an open epic.")
	}

	at := nowFunc()
	setBy := cutJSON(clientSetBy(c), 200)
	kept := wire.LineageEstimateKept{
		At: wire.DateOf(at), SetBy: &setBy, Cost: map[string]float64{"USD": r.Dollars}, WorkingSeconds: &seconds,
	}
	d.workMu.Lock()
	epic := d.lineage().Canon(plan.Item.Node)
	_, exists := d.costLedgerLocked().Nodes[costKey(epic)]
	d.noteCostLocked(epic, at, func(n *wire.LineageCostNode) {
		n.Level = new("epic")
		n.Estimate = &kept
		if !exists {
			// Setting an estimate does not start work.
			n.FirstAt = nil
		}
	})
	d.costChangedLocked()
	d.workMu.Unlock()

	d.raiseAs(&wire.EventDraft{
		Name: epicEstimateChanged, At: kept.At, Scope: macScope(),
		Details: map[string]string{"ref": epic.Ref}, Sentence: "Set the estimate for " + issueWords(epic.Ref) + ".",
	}, c.actor())
	return kept, nil
}
