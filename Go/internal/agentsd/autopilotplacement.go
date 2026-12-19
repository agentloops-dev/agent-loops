package agentsd

import (
	"encoding/json"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) canPlaceAutopilotLead(folder string, cut bool) bool {
	return cut && d.askControl.Load() != nil && d.controlHas(wire.CapAutopilotLeadPlacement1) && d.admissionScope(folder).remote
}

func (d *Daemon) autopilotStartLead(folder string, epic *wire.ForgeItem, before wire.UUID, cut bool) (wire.UUID, bool, string, error) {
	if !cut {
		id, err := d.startWithinLimits(folder, autopilotLeadRequest(folder, *epic, before))
		return id, true, "", err
	}
	if !d.canPlaceAutopilotLead(folder, cut) {
		id, fresh, err := d.autopilotStartTarget(folder, epic, before)
		return id, fresh, "", err
	}
	start := autopilotLeadRequest(folder, *epic, before)
	request := wire.AutoMachineRequest{Project: projectOfFolder(folder), RuntimeID: start.RuntimeID}
	wait := "capacity unavailable: no eligible machine has room"
	for {
		if why := d.autopilotLimitRefusal(folder); why != "" {
			return "", false, "", Invalid("%s", why)
		}
		pick, err := d.previewAutoMachine("", request)
		if err != nil {
			return "", false, "", err
		}
		if pick.Machine == nil || slices.Contains(request.ExcludeMachines, *pick.Machine) {
			return "", false, "", &Error{Code: wire.FailureBusy, Message: wait}
		}
		if pick.Tier != nil && (*pick.Tier == wire.CapacityLevelNear || *pick.Tier == wire.CapacityLevelFull) {
			return "", false, "", &Error{Code: wire.FailureBusy, Message: "capacity " + string(*pick.Tier)}
		}
		request.ExcludeMachines = append(request.ExcludeMachines, *pick.Machine)
		machine := deref(pick.MachineName)
		var id wire.UUID
		var fresh bool
		if string(*pick.Machine) == d.controlMachine() {
			id, fresh, err = d.autopilotStartTarget(folder, epic, before)
			machine = ""
		} else {
			id, fresh, err = d.startAutopilotLeadThere(&wire.MachineAutopilotLeadStart{
				Host: string(*pick.Machine), Project: request.Project, Start: start,
			})
		}
		if err == nil {
			return id, fresh, machine, nil
		}
		// Retry only if the destination could not start. An unknown result may have made a lead.
		code, reason := errMessage(err)
		switch code {
		case wire.FailureBusy:
			wait = reason
		case wire.FailureHostOffline, wire.FailureNoSuchHost, CodeNoSuchFolder, CodeFolderGone,
			CodeRuntimeNotFound, CodeRuntimeWillNotStart, CodeMethodNotFound:
		default:
			return "", false, "", err
		}
	}
}

func (d *Daemon) startAutopilotLeadThere(r *wire.MachineAutopilotLeadStart) (wire.UUID, bool, error) {
	out, err := d.askWorkspaces("", wire.CallMachinesStartAutopilotLead.Name, *r)
	if err != nil {
		return "", false, err
	}
	var result wire.WorkStartLead
	if err := json.Unmarshal(out, &result); err != nil {
		return "", false, err
	}
	id, fresh, err := autopilotLeadResult(result, nil)
	if err == nil && fresh {
		d.invalidateProjectCount(r.Project)
	}
	return id, fresh, err
}

// receiveAutopilotLead makes the reservation on the destination, so its ledger entry
// names the machine that can reconcile it. Without the shared ledger a remote start defers.
func (d *Daemon) receiveAutopilotLead(r wire.MachineAutopilotLeadStart) (wire.WorkStartLead, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	if r.Host == "" || r.Host != d.controlMachine() {
		return wire.WorkStartLead{}, &Error{Code: wire.FailureNoSuchHost, Message: "The lead start is for another machine."}
	}
	// An Autopilot lead start is a lead's by what it is: no label says so since #9848.
	target, ok := legacyLeadTarget(new(leadPersona), r.Start.WorksOn)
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
