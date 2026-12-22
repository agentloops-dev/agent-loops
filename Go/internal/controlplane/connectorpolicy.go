package controlplane

import (
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// connectorAction is the call after the server resolves its caller, connector
// and destination from current records. It does not come from the tool input.
type connectorAction struct {
	Connector string
	Revision  int64
	Caller    wire.ConnectorActionCaller
	Operation wire.ConnectorActionOperation
	Target    wire.ConnectorActionTarget
}

// connectorGrantLevel checks one current owner grant and the enclosing policy.
// A grant without an item covers the container and its items. An item grant
// covers only that item. A grant without a run ID also covers later runs.
func connectorGrantLevel(now time.Time, grant *wire.ConnectorActionGrant, action *connectorAction, cap wire.ConnectorToolLevel) wire.ConnectorToolLevel {
	if !connectorGrantMatches(now, grant, action) || !validConnectorActionLevel(cap) {
		return wire.ConnectorToolLevelOff
	}
	if policylayers.ConnectorToolLevelOrder(cap) > policylayers.ConnectorToolLevelOrder(grant.Level) {
		return cap
	}
	return grant.Level
}

func connectorGrantMatches(now time.Time, grant *wire.ConnectorActionGrant, action *connectorAction) bool {
	if grant == nil || grant.ID == "" || action.Connector == "" || action.Revision <= 0 ||
		grant.Connector != action.Connector || grant.Revision != action.Revision ||
		!validConnectorActionLevel(grant.Level) || grant.Expires != nil && !now.Before(grant.Expires.Time()) {
		return false
	}
	if action.Operation.Name == "" || grant.Operation != action.Operation {
		return false
	}
	return connectorCallerMatches(&grant.Caller, &action.Caller) && connectorTargetMatches(&grant.Target, &action.Target)
}

func connectorCallerMatches(grant, caller *wire.ConnectorActionCaller) bool {
	if !wire.ValidProjectID(caller.Scope.ProjectId) || caller.Scope.OrganisationId == "" ||
		caller.ID == "" || caller.Person == "" || grant.Scope != caller.Scope ||
		grant.ID != caller.ID || grant.Person != caller.Person || grant.Kind != caller.Kind {
		return false
	}
	switch caller.Kind {
	case "person":
		return caller.ID == caller.Person && caller.Run == nil && grant.Run == nil
	case "session":
		return caller.Run == nil && grant.Run == nil
	case "workflow":
		return deref(caller.Run) != "" && (grant.Run == nil || *grant.Run == *caller.Run)
	default:
		return false
	}
}

func connectorTargetMatches(grant, target *wire.ConnectorActionTarget) bool {
	if target.Provider == "" || target.Account == "" || target.Container == "" ||
		grant.Provider != target.Provider || grant.Account != target.Account || grant.Container != target.Container {
		return false
	}
	return (target.Item == nil || *target.Item != "") && (grant.Item == nil || *grant.Item != "" && *grant.Item == deref(target.Item))
}

func validConnectorActionLevel(level wire.ConnectorToolLevel) bool {
	switch level {
	case wire.ConnectorToolLevelAllow, wire.ConnectorToolLevelAsk, wire.ConnectorToolLevelOff:
		return true
	default:
		return false
	}
}
