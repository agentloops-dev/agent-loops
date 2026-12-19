package agentsd

import (
	"fmt"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What list_sessions and start_session say about places when project admission
// governs the folder (#8082, #7932): the project's working and total use against its
// limits and its pending starts, not the old helper limits, which no longer decide.

// admissionSnapshot is the ledger's answer for folder's project, and whether admission
// governs it. ok is false when the folder has no admission record, or the ledger has
// not taken over yet: then the legacy helper limits still decide. err says the project
// could not confirm its capacity.
func (d *Daemon) admissionSnapshot(folder string) (answer sessionadmission.Answer, ok bool, err error) {
	if !d.hasProjectAdmission(folder) {
		return answer, false, nil
	}
	answer, err = d.admissionCall(d.admissionScope(folder), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	if err != nil {
		return answer, true, err
	}
	return answer, answer.Active, nil
}

// projectPlaces is "1 working, 2 of 5 total" (and ", 1 pending start" while a hold keeps
// one) for a folder that project admission governs; ok is false when the legacy helper
// limits decide. Only the total is a limit (#8542).
func (d *Daemon) projectPlaces(folder string) (string, bool) {
	answer, ok, err := d.admissionSnapshot(folder)
	if !ok {
		return "", false
	}
	if err != nil {
		return "no confirmed capacity (" + sessionadmission.Why(err) + "), so new starts wait", true
	}
	return admissionPlacesWords(&answer), true
}

func admissionPlacesWords(a *sessionadmission.Answer) string {
	words := fmt.Sprintf("%d working, %d of %d total", a.Working, a.Total, a.Limits.Total)
	switch n := len(a.Starts); n {
	case 0:
	case 1:
		words += ", 1 pending start"
	default:
		words += fmt.Sprintf(", %d pending starts", n)
	}
	return words
}

// pendingStartWaitWords is why a pending start waits, as the ledger and this machine say.
func (d *Daemon) pendingStartWaitWords(answer *sessionadmission.Answer, id wire.UUID) string {
	if d.capacityHold() != "" {
		return sessionadmission.ErrMachine.Error()
	}
	if start, ok := answer.Starts[string(id)]; ok && start.Wait != "" {
		return start.Wait
	}
	return "waiting for a place"
}

// myPendingStarts is list_sessions started_by me's lines for the pending starts that
// caller, or a session below it, asked for: they have an ID and no session yet, so
// the store does not have them. Each says why it waits.
func (d *Daemon) myPendingStarts(caller *wire.Agent) []string {
	answers := map[string]sessionadmission.Answer{}
	var lines []string
	list := d.admissionPendingStarts()
	for i := range list {
		start := &list[i]
		if start.Starter == nil || !d.startedBelow(*start.Starter, caller.ID) {
			continue
		}
		if a := d.Store.Agent(start.ID); a != nil && !legacyPendingStart(a) {
			continue // admitted already: it is listed as a session
		}
		folder := store.FolderPath(start.Request.Cwd)
		key := d.admissionScope(folder).key
		answer, seen := answers[key]
		if !seen {
			answer, _, _ = d.admissionSnapshot(folder)
			answers[key] = answer
		}
		below := ""
		if *start.Starter != caller.ID {
			below = ", started by " + d.holderName(*start.Starter)
		}
		title := titleFrom(start.Request.Prompt)
		lines = append(lines, "- "+string(start.ID)+": "+quotedTitle(&title)+below+" — pending start, "+
			d.pendingStartWaitWords(&answer, start.ID)+". It has no session yet; it starts by itself, with this ID, when the project has a place.")
	}
	return lines
}

// startedBelow is whether starter is caller, or a session that caller started, or one below that.
func (d *Daemon) startedBelow(starter, caller wire.UUID) bool {
	if starter == caller {
		return true
	}
	a := d.Store.Agent(starter)
	return a != nil && slices.Contains(d.starters(a), caller)
}
