package controlplane

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/boundmap"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Seat prices (#5524): a runtime that reports no price (Cursor, Antigravity, Grok), or a flat
// plan, has a seat price a month that an admin types in Console ▸ Report Policy
// (ReportPolicy.seatsUSD). Reports spread it at read time, as the data model says (#5519):
//
//   - A person has a seat of a runtime in a UTC month when they used it that month: the
//     control plane does not know who holds a seat they never used.
//   - Each hour or day of the range in such a month bears its part of the month's price
//     (a day 1/days-in-month, an hour 1/24 of that), up to now.
//   - In a period, the part goes over the person's rows of the runtime by limitTokens (turns
//     when none has tokens); with no row, onto an idle row: the runtime, the machine the
//     person last used it on that month, and no folder.
//
// The part is added to the row's cost and to its seatCost, which Spend marks Seat spread, and
// the row's turns count as priced. It is final when the month ends. Nothing is stored: a price changed shows on every past day.

// mostSeats bounds the seat prices of a policy: one a runtime.
const mostSeats = 32

// seatUser is a person's use of a seated runtime in a month: the machine they last used it on.
type seatUser struct {
	at       string
	host     wire.MachineRef
	hostName string
}

// seatKey is a person, runtime and UTC month ("2026-12").
type seatKey struct{ person, runtime, month string }

// withSeats is rows with the seat prices spread over them, for a range from the period first
// on (an hour or a day, as prefix says), of the people keep says.
func (s *Service) withSeats(ctx context.Context, rows []wire.ReportRow, prefix, first string, keep func(string) bool,
	seats map[string]float64, now time.Time) ([]wire.ReportRow, error) {
	if len(seats) == 0 {
		return rows, nil
	}
	// Who used a seated runtime in each month the range touches, from the months' days.
	utc := now.UTC()
	nextMonth := time.Date(utc.Year(), utc.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	used, err := s.reportBetween(ctx, usageDaysPrefix, first[:7]+"-01", nextMonth.Format(usageDayLayout), keep)
	if err != nil {
		return nil, err
	}
	return spreadSeats(rows, used, prefix == usageHoursPrefix, first, seats, now), nil
}

// spreadSeats is withSeats on rows read: used is the days of every month from first's on.
func spreadSeats(rows, used []wire.ReportRow, hourly bool, first string, seats map[string]float64, now time.Time) []wire.ReportRow {
	users, names := seatUsers(seats, used, rows)
	if len(users) == 0 {
		return rows
	}
	// The rows of each period, person and runtime.
	type cell struct{ at, person, runtime string }
	byCell := map[cell][]int{}
	for i := range rows {
		r := &rows[i]
		if seats[r.Runtime] > 0 && r.Person != "" {
			c := cell{r.At, r.Person, r.Runtime}
			byCell[c] = append(byCell[c], i)
		}
	}
	keys := sortedSeatKeys(users)
	var idle []wire.ReportRow
	for _, at := range seatPeriods(hourly, first, now) {
		for _, k := range keys {
			if k.month != at[:7] {
				continue
			}
			part := seats[k.runtime] / periodsInMonth(at, hourly)
			if idx := byCell[cell{at, k.person, k.runtime}]; len(idx) > 0 {
				spreadOver(rows, idx, part)
				continue
			}
			u := users[k]
			idle = append(idle, wire.ReportRow{At: at, Person: k.person, PersonName: names[k.person], Host: u.host, HostName: u.hostName,
				Runtime: k.runtime, Cost: map[string]float64{"USD": part}, SeatCost: map[string]float64{"USD": part},
				Charge: &wire.ChargeWork{Method: wire.ChargeMethodIdle}})
		}
	}
	if len(idle) > 0 {
		rows = append(rows, idle...)
		sortReportRows(rows)
	}
	return rows
}

// seatUsers is who used a seated runtime in each month, with the machine they last used it
// on, and each person's name.
func seatUsers(seats map[string]float64, lists ...[]wire.ReportRow) (map[seatKey]seatUser, map[string]string) {
	users := map[seatKey]seatUser{}
	names := map[string]string{}
	for _, list := range lists {
		for i := range list {
			r := &list[i]
			if r.Person == "" || len(r.At) < 7 || seats[r.Runtime] <= 0 || (r.Turns == 0 && r.InputTokens+r.OutputTokens == 0) {
				continue
			}
			names[r.Person] = r.PersonName
			k := seatKey{r.Person, r.Runtime, r.At[:7]}
			if u, ok := users[k]; !ok || r.At >= u.at {
				users[k] = seatUser{at: r.At, host: r.Host, hostName: r.HostName}
			}
		}
	}
	return users, names
}

// sortedSeatKeys is the keys by month, person and runtime, so idle rows come in one order.
func sortedSeatKeys(users map[seatKey]seatUser) []seatKey {
	keys := make([]seatKey, 0, len(users))
	for k := range users {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.month != b.month {
			return a.month < b.month
		}
		if a.person != b.person {
			return a.person < b.person
		}
		return a.runtime < b.runtime
	})
	return keys
}

