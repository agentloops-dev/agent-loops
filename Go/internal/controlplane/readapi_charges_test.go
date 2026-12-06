package controlplane

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/chargetransfer"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestReadAPIChargesKeepAllocationAndSplitSeatCost(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	owner := p.host("OWNERS-MAC")
	_, admin := p.client("Owner's window")
	var project wire.Project
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Example"}), &project))
	var token wire.ReadTokenMade
	must(t, json.Unmarshal(call(t, admin, "", "readApi/make", wire.ReadTokenMake{Name: "OpenCost"}), &token))

	day := time.Now().UTC().Truncate(24 * time.Hour)
	feature, epic := "feature:cost", "github:issue:example/repo#12"
	call(t, admin, "", "reports/setCostCentres", wire.CostCentres{
		Centres: []wire.CostCentre{{ID: "platform", Name: "Platform"}, {ID: "finance", Name: "Finance"}},
		Rules: []wire.CostCentreRule{
			{From: day.Format(time.DateOnly), Match: wire.CostCentreMatchProject, Value: project.ID, Centre: "platform"},
			{From: day.Format(time.DateOnly), Match: wire.CostCentreMatchFeature, Value: feature, Centre: "finance"},
		},
	})
	// A monthly seat price that spreads to $1 per day, including February.
	days := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	call(t, admin, "", "reports/setPolicy", wire.ReportPolicy{SeatsUSD: map[string]float64{"claude": float64(days)}})
	sendUsage(t, p, owner.member.Host, wire.UsageRollupRow{
		Folder: "example", Runtime: "claude", Turns: 1, InputTokens: 100,
		Cost: map[string]float64{"USD": 4, "EUR": 2}, EstimatedCost: map[string]float64{"USD": 1},
		Charge: &wire.ChargeWork{Project: project.ID, Feature: &feature, Epic: &epic, Method: wire.ChargeMethodDirect},
	})

	q := url.Values{"report": {"charges"}, "resolution": {"day"}, "currency": {"USD"},
		"start": {day.Format(time.RFC3339)}, "end": {day.AddDate(0, 0, 1).Format(time.RFC3339)}}
	code, body := readReports(t, p, token.Value, "?"+q.Encode())
	var report chargetransfer.Report
	if code != http.StatusOK || json.Unmarshal([]byte(body), &report) != nil || len(report.Charges) != 3 || report.Currency != "USD" {
		t.Fatalf("%d %s", code, body)
	}
	expected := map[string]float64{"reported": 3, "estimated": 1, "seat-spread": 1}
	for _, line := range report.Charges {
		amount := expected[line.Basis]
		delete(expected, line.Basis)
		if amount == 0 || math.Abs(line.EffectiveCost-amount) > 1e-12 || !line.PeriodStart.Equal(day) ||
			!line.PeriodEnd.Equal(day.Add(24*time.Hour)) ||
			line.Tags["x_Project"] != project.ID || line.Tags["x_Feature"] != feature ||
			line.Tags["x_Epic"] != epic || line.Tags["x_CostCentre"] != "finance" {
			t.Fatalf("unexpected charge: %+v", line)
		}
	}
	// A historical request ends before today's AI and seat costs.
	q.Set("start", day.AddDate(0, 0, -1).Format(time.RFC3339))
	q.Set("end", day.Format(time.RFC3339))
	code, body = readReports(t, p, token.Value, "?"+q.Encode())
	if code != http.StatusOK || json.Unmarshal([]byte(body), &report) != nil {
		t.Fatalf("%d %s", code, body)
	}
	for _, line := range report.Charges {
		if line.Kind != "seat" || line.Basis != "idle" || !line.PeriodEnd.Equal(day) {
			t.Fatalf("unexpected historical charge: %+v", line)
		}
	}
	call(t, admin, "", "readApi/revoke", wire.ReadTokenRevoke{ID: token.Token.ID})
	if code, _ := readReports(t, p, token.Value, "?"+q.Encode()); code != http.StatusUnauthorized {
		t.Fatalf("revoked token got HTTP %d", code)
	}
}
