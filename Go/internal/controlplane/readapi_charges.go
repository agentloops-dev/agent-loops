package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/chargetransfer"
	"github.com/agentloops-dev/agent-loops/Go/internal/spendreport"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// serveCharges exports the same spend as Reports in a half-open UTC window: AI, seats
// and machine compute.
// OpenCost keeps separate repositories for day and hour windows.
func (rt *readTokens) serveCharges(w http.ResponseWriter, r *http.Request, scope *wire.ReportScope, user string, now time.Time) {
	q := r.URL.Query()
	start, startErr := time.Parse(time.RFC3339, q.Get("start"))
	end, endErr := time.Parse(time.RFC3339, q.Get("end"))
	prefix, layout, step := usageDaysPrefix, usageDayLayout, 24*time.Hour
	cutoff := usageDayCutoff(now)
	switch q.Get("resolution") {
	case "day":
	case "hour":
		prefix, layout, step = usageHoursPrefix, usageHourLayout, time.Hour
		cutoff = now.Add(-usageHoursKept).UTC().Format(layout)
	default:
		plain(w, http.StatusBadRequest, "resolution is hour or day\n")
		return
	}
	if startErr != nil || endErr != nil || !start.Before(end) || end.Sub(start) > 400*24*time.Hour ||
		!start.Equal(start.Truncate(step)) || !end.Equal(end.Truncate(step)) {
		plain(w, http.StatusBadRequest, "Use aligned RFC3339 start and end times, at most 400 days apart.\n")
		return
	}
	if f := q.Get("format"); f != "" && f != "json" {
		plain(w, http.StatusBadRequest, "report=charges is JSON only\n")
		return
	}
	currency := q.Get("currency")
	if !chargetransfer.ValidCurrency(currency) {
		plain(w, http.StatusBadRequest, "Say one billing currency, for example USD.\n")
		return
	}

	ctx := r.Context()
	s := rt.s
	scope, keep, err := s.reportScope(ctx, scope, user, s.isAdmin(user))
	if err != nil {
		plain(w, http.StatusBadRequest, "The report scope is unavailable.\n")
		return
	}
	first := max(start.UTC().Format(layout), cutoff)
	through := end.UTC().Add(-time.Nanosecond)
	if now.Before(through) {
		through = now.UTC()
	}
	out := chargetransfer.Report{Currency: currency, Charges: []chargetransfer.Charge{}}
	if first <= through.Format(layout) {
		out.Charges, err = s.charges(ctx, scope, keep, prefix, layout, first, through, step, currency)
		if err != nil {
			plain(w, http.StatusServiceUnavailable, "The charge report could not be read.\n")
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Service) charges(ctx context.Context, scope *wire.ReportScope, keep func(string) bool, prefix, layout, first string,
	through time.Time, step time.Duration, currency string) ([]chargetransfer.Charge, error) {
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return nil, err
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.reportBetween(ctx, prefix, first, through.Truncate(step).Add(step).Format(layout), keep)
	if err != nil {
		return nil, err
	}
	rows, err = s.withSeats(ctx, rows, prefix, first, keep, policy.SeatsUSD, through)
	if err != nil {
		return nil, err
	}
	resolve := spendreport.NewResolver(centres.Rules)
	out := []chargetransfer.Charge{}
	projectRowsList := projectRows(rows, scope)
	for i := range projectRowsList {
		row := &projectRowsList[i]
		start, err := time.Parse(layout, row.At)
		if err != nil {
			continue
		}
		out = appendRowCharges(out, *row, start, step, rowCentre(resolve, *row), currency)
	}
	return out, nil
}

func appendRowCharges(out []chargetransfer.Charge, row wire.ReportRow, start time.Time, step time.Duration, centre, currency string) []chargetransfer.Charge {
	line := chargetransfer.Charge{
		PeriodStart: start, PeriodEnd: start.Add(step), Service: row.Runtime,
		Tags: map[string]string{"x_Project": chargeTag(row.Project), "x_Epic": "", "x_Feature": "", "x_CostCentre": centre},
	}
	if work := row.Charge; work != nil {
		line.Account, line.Model = chargeTag(work.Account), chargeTag(work.Model)
		line.Tags["x_Project"], line.Tags["x_Epic"], line.Tags["x_Feature"] = work.Project, chargeTag(work.Epic), chargeTag(work.Feature)
		line.Tags["AllocatedMethodId"] = string(work.Method)
	}
	// A machine's compute hour (#5525, #8671) is its own row, never an agent's turn, so
	// its line stands beside the AI and seat lines of the same hour and adds nothing to them.
	if isCompute(row.Charge) {
		if cost := row.Cost[currency]; cost > 0 {
			line.Kind, line.Category, line.Basis, line.Service = "compute", "Usage", "list-price", "compute"
			if row.Charge.Method == wire.ChargeMethodIdle {
				line.Basis = "idle"
			}
			line.ListCost, line.EffectiveCost = cost, cost
			out = append(out, line)
		}
		return out
	}
	seat, estimate := row.SeatCost[currency], row.EstimatedCost[currency]
	if reported := row.Cost[currency] - seat - estimate; reported > 0 {
		line.Kind, line.Category, line.Basis = "ai", "Usage", "reported"
		line.BilledCost, line.EffectiveCost = reported, reported
		out = append(out, line)
	}
	if estimate > 0 {
		line.Kind, line.Category, line.Basis = "ai", "Usage", "estimated"
		line.BilledCost, line.ListCost, line.EffectiveCost = 0, estimate, estimate
		out = append(out, line)
	}
	if seat > 0 {
		line.Kind, line.Category, line.Basis = "seat", "Purchase", "seat-spread"
		if row.Charge != nil && row.Charge.Method == wire.ChargeMethodIdle {
			line.Basis = "idle"
		}
		line.BilledCost, line.ListCost, line.EffectiveCost = seat, 0, seat
		out = append(out, line)
	}
	return out
}

func chargeTag(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
