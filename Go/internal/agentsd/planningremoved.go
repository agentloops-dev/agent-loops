package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Goals and lanes were removed (#10059, #10063): planning is an epic and its children, in
// forge/next's order. A client from before the removal can still ask for the Work page's goal
// strip or lane board; it gets this refusal, not "method not found" or a crash.

// removedPlanningMethods are the methods that went with them.
var removedPlanningMethods = []string{"work/goal-strip", "work/lane-board"}

func planningRemoved() *Error {
	return Invalid("Goals and lanes were removed. Plan with an epic and its children; Work ▸ Next and forge/next order them.")
}

// registerRemovedPlanning answers the removed methods with planningRemoved, whatever they carry.
func (d *Daemon) registerRemovedPlanning() {
	for _, name := range removedPlanningMethods {
		On(d, wire.Method[json.RawMessage, wire.Empty]{Name: name}, func(context.Context, *Client, json.RawMessage) (wire.Empty, error) {
			return wire.Empty{}, planningRemoved()
		})
	}
}
