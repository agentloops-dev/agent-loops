package agentsd

import (
	"fmt"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/capacity"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot starts nothing while the machine is near or at capacity, or while the project is at
// its total limit (#8555, docs/explanation/autopilot.md, "How Autopilot's starts are limited").
// The run reads the room before it picks (autopilotRoom), and the start reads it again
// (startWithinLimitsBy), so a start between the two cannot take Autopilot over.
//
// The total is the project's helpers.mostNotArchived. Where project admission governs, its
// ledger counts it, every session not archived. Elsewhere the folder's helper limits count it,
// and for Autopilot its leads count too: the total counts every session not archived (#8541),
// and a lead that counted in no limit let Autopilot start one for every ready epic.

// autopilotLimitRefusal is why the project has no place for a session Autopilot starts, or "".
func (d *Daemon) autopilotLimitRefusal(folder string) string {
	if d.hasProjectAdmission(folder) {
		return d.admissionTotalRefusal(folder)
	}
	d.queueMu.Lock()
	defer d.queueMu.Unlock()
	return d.autopilotHelperRefusalLocked(folder)
}

// autopilotCapacityRefusal is "capacity near" or "capacity full" with the machine's words, or ""
// when it has room.
func (d *Daemon) autopilotCapacityRefusal() string {
	if capacity.Rank(d.capacityLevel()) == 0 {
		return ""
	}
	return "capacity " + string(d.capacityLevel()) + ": " + d.capacityHold()
}

// admissionTotalRefusal is why the project's ledger has no place, as Reserve refuses one at the
// total (#8542); "" when it has one, or is not active yet (its Reserve decides then). A ledger
// that cannot be read gives no place: Autopilot waits rather than guess.
func (d *Daemon) admissionTotalRefusal(folder string) string {
	answer, ok, err := d.admissionSnapshot(folder)
	switch {
	case err != nil:
		return "the project's places could not be read (" + sessionadmission.Why(err) + ")"
	case !ok:
		return ""
	case answer.Total >= answer.Limits.Total:
		return fmt.Sprintf("%s already has %d of %d sessions not yet archived (helpers.mostNotArchived)",
			scopeWords(folder), answer.Total, answer.Limits.Total)
	}
	return ""
}

// autopilotHelperRefusalLocked is helperLimitRefusalLocked with the leads counted too.
// queueMu is held.
func (d *Daemon) autopilotHelperRefusalLocked(folder string) string {
	if why := d.helperLimitRefusalLocked(folder); why != "" {
		return why
	}
	total := d.helperTotalIn(folder)
	helpers, leads := len(d.helpersIn(folder)), d.leadsIn(folder)
	n := helpers + len(leads) + d.reservedInLocked(limitScope(folder))
	if int64(n) < total {
		return ""
	}
	var names []string
	for _, a := range leads {
		names = append(names, quotedTitle(a.Title))
	}
	return fmt.Sprintf("%s already has %d of %d sessions not yet archived, counting its leads (helpers.mostNotArchived) — %s",
		scopeWords(folder), n, total, strings.Join(names, ", "))
}

// leadsIn is the leads not archived in folder's limit scope: here, and on the project's other
// machines as last counted.
func (d *Daemon) leadsIn(folder string) []wire.Agent {
	var out []wire.Agent
	if c, ok := d.projectCountOf(folder); ok {
		for _, s := range c.leads {
			if !archivedHere(d.Store.Agent(s.Session.ID)) {
				out = append(out, s.Session)
			}
		}
	}
	project := projectOfFolder(folder)
	projects := projectsOfFolders{folder: project}
	for _, a := range d.Store.LiveAgents() {
		if isLead(&a) && a.State != wire.AgentStateArchived && a.State != wire.AgentStateQueued && inLimitScope(folder, project, projects, &a) {
			out = append(out, a)
		}
	}
	return uniqueAgents(out)
}
