package machinestate

// Power is MachinePower!Class for the provider states after the
// TerminatedDeletes rule. The caller trims and folds case first. The model
// also has a historical Down set with terminated for its counterexample.
//
//lean:ensures (result == 1) == (state == "running" || state == "starting" || state == "available" || state == "online" || state == "active" || state == "ready")
//lean:ensures (result == -1) == (state == "stopped" || state == "stopping" || state == "suspended" || state == "shutdown" || state == "off" || state == "hibernated" || state == "deallocated" || state == "shutoff")
//lean:ensures -1 <= result && result <= 1
func Power(state string) int {
	switch state {
	case "running", "starting", "available", "online", "active", "ready":
		return 1
	case "stopped", "stopping", "suspended", "shutdown", "off", "hibernated", "deallocated", "shutoff":
		return -1
	}
	return 0
}

// WindowChange is the power edge in MachinePower!TodayList.
// Return 1 for started, -1 for stopped, and 0 for no event.
//
//lean:ensures (result == 1) == (previous == -1 && current == 1)
//lean:ensures (result == -1) == (previous == 1 && current == -1)
//lean:ensures -1 <= result && result <= 1
func WindowChange(previous, current int) int {
	if previous == -1 && current == 1 {
		return 1
	}
	if previous == 1 && current == -1 {
		return -1
	}
	return 0
}

// PowerAfterLook selects one member of MachinePower!FixedList's Gens.
// An unseen machine with a prior list starts from key zero. A first look
// without a stored key establishes a baseline.
//
//lean:ensures result == (!terminated && (knownKey || newRow) && key > last)
func PowerAfterLook(last, key int64, knownKey, newRow, terminated bool) bool {
	return !terminated && (knownKey || newRow) && key > last
}

// DeletedOnLook is the deletion branch of MachinePower!TodayList and
// FixedList for a row observed between looks. A first look and a failed
// make do not supply a prior machine to delete.
//
//lean:ensures result == (priorList && !failedMake && (terminated || (priorRow && gone)))
func DeletedOnLook(priorList, priorRow, failedMake, terminated, gone bool) bool {
	return priorList && !failedMake && (terminated || priorRow && gone)
}

// IgnoreAfterDelete is the watcher guard for MachinePower!DeletedLast.
// A terminated row takes the deletion branch before any other event.
//
//lean:ensures result == (terminated || priorTerminated)
func IgnoreAfterDelete(terminated, priorTerminated bool) bool {
	return terminated || priorTerminated
}

// SetupFailed is the failure event in MachineStartup!Deliver. The watcher
// also compares the attempt's start time to suppress reports of the same failure.
//
//lean:ensures result == (failed && !(wasFailed && sameStart))
func SetupFailed(failed, wasFailed, sameStart bool) bool {
	return failed && (!wasFailed || !sameStart)
}

// SetupReady is the ready event in MachineStartup!Deliver.
//
//lean:ensures result == (ready && !wasReady)
func SetupReady(ready, wasReady bool) bool {
	return ready && !wasReady
}

// SetupStuck is the stuck event in MachineStartup!Deadline (Mode = "stuck").
// A new silence has a different timestamp.
//
//lean:ensures result == (stuck && !sameSilence)
func SetupStuck(stuck, sameSilence bool) bool {
	return stuck && !sameSilence
}
