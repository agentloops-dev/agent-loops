package agentsd

import (
	"maps"
	"math"
	"strconv"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func allowanceEventDetails(key string) map[string]string {
	account := keyAccount(key)
	if account == "" {
		account = "sign-in"
	}
	return map[string]string{"runtime": allowanceKeyRuntime(key), "account": account}
}

// allowanceCrossing tracks low windows separately. A healthy reading for one
// window cannot clear a warning for another window on the same credential.
func allowanceCrossing(key string, low map[string]bool, r wire.AllowanceReading) (map[string]bool, *wire.EventDraft) {
	if r.ResetsAt != nil && *r.ResetsAt <= r.At {
		return low, nil
	}
	window := ""
	if r.Window != nil {
		window = *r.Window
	}
	reason := ""
	healthy := false
	if r.Used != nil && !math.IsNaN(*r.Used) && *r.Used >= 0 && *r.Used <= 1 {
		onCourse, clearsForecast := allowancePace(r, *r.Used)
		switch {
		case *r.Used > 0.9:
			reason = "low"
		case onCourse:
			reason = "on_course"
		}
		healthy = *r.Used <= 0.8 && clearsForecast && !r.Spent && !r.NearlySpent
	}
	wasLow := low[window]
	if (wasLow && !healthy) || (!wasLow && reason == "") {
		return low, nil
	}
	next := maps.Clone(low)
	if reason != "" {
		if next == nil {
			next = map[string]bool{}
		}
		next[window] = true
	} else {
		delete(next, window)
	}
	if (len(low) == 0) == (len(next) == 0) {
		return next, nil
	}

	details := allowanceEventDetails(key)
	details["left"] = strconv.FormatFloat(math.Round((1-*r.Used)*1e6)/1e6, 'f', -1, 64)
	if r.ResetsAt != nil {
		details["resets_at"] = r.ResetsAt.Time().UTC().Format(time.RFC3339)
	}
	name, sentence := "cost.allowance_ok", "’s allowance has recovered."
	if reason != "" {
		name, sentence = "cost.allowance_low", "’s allowance is low."
		details["reason"] = reason
	}
	return next, &wire.EventDraft{Name: name, At: r.At, Scope: macScope(),
		Sentence: runtimeName(details["runtime"]) + sentence, Details: details}
}

// allowancePace uses the weekly pace shown in the clients (#5000). To recover,
// projected exhaustion must be at least 10% of the time left past the reset.
func allowancePace(r wire.AllowanceReading, used float64) (onCourse, clearsForecast bool) {
	if !isWeekly(r.Window) || r.ResetsAt == nil || used < 0.1 {
		return false, true
	}
	const week = 7 * 24 * time.Hour
	left := r.ResetsAt.Time().Sub(r.At.Time())
	if left > week-24*time.Hour {
		return false, true
	}
	toEmpty := (1 - used) * float64(week-left) / used
	return toEmpty <= float64(left-12*time.Hour), toEmpty >= 1.1*float64(left)
}
