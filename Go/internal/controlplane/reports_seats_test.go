package controlplane

import (
	"math"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func seatRow(at, person, runtime, folder string, limit int64) wire.ReportRow {
	return wire.ReportRow{At: at, Person: person, PersonName: person + " name", Host: "M1", HostName: "mac", Folder: folder,
		Runtime: runtime, Cost: map[string]float64{}, Turns: 1, InputTokens: limit, LimitTokens: &limit}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// A seat's day goes over the person's rows by their limit tokens; a day with no use is idle;
// a runtime with no seat price and another person's runtime are left alone (#5524).
func TestSpreadSeatsByDay(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC) // November: 30 days
	rows := []wire.ReportRow{
		seatRow("2026-11-01", "ann", "cursor", "a", 300),
		func() wire.ReportRow {
			r := seatRow("2026-11-01", "ann", "cursor", "b", 100)
			r.UnpricedTurns = 1
			return r
		}(),
		seatRow("2026-11-03", "ann", "claude", "a", 50),
		seatRow("2026-11-03", "bob", "grok", "a", 10),
	}
	seats := map[string]float64{"cursor": 30, "grok": 60}
	got := spreadSeats(rows, rows, false, "2026-11-01", seats, now)

	byKey := map[string]wire.ReportRow{}
	for _, r := range got {
		byKey[r.At+" "+r.Person+" "+r.Runtime+" "+r.Folder] = r
	}
	// $30 a month is $1 a day: 3 to 1 by limit tokens on the 1st.
	if r := byKey["2026-11-01 ann cursor a"]; !near(r.SeatCost["USD"], 0.75) || !near(r.Cost["USD"], 0.75) {
		t.Errorf("ann's first cursor row: %+v", r)
	}
	if r := byKey["2026-11-01 ann cursor b"]; !near(r.SeatCost["USD"], 0.25) || r.UnpricedTurns != 0 {
		t.Errorf("ann's second cursor row: %+v", r)
	}
	// The 2nd and 3rd: no use, so an idle row on the machine she used it on, no folder.
	for _, at := range []string{"2026-11-02", "2026-11-03"} {
		r, ok := byKey[at+" ann cursor "]
		if !ok || !near(r.SeatCost["USD"], 1) || r.Host != "M1" || r.PersonName != "ann name" {
			t.Errorf("idle %s: %+v, %v", at, r, ok)
		}
	}
	// Claude has no seat price.
	if r := byKey["2026-11-03 ann claude a"]; len(r.SeatCost) != 0 {
		t.Errorf("claude has a seat: %+v", r)
	}
	// Bob's grok: $2 a day, idle on the 1st and 2nd, on his row the 3rd.
	if r := byKey["2026-11-03 bob grok a"]; !near(r.SeatCost["USD"], 2) {
		t.Errorf("bob's grok row: %+v", r)
	}
	if _, ok := byKey["2026-11-01 bob grok "]; !ok {
		t.Errorf("bob has no idle row on the 1st")
	}
	// Nobody pays for a day after now.
	for _, r := range got {
		if r.At > "2026-11-03" {
			t.Errorf("a row after now: %+v", r)
		}
	}
	// The month so far adds up: ann 3 days of $1, bob 3 days of $2.
	sum := 0.0
	for _, r := range got {
		sum += r.SeatCost["USD"]
	}
	if !near(sum, 9) {
		t.Errorf("seats add to %v, want 9", sum)
	}
}

// By the hour, an hour bears a 24th of the day; a person seated only from the month's days still
// pays the hours of the range.
func TestSpreadSeatsByHour(t *testing.T) {
	now := time.Date(2026, 11, 3, 1, 30, 0, 0, time.UTC)
	used := []wire.ReportRow{seatRow("2026-11-01", "ann", "cursor", "a", 10)}
	rows := []wire.ReportRow{seatRow("2026-11-03T01", "ann", "cursor", "a", 10)}
	got := spreadSeats(rows, used, true, "2026-11-03T00", map[string]float64{"cursor": 72}, now)
	if len(got) != 2 {
		t.Fatalf("rows: %+v", got)
	}
	perHour := 72.0 / 30 / 24
	for _, r := range got {
		if !near(r.SeatCost["USD"], perHour) {
			t.Errorf("%s: %v, want %v", r.At, r.SeatCost["USD"], perHour)
		}
	}
	if got[0].At != "2026-11-03T00" || got[0].Folder != "" {
		t.Errorf("first row is not the idle hour: %+v", got[0])
	}
}

// No seat price: the rows are as read.
func TestSpreadSeatsNone(t *testing.T) {
	rows := []wire.ReportRow{seatRow("2026-11-01", "ann", "cursor", "a", 10)}
	got := spreadSeats(rows, rows, false, "2026-11-01", map[string]float64{"grok": 10}, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if len(got) != 1 || len(got[0].SeatCost) != 0 {
		t.Errorf("rows changed: %+v", got)
	}
}

func TestCleanSeats(t *testing.T) {
	got, err := cleanSeats(map[string]float64{"cursor": 40, "grok": 0})
	if err != nil || len(got) != 1 || got["cursor"] != 40 {
		t.Errorf("cleanSeats = %v, %v", got, err)
	}
	for _, bad := range []map[string]float64{{"cursor": -1}, {"cursor": math.NaN()}, {"": 3}, {"cursor": mostBudgetUSD + 1}} {
		if _, err := cleanSeats(bad); err == nil {
			t.Errorf("cleanSeats(%v) took it", bad)
		}
	}
}
