package agentsd

import (
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/internal/capacity"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
)

// Autopilot starts nothing on a machine that is near or at capacity, or while the project is at
// its total limit (#8555, docs/explanation/autopilot.md, "How Autopilot's starts are limited").
// The run reads the room before it picks (autopilotRoom), and the start reads it again
// (startWithinLimitsBy), so a start between the two cannot take Autopilot over.
//
// The total is the project's helpers.mostNotArchived. Where project admission governs, its
// ledger counts it, every session not archived. Elsewhere helpersIn counts it the same way,
// a person's session and a lead too (#8541, #8784): a lead that counted in no limit let
// Autopilot start one for every ready epic.

// autopilotLimitRefusal is why the project has no place for a session Autopilot starts, or "".
func (d *Daemon) autopilotLimitRefusal(folder string) string {
	if d.hasProjectAdmission(folder) {
		return d.admissionTotalRefusal(folder)
	}
	d.queueMu.Lock()
	defer d.queueMu.Unlock()
	return d.helperLimitRefusalLocked(folder, "")
}

// autopilotCapacityRefusal is "capacity near" or "capacity full" with the machine's words, or ""
// when it has room.
func (d *Daemon) autopilotCapacityRefusal() string {
	level := d.capacityLevel()
	if capacity.Rank(level) == 0 {
		return ""
	}
	return "capacity " + string(level) + ": " + d.capacityHold()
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
