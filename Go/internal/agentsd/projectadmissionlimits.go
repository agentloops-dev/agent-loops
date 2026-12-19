package agentsd

import (
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The project ledger sets the total on every machine in a project (#8321).
// A change to helpers.mostNotArchived goes to the ledger before the folder file.

// rememberProjectLimits keeps an active ledger's limits for its scope, and tells the clients
// of the scope's folders when they changed.
func (d *Daemon) rememberProjectLimits(scope admissionScope, answer *sessionadmission.Answer) {
	if !answer.Active || !answer.Limits.Valid() {
		return
	}
	d.admission.limitsMu.Lock()
	if d.admission.limits == nil {
		d.admission.limits = make(map[string]sessionadmission.Limits)
	}
	was, known := d.admission.limits[scope.key]
	d.admission.limits[scope.key] = answer.Limits
	d.admission.limitsMu.Unlock()
	if known && was == answer.Limits {
		return
	}
	for _, entry := range d.Store.Folders() {
		if folder := store.FolderPath(entry.Folder); d.admissionScope(folder).key == scope.key {
			d.folderChanged(folder)
		}
	}
}

// projectLimits is the limits the folder's project ledger last said, when it is active.
func (d *Daemon) projectLimits(folder string) (sessionadmission.Limits, bool) {
	key := d.admissionScope(folder).key
	d.admission.limitsMu.Lock()
	defer d.admission.limitsMu.Unlock()
	l, ok := d.admission.limits[key]
	return l, ok
}

// markProjectLimits puts the project's limits on a folder's summary.
func (d *Daemon) markProjectLimits(s *wire.FolderSummary) {
	s.ProjectLimits = nil
	if l, ok := d.projectLimits(store.FolderPath(s.Folder.Folder)); ok {
		s.ProjectLimits = &wire.ProjectAdmissionLimits{Working: int64(l.Working), Total: int64(l.Total), Pending: int64(l.Pending)}
	}
}

// sendHelperRulesToProject changes the project's limits to the folder's new helper rules,
// when the project's admission is on and they differ: a nil rule keeps the project's own.
// The organisation's and your layer's caps apply, as they do to the folder's rules. It is
// called before the folder's file is written, so a refusal changes nothing.
func (d *Daemon) sendHelperRulesToProject(folder string, was, now *wire.PolicyHelpers) error {
	if helperRulesEqual(was, now) || !d.hasProjectAdmission(folder) {
		return nil
	}
	answer, err := d.admissionCall(d.admissionScope(folder), sessionadmission.Request{Operation: sessionadmission.Snapshot})
	if err != nil {
		return projectLimitsRefusal(err)
	}
	if !answer.Active {
		// Still preparing: the limits are taken from the folders' rules when it starts.
		return nil
	}
	var h wire.PolicyHelpers
	if now != nil {
		h = *now
	}
	total := int64(answer.Limits.Total)
	if h.MostNotArchived != nil {
		total = *h.MostNotArchived
	}
	total, _ = d.helperCap(total)
	limits := answer.Limits
	limits.Total = int(total)
	if limits == answer.Limits {
		return nil
	}
	if !limits.Valid() {
		return Invalid("Project session limits are out of range.")
	}
	if _, err := d.configureAdmission(folder, limits); err != nil {
		return projectLimitsRefusal(err)
	}
	return nil
}

func projectLimitsRefusal(err error) error {
	return &Error{Code: wire.FailureCouldNotSave, Message: fmt.Sprintf(
		"The project's session limits were not changed, so nothing was saved: %v", err)}
}

func helperRulesEqual(a, b *wire.PolicyHelpers) bool {
	var x, y wire.PolicyHelpers
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return sameInt(x.MostNotArchived, y.MostNotArchived)
}
