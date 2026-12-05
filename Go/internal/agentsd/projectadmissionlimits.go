package agentsd

import (
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// One place for a project's session limits (#8321). Once a project's admission is on, its
// ledger's own limits apply on every machine in the project, and the folders'
// helpers.mostRunning, mostNotArchived and mostQueued no longer change anything. So:
//
//   - every answer from the ledger keeps its limits here, and a folder's summary says them
//     (projectLimits), so each client shows the limits that apply, with no call of its own;
//   - a change to those three rules made in Settings (policy/setFolder, folders/setHelperLimits)
//     goes to the project first (configureProjectAdmission), then to the folder's file.

// rememberProjectLimits keeps an active ledger's limits for its scope, and tells the clients
// of the scope's folders when they changed.
func (d *Daemon) rememberProjectLimits(scope admissionScope, answer sessionadmission.Answer) {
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
	pick := func(v *int64, project int) int64 {
		if v != nil {
			return *v
		}
		return int64(project)
	}
	running, total, pending, _ := d.helperCaps(pick(h.MostRunning, answer.Limits.Working),
		pick(h.MostNotArchived, answer.Limits.Total), pick(h.MostQueued, answer.Limits.Pending))
	limits := sessionadmission.Limits{Working: int(running), Total: int(total), Pending: int(pending)}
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
	return sameInt(x.MostRunning, y.MostRunning) && sameInt(x.MostNotArchived, y.MostNotArchived) &&
		sameInt(x.MostQueued, y.MostQueued)
}
