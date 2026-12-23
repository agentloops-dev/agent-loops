package agentsd

import (
	"context"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The Ask policy for a user connector call (#10284, specs/10129-connector-levels). The leader
// resolves the tool's level from the layers of the owner's policy. Off stops the call. Ask makes
// the leader write a pending call approval to the project's record (caller, tool, destination,
// no arguments), hold the call until the owner decides it, and mark it used when the call starts,
// or expired when no decision comes in time. The decision is the owner's (#10285); the leader
// only reads it. Each approval is for one call: its ID is the call's ID.

// userCallAskWait is how long the leader holds a call for a decision, and userCallAskEvery how
// often it reads the record. They are variables so a test can shorten them. The wait stays below
// the caller's own limit, so an undecided call ends as unavailable, with nothing started.
var (
	userCallAskWait  = 90 * time.Second
	userCallAskEvery = 2 * time.Second
)

// The statuses of a call approval (the schema's enum).
const (
	callApprovalPending  = "pending"
	callApprovalApproved = "approved"
	callApprovalDenied   = "denied"
	callApprovalUsed     = "used"
	callApprovalExpired  = "expired"
)

// userToolLevel is the effective level of a tool of the owner's connector on this machine. A tool
// that its last check did not list is taken to write.
func (d *Daemon) userToolLevel(connector, tool string) wire.ConnectorToolLevel {
	if d.userCalls.level != nil {
		return d.userCalls.level(connector, tool)
	}
	writes := true
	if tools, _, ok := d.checkedTools(nil, connector); ok {
		for _, t := range tools {
			if t.name == tool {
				writes = t.writes
			}
		}
	}
	level, _ := policylayers.ToolLevel(d.toolLevelLayers(""), connector, tool, writes)
	return level
}

// recordCallApproval writes one approval to the project's record and returns it as the record
// holds it.
func (d *Daemon) recordCallApproval(ctx context.Context, project string, a *wire.UserConnectorCallApproval) (wire.UserConnectorCallApproval, error) {
	if !d.controlHas(wire.CapProjectsUserConnectorApprovals1) {
		return wire.UserConnectorCallApproval{}, errors.New("the control plane does not record call approvals")
	}
	return projectPollAsk[wire.UserConnectorCallApproval](ctx, d, wire.CallProjectsRecordCallApproval.Name,
		wire.UserConnectorCallApprovalRecord{Project: project, Approval: *a})
}

// askUserCall holds a call that needs Ask until the owner decides it. why is empty when the call
// is approved; it is then marked used by markUserCallUsed. It reads no grants: the caller checks
// them again after the wait.
func (d *Daemon) askUserCall(ctx context.Context, project, request, connector, person, tool string) (why string) {
	pending := wire.UserConnectorCallApproval{ID: request, Connector: connector, Caller: person, Operation: tool,
		Status: callApprovalPending, Requested: wire.DateOf(time.Now())}
	if _, err := d.recordCallApproval(ctx, project, &pending); err != nil {
		return "The call needs an approval and it could not be asked for: " + err.Error()
	}
	deadline := time.NewTimer(userCallAskWait)
	defer deadline.Stop()
	tick := time.NewTicker(userCallAskEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			d.expireUserCall(project, &pending)
			return "The call was cancelled while it waited for an approval."
		case <-deadline.C:
			d.expireUserCall(project, &pending)
			return "No one approved the call in time."
		case <-tick.C:
		}
		grants, err := d.userGrants(ctx, project)
		if err != nil {
			continue
		}
		for i := range grants.Approvals {
			a := &grants.Approvals[i]
			if a.ID != request {
				continue
			}
			switch a.Status {
			case callApprovalApproved:
				return ""
			case callApprovalDenied:
				return "The owner denied the call."
			case callApprovalExpired, callApprovalUsed:
				return "The approval for this call has ended."
			}
		}
	}
}

// expireUserCall marks an approval that no one decided as expired. It is best effort: the
// control plane's record has the last word, and the call is not run either way.
func (d *Daemon) expireUserCall(project string, a *wire.UserConnectorCallApproval) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := *a
	done.Status = callApprovalExpired
	_, _ = d.recordCallApproval(ctx, project, &done)
}

// markUserCallUsed marks an approved call used as it starts, so the approval is not for another
// call. A failure to write it stops the call: an approval that cannot be spent is not given.
func (d *Daemon) markUserCallUsed(ctx context.Context, project, request, connector, person, tool string) error {
	used := wire.UserConnectorCallApproval{ID: request, Connector: connector, Caller: person, Operation: tool, Status: callApprovalUsed}
	got, err := d.recordCallApproval(ctx, project, &used)
	if err != nil {
		return err
	}
	if got.Status != callApprovalUsed {
		return errors.New("the approval is " + got.Status)
	}
	return nil
}
