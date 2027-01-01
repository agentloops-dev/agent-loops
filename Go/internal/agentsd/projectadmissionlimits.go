package agentsd

import (
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The project ledger keeps the project's limits on every machine in a project (#8321). Its
// total is not enforced since #10769.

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
