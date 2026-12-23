package controlplane

import (
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// configuredForgeCase is one configured connector kind with the destination its grant
// names and an item of each kind it has (#10231, T050).
type configuredForgeCase struct {
	kind, endpoint, container string
	// issue and pull are the refs of an item of that kind. An empty one means the kind has none.
	issue, pull string
}

var configuredForgeCases = []configuredForgeCase{
	{"gitlab", "Group/Project", "group/project", "gitlab:issue:group/project#1", "gitlab:mr:group/project#2"},
	{"forgejo", "Owner/Repo", "owner/repo", "forgejo:issue:owner/repo#1", "forgejo:pr:owner/repo#2"},
	{"bitbucket", "ws/repo", "ws/repo", "bitbucket:issue:ws/repo#1", "bitbucket:pr:ws/repo#2"},
	{"azuredevops", "org/project/repo", "org/project/repo", "", "azuredevops:pr:org/project/repo#2"},
	{"azureboards", "org/project", "org/project", "azureboards:issue:org/project#1", ""},
	{"linear", "ws/eng", "eng", "linear:issue:eng#ENG-1", ""},
	{"jira", "ABC", "abc", "jira:issue:abc#ABC-1", ""},
}

// every Work operation a project forge route can name, with the node kind it takes.
var configuredForgeOperations = []struct {
	name   string
	method string
	node   string // "", "issue", "pr" or "release"
}{
	{wire.CallForgeIssues.Name, "list", ""}, {wire.CallForgePulls.Name, "list", ""},
	{wire.CallForgeReleases.Name, "list", ""},
	{wire.CallForgeIssue.Name, "node", "issue"}, {wire.CallForgePull.Name, "node", "pr"},
	{wire.CallForgeLabels.Name, "node", "issue"}, {wire.CallForgeLabel.Name, "node", "issue"},
	{wire.CallForgeClose.Name, "node", "issue"}, {wire.CallForgeComment.Name, "node", "issue"},
	{wire.CallForgeAssign.Name, "node", "issue"},
	{wire.CallForgeDiff.Name, "node", "pr"}, {wire.CallForgeLog.Name, "node", "pr"},
	{wire.CallForgeApprove.Name, "node", "pr"}, {wire.CallForgeRequestChanges.Name, "node", "pr"},
	{wire.CallForgeMerge.Name, "node", "pr"}, {wire.CallForgeRerun.Name, "node", "pr"},
	{wire.CallForgeCancelAutoMerge.Name, "node", "pr"}, {wire.CallForgeReady.Name, "node", "pr"},
	{wire.CallForgeRelease.Name, "node", "release"},
}

func (c *configuredForgeCase) nodeRequest(kind string) (json.RawMessage, bool) {
	var node wire.LineageNode
	switch kind {
	case "issue":
		node = wire.LineageNode{Kind: "issue", Ref: c.issue}
	case "pr":
		node = wire.LineageNode{Kind: "pr", Ref: c.pull}
	case "release":
		node = wire.LineageNode{Kind: "release", Ref: c.kind + ":release:" + c.container + "#v1"}
	}
	if node.Ref == "" {
		return nil, false
	}
	raw, err := json.Marshal(wire.ForgeNodeRequest{Node: node})
	return raw, err == nil
}

func (c *configuredForgeCase) project(grants ...wire.ConnectorActionGrant) (*records.Project, projectForgeDestination, string) {
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:" + c.kind)
	entry := wire.ProjectConnector{Name: "work", Revision: 4, TopicId: &topic,
		Definition: wire.ProjectConnectorDefinition{Kind: c.kind, Endpoint: c.endpoint}}
	project := &records.Project{ID: "project", Owner: "owner", Connectors: []wire.ProjectConnector{entry},
		Events: &records.ProjectEventState{Organisation: "org", ActionGrants: grants, Routes: map[string]records.ProjectEventRoute{
			string(topic): {Connection: "project-" + c.kind + ":project:4", Source: entry.Name, Active: true},
		}}}
	destination, _ := configuredForgeNamed(project, entry.Name)
	return project, destination, string(topic)
}

// TestConfiguredForgeGrantsCoverEachProviderOperationAndDestination checks, for every
// configured connector kind and every Work operation it supports, that a grant allows
// exactly its operation, destination and item, that Ask stays Ask, and that a grant
// for another repository, item, operation, caller or connector revision allows nothing.
func TestConfiguredForgeGrantsCoverEachProviderOperationAndDestination(t *testing.T) {
	t.Parallel()
	s := &Service{}
	for i := range configuredForgeCases {
		c := &configuredForgeCases[i]
		t.Run(c.kind, func(t *testing.T) {
			t.Parallel()
			supported := 0
			for _, op := range configuredForgeOperations {
				var request json.RawMessage
				if op.method == "node" || op.node != "" {
					var ok bool
					if request, ok = c.nodeRequest(op.node); !ok {
						continue
					}
				}
				use, ok := wire.ProjectForgeActionScope(c.kind, op.name, request)
				if !ok {
					continue
				}
				supported++
				c.checkOperation(t, s, op.name, &use)
			}
			if supported == 0 {
				t.Fatalf("%s supports no Work operation", c.kind)
			}
		})
	}
}

func (c *configuredForgeCase) checkOperation(t *testing.T, s *Service, name string, use *wire.ConnectorActionUse) {
	t.Helper()
	actor := records.NewUUID()
	use.Kind, use.ID = "session", actor
	project, destination, _ := c.project()
	if !validConfiguredForgeOperation(c.kind, &use.Operation) {
		t.Fatalf("%s %s: the policy and the action scope disagree on whether it is supported", c.kind, name)
	}
	level := func(project *records.Project, use *wire.ConnectorActionUse) wire.ConnectorToolLevel {
		destination, _ := configuredForgeNamed(project, "work")
		return s.configuredForgeGrantLevel(project, "machine", &destination, use)
	}
	grant := func(level wire.ConnectorToolLevel, op wire.ConnectorActionOperation, item *string) wire.ConnectorActionGrant {
		target := destination.target
		target.Item = item
		return wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: "work", Connection: destination.route.Connection,
			Revision: destination.revision, Operation: op, Target: target, Level: level,
			Caller: wire.ConnectorActionCaller{Scope: wire.ProjectDeliveryScope{ProjectId: project.ID, OrganisationId: "org"},
				Kind: "session", ID: actor, Person: project.Owner}}
	}
	if level(project, use) != wire.ConnectorToolLevelOff {
		t.Fatalf("%s %s: no grant still allowed the call", c.kind, name)
	}
	project.Events.ActionGrants = []wire.ConnectorActionGrant{grant(wire.ConnectorToolLevelAllow, use.Operation, use.Item)}
	if got := level(project, use); got != wire.ConnectorToolLevelAllow {
		t.Fatalf("%s %s: the matching grant gave %q", c.kind, name, got)
	}
	project.Events.ActionGrants[0].Level = wire.ConnectorToolLevelAsk
	if got := level(project, use); got != wire.ConnectorToolLevelAsk {
		t.Fatalf("%s %s: an Ask grant gave %q", c.kind, name, got)
	}
	project.Events.ActionGrants[0].Level = wire.ConnectorToolLevelAllow

	refuse := func(why string, change func(*wire.ConnectorActionUse), edit func(*records.Project)) {
		t.Helper()
		other, next := *use, *project
		events := *project.Events
		events.ActionGrants = append([]wire.ConnectorActionGrant(nil), project.Events.ActionGrants...)
		next.Events = &events
		next.Connectors = append([]wire.ProjectConnector(nil), project.Connectors...)
		if change != nil {
			change(&other)
		}
		if edit != nil {
			edit(&next)
		}
		if got := level(&next, &other); got != wire.ConnectorToolLevelOff {
			t.Fatalf("%s %s: %s still gave %q", c.kind, name, why, got)
		}
	}
	refuse("another session", func(u *wire.ConnectorActionUse) { u.ID = records.NewUUID() }, nil)
	refuse("another person's Work call", func(u *wire.ConnectorActionUse) { u.Kind, u.ID = "person", "other" }, nil)
	refuse("a replaced connector", nil, func(p *records.Project) { p.Connectors[0].Revision++ })
	refuse("an ended grant", nil, func(p *records.Project) { p.Events.ActionGrants = nil })
	refuse("an operation the connector does not list", func(u *wire.ConnectorActionUse) {
		u.Operation.Name = "forge/other"
	}, nil)
	if use.Item != nil {
		other := *use.Item + "9"
		refuse("another item", func(u *wire.ConnectorActionUse) { u.Item = &other }, nil)
		refuse("a call with no item", func(u *wire.ConnectorActionUse) { u.Item = nil }, nil)
	}
	refuse("another repository", nil, func(p *records.Project) {
		p.Connectors[0].Definition.Endpoint = c.endpoint + "-other"
	})
}

