package controlplane

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectMessagingGrantSeparatesThreadReplyAndSend(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, space, endpoint, source, connection, thread, otherThread, reply, send string
	}{
		{"googlechat", "spaces/AAA", "spaces/AAA", "support", "project-googlechat:project:7", "spaces/AAA/threads/123", "spaces/AAA/threads/456", googlechatmcp.ProjectReplyMessage, googlechatmcp.ProjectSendMessage},
		{"slack", "C123", "T123/C123/A123/B123", "T123/C123", "slack:hook", "123.000001", "123.000002", slackmcp.ProjectReplyMessage, slackmcp.ProjectSendMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkProjectMessagingGrant(t, tc.name, tc.space, tc.endpoint, tc.source, tc.connection, tc.thread, tc.otherThread, tc.reply, tc.send)
		})
	}
}

func checkProjectMessagingGrant(t *testing.T, provider, space, endpoint, source, connection, thread, otherThread, replyName, sendName string) {
	t.Helper()
	s := &Service{}
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:chat")
	entry := wire.ProjectConnector{Name: "support", Revision: 3, TopicId: &topic,
		Definition: wire.ProjectConnectorDefinition{Kind: provider, Endpoint: endpoint}}
	project := &records.Project{ID: "project", Owner: "owner", Connectors: []wire.ProjectConnector{entry},
		Events: &records.ProjectEventState{Organisation: "org", Routes: map[string]records.ProjectEventRoute{
			string(topic): {Connection: connection, Source: source, Active: true},
		}}}
	destination := projectGoogleChatDestination(project, entry.Name)
	if provider == "slack" {
		destination, _ = projectSlackDestination(project, entry.Name)
	}
	if destination == nil {
		t.Fatal("the configured space has no grant destination")
	}
	actor := records.NewUUID()
	reply := wire.ConnectorActionOperation{Name: replyName, Writes: true}
	target := destination.Target
	target.Item = &thread
	project.Events.ActionGrants = []wire.ConnectorActionGrant{{ID: records.NewUUID(), Connector: entry.Name,
		Connection: destination.Connection, Revision: entry.Revision, Operation: reply, Target: target, Level: wire.ConnectorToolLevelAllow,
		Caller: wire.ConnectorActionCaller{Scope: wire.ProjectDeliveryScope{ProjectId: project.ID, OrganisationId: "org"},
			Kind: "session", ID: actor, Person: project.Owner}}}
	level := func(operation wire.ConnectorActionOperation, container string, item *string) wire.ConnectorToolLevel {
		request := wire.ConnectorActionCheck{Project: project.ID, Connector: entry.Name, Revision: entry.Revision,
			Action: wire.ConnectorActionUse{Kind: "session", ID: actor, Operation: operation, Item: item}, Containers: []string{container}}
		return s.projectMessagingGrantLevel(project, "machine", &request, destination)
	}
	if level(reply, space, &thread) != wire.ConnectorToolLevelAllow || level(reply, space, &otherThread) != wire.ConnectorToolLevelOff ||
		level(reply, "spaces/BBB", &thread) != wire.ConnectorToolLevelOff ||
		level(wire.ConnectorActionOperation{Name: sendName, Writes: true}, space, nil) != wire.ConnectorToolLevelOff {
		t.Fatal("the reply grant did not match only the approved thread")
	}
	project.Events.ActionGrants = nil
	if level(reply, space, &thread) != wire.ConnectorToolLevelOff {
		t.Fatal("the revoked grant still allowed the reply")
	}
}

func TestProjectEmailGrantsCoverEachFolderAndOperation(t *testing.T) {
	t.Parallel()
	s := &Service{}
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:mail")
	entry := wire.ProjectConnector{Name: "email", Revision: 3, TopicId: &topic, Definition: wire.ProjectConnectorDefinition{Kind: "email"}}
	route := records.ProjectEventRoute{Connection: "project-email:project:3", Source: entry.Name, Active: true}
	project := &records.Project{ID: "project", Owner: "owner", Connectors: []wire.ProjectConnector{entry},
		Events: &records.ProjectEventState{Organisation: "org", Routes: map[string]records.ProjectEventRoute{string(topic): route}}}
	actor := records.NewUUID()
	read := wire.ConnectorActionOperation{Name: emailmcp.ProjectReadMail}
	mark := wire.ConnectorActionOperation{Name: emailmcp.ProjectMarkMail, Writes: true}
	move := wire.ConnectorActionOperation{Name: emailmcp.ProjectMoveMail, Writes: true}
	grant := func(folder string, operation wire.ConnectorActionOperation, level wire.ConnectorToolLevel) wire.ConnectorActionGrant {
		return wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: entry.Name, Connection: route.Connection,
			Revision: entry.Revision, Level: level, Operation: operation,
			Caller: wire.ConnectorActionCaller{Scope: wire.ProjectDeliveryScope{ProjectId: project.ID, OrganisationId: "org"},
				Kind: "session", ID: actor, Person: project.Owner},
			Target: wire.ConnectorActionTarget{Provider: "email", Account: string(topic), Container: folder}}
	}
	level := func(operation wire.ConnectorActionOperation, folders ...string) wire.ConnectorToolLevel {
		t.Helper()
		req := wire.ConnectorActionCheck{Project: project.ID, Connector: entry.Name, Revision: entry.Revision,
			Action: wire.ConnectorActionUse{Kind: "session", ID: actor, Operation: operation}, Containers: folders}
		return s.projectMailGrantLevel(project, "machine", &req)
	}
	project.Events.ActionGrants = []wire.ConnectorActionGrant{grant("INBOX", read, wire.ConnectorToolLevelAllow)}
	if level(read, "INBOX") != wire.ConnectorToolLevelAllow || level(read, "Archive") != wire.ConnectorToolLevelOff ||
		level(mark, "INBOX") != wire.ConnectorToolLevelOff {
		t.Fatal("an inbox read grant allowed a write or a different folder")
	}
	project.Events.ActionGrants = append(project.Events.ActionGrants, grant("INBOX", move, wire.ConnectorToolLevelAllow))
	if level(move, "INBOX", "Archive") != wire.ConnectorToolLevelOff {
		t.Fatal("a move passed without a grant for the destination")
	}
	project.Events.ActionGrants = append(project.Events.ActionGrants, grant("Archive", move, wire.ConnectorToolLevelAsk))
	if level(move, "INBOX", "Archive") != wire.ConnectorToolLevelAsk {
		t.Fatal("the destination's Ask requirement was lost")
	}
	project.Connectors[0].Revision++
	if level(move, "INBOX", "Archive") != wire.ConnectorToolLevelOff {
		t.Fatal("a grant for an older mailbox revision was accepted")
	}
}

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
