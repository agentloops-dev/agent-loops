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
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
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

// A machine's compute hour is exported beside the AI spend of the same hour, as its own
// work and idle lines, and adds nothing to the AI line (#8671).
func TestReadAPIChargesGiveComputeBesideAIOnce(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("DEVBOX")
	_, admin := p.client("Owner's window")
	ctx := t.Context()
	var project wire.Project
	must(t, json.Unmarshal(call(t, admin, "", "projects/set", wire.ProjectSet{Name: "Example"}), &project))
	var token wire.ReadTokenMade
	must(t, json.Unmarshal(call(t, admin, "", "readApi/make", wire.ReadTokenMake{Name: "OpenCost"}), &token))

	now := time.Now().UTC()
	hour := now.Truncate(time.Hour).Add(-time.Hour)
	at := hour.Format(usageHourLayout)
	priced := []providers.PricedMachine{{Provider: "do", Workspace: "123", Host: box.member.Host, Price: dropletPrice}}
	must(t, p.s.meterCompute(ctx, at, priced, now))
	feature, epic := "feature:cost", "github:issue:example/repo#12"
	work := wire.UsageRollupRow{Folder: "agents", Runtime: "claude", Cost: map[string]float64{"USD": 2}, Turns: 1, WorkingSeconds: 1800,
		Charge: &wire.ChargeWork{Project: project.ID, Feature: &feature, Epic: &epic, Method: wire.ChargeMethodDirect}}
	params, _ := json.Marshal(wire.UsageRollup{Hours: []wire.UsageRollupPeriod{{At: at, Rows: []wire.UsageRollupRow{work}}}})
	if _, err := p.s.methods.HostSaid(box.member.Host, "usage/rollup", params); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.splitComputeHour(ctx, at, now); err != nil {
		t.Fatal(err)
	}

	q := url.Values{"report": {"charges"}, "resolution": {"hour"}, "currency": {"USD"},
		"start": {hour.Format(time.RFC3339)}, "end": {hour.Add(time.Hour).Format(time.RFC3339)}}
	code, body := readReports(t, p, token.Value, "?"+q.Encode())
	var report chargetransfer.Report
	if code != http.StatusOK || json.Unmarshal([]byte(body), &report) != nil || len(report.Charges) != 3 {
		t.Fatalf("%d %s", code, body)
	}
	total := 0.0
	for _, line := range report.Charges {
		total += line.EffectiveCost
		switch line.Kind + "/" + line.Basis {
		case "ai/reported":
			if line.EffectiveCost != 2 {
				t.Errorf("the AI line counts compute: %+v", line)
			}
		case "compute/list-price":
			if !near(line.EffectiveCost, 0.018) || line.BilledCost != 0 || line.Service != "compute" ||
				line.Tags["x_Project"] != project.ID || line.Tags["x_Feature"] != feature || line.Tags["x_Epic"] != epic ||
				line.Tags["AllocatedMethodId"] != string(wire.ChargeMethodDirect) {
				t.Errorf("compute work %+v", line)
			}
		case "compute/idle":
			if !near(line.EffectiveCost, 0.018) || line.Tags["x_Project"] != project.ID || line.Tags["x_Epic"] != "" ||
				line.Tags["AllocatedMethodId"] != string(wire.ChargeMethodIdle) {
				t.Errorf("compute idle %+v", line)
			}
		default:
			t.Errorf("unexpected charge: %+v", line)
		}
	}
	if !near(total, 2.036) {
		t.Errorf("total %v, want 2.036", total)
	}
}