// TestConfiguredForgeGrantForTheContainerCoversItsItemsButNotAnotherRepository checks
// that a grant for an operation and a container covers that operation on its items, and
// no other operation (#10231).
func TestConfiguredForgeGrantForTheContainerCoversItsItemsButNotAnotherRepository(t *testing.T) {
	t.Parallel()
	s := &Service{}
	c := &configuredForgeCases[0]
	project, destination, _ := c.project()
	actor := records.NewUUID()
	project.Events.ActionGrants = []wire.ConnectorActionGrant{{ID: records.NewUUID(), Connector: "work",
		Connection: destination.route.Connection, Revision: destination.revision,
		Operation: wire.ConnectorActionOperation{Name: wire.CallForgeComment.Name, Writes: true},
		Target:    destination.target, Level: wire.ConnectorToolLevelAllow,
		Caller: wire.ConnectorActionCaller{Scope: wire.ProjectDeliveryScope{ProjectId: project.ID, OrganisationId: "org"},
			Kind: "session", ID: actor, Person: project.Owner}}}
	use := func() *wire.ConnectorActionUse {
		raw, _ := c.nodeRequest("issue")
		got, _ := wire.ProjectForgeActionScope(c.kind, wire.CallForgeComment.Name, raw)
		got.Kind, got.ID = "session", actor
		return &got
	}
	if got := s.configuredForgeGrantLevel(project, "machine", &destination, use()); got != wire.ConnectorToolLevelAllow {
		t.Fatalf("a container grant did not cover its item: %q", got)
	}
	closeUse := use()
	closeUse.Operation = wire.ConnectorActionOperation{Name: wire.CallForgeClose.Name, Writes: true}
	if got := s.configuredForgeGrantLevel(project, "machine", &destination, closeUse); got != wire.ConnectorToolLevelOff {
		t.Fatalf("a comment grant covered a status change: %q", got)
	}
}