// spreadOver adds part to the rows at idx, by their limit tokens, else their tokens, else
// their turns, else evenly.
func spreadOver(rows []wire.ReportRow, idx []int, part float64) {
	weights := make([]float64, len(idx))
	total := 0.0
	for _, by := range []func(wire.ReportRow) float64{
		func(r wire.ReportRow) float64 {
			if r.LimitTokens != nil {
				return float64(*r.LimitTokens)
			}
			return 0
		},
		func(r wire.ReportRow) float64 { return float64(r.InputTokens + r.OutputTokens) },
		func(r wire.ReportRow) float64 { return float64(r.Turns) },
		func(wire.ReportRow) float64 { return 1 },
	} {
		total = 0
		for n, i := range idx {
			weights[n] = math.Max(0, by(rows[i]))
			total += weights[n]
		}
		if total > 0 {
			break
		}
	}
	for n, i := range idx {
		add := part * weights[n] / total
		cost := make(map[string]float64, len(rows[i].Cost)+1)
		for c, v := range rows[i].Cost {
			cost[c] = v
		}
		boundmap.AddMoney(cost, "USD", add)
		seat := map[string]float64{}
		for c, v := range rows[i].SeatCost {
			seat[c] = v
		}
		boundmap.AddMoney(seat, "USD", add)
		rows[i].Cost, rows[i].SeatCost = cost, seat
		// The seat is the runtime's price: its turns are priced now, so not "At least".
		rows[i].UnpricedTurns = 0
	}
}

// seatPeriods is every UTC hour or day from first to now.
func seatPeriods(hourly bool, first string, now time.Time) []string {
	layout, step := usageDayLayout, 24*time.Hour
	if hourly {
		layout, step = usageHourLayout, time.Hour
	}
	t, err := time.Parse(layout, first)
	if err != nil {
		return nil
	}
	last := now.UTC().Format(layout)
	var out []string
	for at := t.Format(layout); at <= last; at = t.Format(layout) {
		out = append(out, at)
		t = t.Add(step)
	}
	return out
}

// periodsInMonth is how many periods like at its UTC month has: its days, or its hours.
func periodsInMonth(at string, hourly bool) float64 {
	t, err := time.Parse("2006-01", at[:7])
	if err != nil {
		return math.Inf(1)
	}
	days := float64(t.AddDate(0, 1, -1).Day())
	if hourly {
		return days * 24
	}
	return days
}

// cleanSeats is an admin's seat prices, checked: a runtime id once, a price from $0 to the
// most a budget may be, a zero dropped.
func cleanSeats(in map[string]float64) (map[string]float64, error) {
	if len(in) > mostSeats {
		return nil, fail(invalidParams, "At most %d seat prices.", mostSeats)
	}
	var out map[string]float64
	for runtime, usd := range in {
		runtime = strings.TrimSpace(runtime)
		if runtime == "" || len(runtime) > 64 {
			return nil, fail(invalidParams, "A seat price names its runtime.")
		}
		if math.IsNaN(usd) || usd < 0 || usd > mostBudgetUSD {
			return nil, fail(invalidParams, "A seat price is from $0 to $%d a month.", mostBudgetUSD)
		}
		if usd > 0 {
			if out == nil {
				out = map[string]float64{}
			}
			out[runtime] = usd
		}
	}
	return out, nil
}
