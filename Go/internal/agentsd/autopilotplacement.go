package agentsd

import (
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// receiveAutopilotLead makes the reservation on the destination, so its ledger entry
// names the machine that can reconcile it. Without the shared ledger a remote start defers.
func (d *Daemon) receiveAutopilotLead(r wire.MachineAutopilotLeadStart) (wire.WorkStartLead, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	if r.Host == "" || r.Host != d.controlMachine() {
		return wire.WorkStartLead{}, &Error{Code: wire.FailureNoSuchHost, Message: "The lead start is for another machine."}
	}
	target, ok := leadStartTarget(&r.Start)
	if !ok || !wire.ValidProjectID(r.Project) {
		return wire.WorkStartLead{}, Invalid("An Autopilot lead start needs an issue target and a project.")
	}
	for _, entry := range d.Store.Folders() {
		folder := store.FolderPath(entry.Folder)
		if projectOfFolder(folder) != r.Project || !isDir(folder) {
			continue
		}
		if !d.admissionScope(folder).remote {
			return wire.WorkStartLead{}, &Error{Code: wire.FailureHostOffline, Message: "The machine is not connected to the project's lead authority."}
		}
		d.countProject(folder)
		r.Start.Cwd = store.PathURL(folder)
		return d.startAutopilotIssueLead(folder, target, r.Start)
	}
	return wire.WorkStartLead{}, noSuchFolder("The machine has no folder in this project.")
}
