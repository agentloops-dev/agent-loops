// Package machinestate contains the machine transition rules checked by go2lean.
package machinestate

// AcceptAttempt implements the attempt guards and reset in SetupSteps!Apply,
// before Accepted handles the report state. An absent attempt has value zero
// at the call site, but an explicit zero is still a numbered report.
// Fixed9077 is FALSE here, as in the current Go code.
//
//lean:ensures result0 == (!(numbered && current > 1 && incoming < current) && !(retry && state == "waiting" && current != 0 && current >= 1 && incoming <= current && !retryNow) && !(numbered && (incoming <= 1 || incoming <= current) && (state == "done" || (state == "failed" && current != 0))))
//lean:ensures result1 == (result0 && incoming > 1 && incoming > current)
//lean:ensures !result0 || !numbered ==> result2 == current
//lean:ensures result0 && numbered && incoming <= 1 ==> result2 == 1
//lean:ensures result0 && numbered && incoming > 1 ==> result2 == incoming
func AcceptAttempt(current, incoming int64, numbered bool, state string, retry, retryNow bool) (bool, bool, int64) {
	attempt := incoming
	if attempt < 1 {
		attempt = 1
	}
	base := current
	if base < 1 {
		base = 1
	}
	waiting, done, failed := state == "waiting", state == "done", state == "failed"
	if numbered && attempt < base {
		return false, false, current
	}
	if retry && waiting && current != 0 && attempt <= current && !retryNow {
		return false, false, current
	}
	reset := attempt > base
	if !reset && numbered && (done || failed && current != 0) {
		return false, false, current
	}
	if numbered {
		return true, reset, attempt
	}
	return true, reset, current
}

// Transition implements the state and terminal fields of SetupSteps!Accepted.
// The caller records the supplied time and report text.
//
//lean:ensures result0 == state
//lean:ensures result1 == (state == "done" || state == "failed")
//lean:ensures result2 == (state == "done")
func Transition(state string) (string, bool, bool) {
	ended := state == "done" || state == "failed"
	return state, ended, state == "done"
}

// ReadyAfterStep is the fold for SetupSteps!AllDone. The empty prefix is
// true. Each step extends the prefix with one conjunct of AllDone.
//
//lean:ensures result == (prefixDone && state == "done")
func ReadyAfterStep(prefixDone bool, state string) bool {
	return prefixDone && state == "done"
}

// RetryTouches is SetupSteps!Touched. The Go record also skips an
// already-done warning on Try Again if that step was not chosen.
//
//lean:ensures result == (chosen || (targeted && waitsOnChosen) || (!targeted && atOrAfterChosen && !doneWarning))
func RetryTouches(chosen, targeted, waitsOnChosen, atOrAfterChosen, doneWarning bool) bool {
	if chosen {
		return true
	}
	if targeted {
		return waitsOnChosen
	}
	return atOrAfterChosen && !doneWarning
}

// RetryStep implements SetupSteps!DoRetry (Fixed9006 = TRUE). Return whether
// to reset the row, whether to queue a retry, and whether to wake its attempt.
// The Go-only user step can be reset without being queued.
//
//lean:ensures result0 == !(chosen && (scheduled || signInWait))
//lean:ensures result1 == (!result0 || runnable)
//lean:ensures result2 == (chosen && scheduled)
func RetryStep(chosen, scheduled, signInWait, runnable bool) (bool, bool, bool) {
	if chosen && scheduled {
		return false, true, true
	}
	if chosen && signInWait {
		return false, true, false
	}
	return true, runnable, false
}

// RetryAllowed is the record guard in SetupSteps!RetryNext.
//
//lean:ensures result == (targeted || !failed)
func RetryAllowed(targeted, failed bool) bool {
	return targeted || !failed
}

// RetryCandidate checks the row fields of SetupSteps!RetryNext. The caller
// checks CanStart and takes the least eligible index.
//
//lean:ensures result == (queued && state != "done" && (!scheduled || wake))
func RetryCandidate(queued bool, state string, scheduled, wake bool) bool {
	return queued && state != "done" && (!scheduled || wake)
}

// ApprovedWithoutPerson is MachineLock!ApprovedWithoutPerson.
//
//lean:ensures result == (made && compare != "failed")
func ApprovedWithoutPerson(made bool, compare string) bool {
	return made && compare != "failed"
}

// MadeAndCompared is MachineLock!ShowsCompared with Eager = FALSE and Mark = TRUE.
//
//lean:ensures result == (made && compare == "done")
func MadeAndCompared(made bool, compare string) bool {
	return made && compare == "done"
}
