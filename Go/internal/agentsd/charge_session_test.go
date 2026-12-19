package agentsd

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestChargeCorrectionKeepsOriginalAndOnlyMovesOpenPeriods(t *testing.T) {
	at := time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)
	session := lineage.SessionNode("team/repo", "abc")
	charge := wire.ChargeWork{Project: "project", Method: wire.ChargeMethodUnassigned, Node: &session}
	assigned := wire.ChargeAssignment{Target: wire.LineageNode{Kind: lineage.KindFeature, Ref: "cost"}, At: wire.DateOf(at), Feature: new("cost")}
	periods := map[string]map[string]wire.UsageRollupRow{}
	for _, period := range []string{"2026-10-31", "2026-11-30", "2026-12-04"} {
		rows := map[string]wire.UsageRollupRow{}
		addReportPeriodRow(rows, "/folder", "codex", "", "", &wire.UsageRollupRow{
			Charge: &charge, Cost: map[string]float64{"USD": 3, "EUR": 2}, EstimatedCost: map[string]float64{"USD": 1},
		}, reportDayRows, reportDayRows)
		periods[period] = rows
	}
	file := &reportFile{}
	unsent := map[string]int64{}
	move := func() bool {
		return correctChargePeriods(file, periods, unsent, openChargeStart(at), session, &assigned, reportDayRows, reportDayRows)
	}
	if !move() || move() {
		t.Fatal("the correction must run once")
	}
	if len(periods["2026-10-31"]) != 1 || len(unsent) != 2 || openChargeStart(at.AddDate(0, 0, 1)) != "2026-12-01" {
		t.Fatalf("closed period moved: %v", unsent)
	}
	for _, period := range []string{"2026-11-30", "2026-12-04"} {
		var original, unassigned, direct float64
		for _, row := range periods[period] {
			if row.Charge.Adjustment == nil {
				original += row.Cost["USD"]
			}
			if row.Charge.Method == wire.ChargeMethodUnassigned {
				unassigned += row.Cost["USD"]
			} else {
				direct += row.Cost["USD"]
			}
		}
		if original != 3 || unassigned != 0 || direct != 3 {
			t.Fatalf("%s: original %v, unassigned %v, direct %v", period, original, unassigned, direct)
		}
	}
}
