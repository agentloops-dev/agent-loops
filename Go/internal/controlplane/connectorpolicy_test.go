package controlplane

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestConnectorGrantChecksCallerOperationAndDestination(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.December, 22, 0, 0, 0, 0, time.UTC)
	caller := wire.ConnectorActionCaller{
		Kind: "workflow", ID: "support", Person: "owner", Run: new("run-1"),
		Scope: wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "project"},
	}
	target := wire.GitHubConnectorTarget(12, 34)
	target.Item = new("pr:56")
	action := connectorAction{
		Connector: "github", Connection: "github:connection", Revision: 7, Caller: caller, Target: target,
		Operation: wire.ConnectorActionOperation{Name: "comment", Writes: true},
	}
	expires := wire.DateOf(now.Add(time.Hour))
	grant := wire.ConnectorActionGrant{
		ID: "grant", Connector: action.Connector, Connection: action.Connection, Revision: action.Revision,
		Caller: caller, Target: target, Operation: action.Operation,
		Level: wire.ConnectorToolLevelAllow, Expires: &expires,
	}
	if got := connectorGrantLevel(now, &grant, &action, wire.ConnectorToolLevelAllow); got != wire.ConnectorToolLevelAllow {
		t.Fatalf("matching grant: %s", got)
	}
	if got := connectorGrantLevel(now, &grant, &action, wire.ConnectorToolLevelAsk); got != wire.ConnectorToolLevelAsk {
		t.Fatalf("Ask policy with an Allow grant: %s", got)
	}
	if got := connectorGrantLevel(expires.Time(), &grant, &action, wire.ConnectorToolLevelAllow); got != wire.ConnectorToolLevelOff {
		t.Fatalf("expired grant: %s", got)
	}
	for _, tc := range []struct {
		name   string
		change func(*connectorAction)
	}{
		{"replacement connection", func(a *connectorAction) { a.Revision++ }},
		{"different connection", func(a *connectorAction) { a.Connection = "github:new" }},
		{"different person", func(a *connectorAction) { a.Caller.Person = "other" }},
		{"different run", func(a *connectorAction) { a.Caller.Run = new("run-2") }},
		{"different project", func(a *connectorAction) { a.Caller.Scope.ProjectId = "other" }},
		{"different operation", func(a *connectorAction) { a.Operation.Name = "close" }},
		{"different account", func(a *connectorAction) { a.Target.Account = "32" }},
		{"different repository", func(a *connectorAction) { a.Target.Container = "78" }},
		{"different pull request", func(a *connectorAction) { a.Target.Item = new("pr:98") }},
		{"missing pull request", func(a *connectorAction) { a.Target.Item = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := action
			tc.change(&other)
			if got := connectorGrantLevel(now, &grant, &other, wire.ConnectorToolLevelAllow); got != wire.ConnectorToolLevelOff {
				t.Fatalf("outside the grant: %s", got)
			}
		})
	}
}
