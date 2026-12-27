package controlplane

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestConfiguredGitLabWorkRequiresAGrantAndScopedList(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	const project, repository = "gitlab-project", "group/repo"
	var sent atomic.Int32
	var foreign atomic.Bool
	p.asked = func(_ string, method string, raw json.RawMessage) (any, bool) {
		var call wire.ForgeProjectExecute
		if method != wire.CallForgeExecuteProject.Name || json.Unmarshal(raw, &call) != nil || call.Target == nil ||
			call.Target.Provider != "gitlab" || call.Target.Account == "" || call.Target.Container != repository || call.Repository != repository || call.Operation != wire.CallForgeIssues.Name {
			return nil, false
		}
		sent.Add(1)
		ref := "gitlab:issue:group/repo#2"
		if foreign.Load() {
			ref = "gitlab:issue:group/elsewhere#2"
		}
		return wire.ForgeList{Items: []wire.ForgeItem{{Node: wire.LineageNode{Kind: "issue", Ref: ref}}},
			Scopes: []string{"gitlab:" + repository}, Total: new(int64(1))}, true
	}
	host := p.host("PROJECT-GITLAB").member.Host
	p.waitFor(func() bool {
		machine := p.s.records.Host(host)
		return machine != nil && slices.Contains(hostCapabilities(machine), wire.CapForgeProjectConfigured1) && p.s.router.Holds(host)
	}, "the configured forge executor advertised its capability")
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
		Folders: []wire.JoinedFolder{{Project: project, Name: "GitLab", Folder: "file:///gitlab"}},
	})
	owner := p.s.ownerOf(host)
	const environmentVariable = "GITLAB_PROJECT_TOKEN"
	configured, err := p.s.methods.setProjectConnector(t.Context(), wire.ProjectConnectorSet{Project: project, Name: "gitlab-events",
		Definition: &wire.ProjectConnectorDefinition{Kind: "gitlab", Endpoint: repository, UserSecret: environmentVariable}}, owner, false)
	if err != nil || len(configured.Connectors) != 1 || configured.Connectors[0].TopicId == nil {
		t.Fatalf("register project GitLab: %+v, %v", configured, err)
	}
	current, err := p.s.readEventProject(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	destination, ok := configuredForgeDestination(current, &configured.Connectors[0])
	if !ok {
		t.Fatal("there is no registered GitLab destination")
	}
	list := func() (any, error) {
		return p.s.methods.Handle("forge/projectIssues", json.RawMessage(`{"project":"gitlab-project"}`), Caller{Kind: records.KindMac, Person: owner})
	}
	if _, err := list(); err == nil || sent.Load() != 0 {
		t.Fatalf("GitLab was read without an owner grant: %v", err)
	}
	saveConfiguredGitLabReadGrant(t, p.s, current, &destination)
	if _, err := list(); err != nil || sent.Load() != 1 {
		t.Fatalf("the scoped GitLab list failed: %v", err)
	}
	foreign.Store(true)
	if answer, err := list(); err == nil || answer != nil || sent.Load() != 2 {
		t.Fatalf("a foreign GitLab row was returned: %+v, %v", answer, err)
	}
	checkConfiguredMCPGrant(t, p.s, current, &destination, host)
}

func TestConfiguredWorkStopsWhenItsConnectionIsUnavailable(t *testing.T) {
	t.Parallel()
	const topic = "topic-gitlab"
	project := records.Project{
		Connectors: []wire.ProjectConnector{
			{Name: "gitlab", TopicId: new(wire.VerifiedEventTopicId(topic)),
				Definition: wire.ProjectConnectorDefinition{Kind: "gitlab", Endpoint: "group/repo"}},
		},
		Events: &records.ProjectEventState{Routes: map[string]records.ProjectEventRoute{
			topic: {Connection: "project-gitlab:group/repo", Source: "gitlab"},
		}},
	}
	closeScope := projectForgeScope{Node: wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:group/repo#12"}}
	for _, action := range []struct {
		operation string
		scope     *projectForgeScope
	}{
		{wire.CallForgeIssues.Name, &projectForgeScope{}},
		{wire.CallForgeClose.Name, &closeScope},
	} {
		_, err := findConfiguredWorkDestination(&project, action.scope, action.operation)
		var failure *RPCError
		if !errors.As(err, &failure) || failure.Code != storeUnavailable {
			t.Fatalf("%s: unavailable project route must prevent a legacy call, got %v", action.operation, err)
		}
	}
	other := projectForgeScope{Node: wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:group/other#12"}}
	if destination, err := findConfiguredWorkDestination(&project, &other, wire.CallForgeIssue.Name); err != nil || destination.connector != "" {
		t.Fatalf("the connection was applied to an unrelated repository: %+v, %v", destination, err)
	}
	route := project.Events.Routes[topic]
	route.Active = true
	project.Events.Routes[topic] = route
	if destination, err := findConfiguredWorkDestination(&project, &closeScope, wire.CallForgeClose.Name); err != nil || destination.connector != "gitlab" {
		t.Fatalf("the restored project route was unavailable: %+v, %v", destination, err)
	}
}

func checkConfiguredMCPGrant(t *testing.T, s *Service, project *records.Project, destination *projectForgeDestination, host string) {
	t.Helper()
	actor := records.NewUUID()
	operation := wire.ConnectorActionOperation{Name: wire.CallForgeIssues.Name}
	request := wire.ConnectorActionCheck{Project: project.ID, Connector: destination.connector, Revision: destination.revision,
		Containers: []string{destination.target.Container}, Action: wire.ConnectorActionUse{Kind: "session", ID: actor, Operation: operation}}
	check := func(want wire.ConnectorToolLevel) {
		t.Helper()
		if got, err := s.checkProjectConnectorAction(t.Context(), host, &request); got != want || err != nil {
			t.Fatalf("project MCP grant: got %s, %v; want %s", got, err, want)
		}
	}
	check(wire.ConnectorToolLevelOff)
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: destination.connector, Revision: destination.revision,
		Connection: destination.route.Connection, Target: destination.target, Level: wire.ConnectorToolLevelAllow, Operation: operation,
		Caller: wire.ConnectorActionCaller{Kind: "session", Person: project.Owner, ID: actor,
			Scope: wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}}}
	saved, err := s.setProjectActionGrant(t.Context(), project.Owner, &wire.ConnectorActionGrantSet{
		Project: project.ID, ID: grant.ID, Revision: 1, Grant: &grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	check(wire.ConnectorToolLevelAllow)
	request.Containers = []string{"other/repo"}
	check(wire.ConnectorToolLevelOff)
	request.Containers = []string{destination.target.Container}
	if _, err := s.setProjectActionGrant(t.Context(), project.Owner, &wire.ConnectorActionGrantSet{
		Project: project.ID, ID: grant.ID, Revision: saved.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	check(wire.ConnectorToolLevelOff)
}

func saveConfiguredGitLabReadGrant(t *testing.T, s *Service, project *records.Project, destination *projectForgeDestination) {
	t.Helper()
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: destination.connector, Revision: destination.revision,
		Connection: destination.route.Connection, Target: destination.target, Level: wire.ConnectorToolLevelAllow,
		Caller: wire.ConnectorActionCaller{Kind: "person", Person: project.Owner, ID: project.Owner,
			Scope: wire.ProjectDeliveryScope{OrganisationId: project.Events.Organisation, ProjectId: project.ID}},
		Operation: wire.ConnectorActionOperation{Name: wire.CallForgeIssues.Name}}
	if _, err := s.setProjectActionGrant(t.Context(), project.Owner, &wire.ConnectorActionGrantSet{Project: project.ID, ID: grant.ID, Grant: &grant}); err != nil {
		t.Fatal(err)
	}
}

func TestProjectSentrySubscriptionsKeepSeparateCursors(t *testing.T) {
	t.Parallel()
	s := &Service{}
	const endpoint = "org/app"
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:sentry")
	entry := &wire.ProjectConnector{Name: "errors", Definition: wire.ProjectConnectorDefinition{Kind: "sentry", Endpoint: endpoint}, Revision: 1, TopicId: &topic}
	route := &records.ProjectEventRoute{Connection: "project-sentry:project:2", Source: entry.Name, Label: endpoint, Active: true}
	openedID := projectPollSubscription(route.Connection, entry.Name, sentrymcp.IssueNew)
	regressedID := projectPollSubscription(route.Connection, entry.Name, sentrymcp.IssueRegressed)
	project := &records.Project{ID: "project", Events: &records.ProjectEventState{Organisation: "org",
		Workflows:     map[string]records.ProjectEventWorkflow{"triage": {Triggers: map[string][]string{string(topic): sentrymcp.EventNames()}}},
		Subscriptions: map[string]records.ProjectEventCheckpoint{openedID: {Cursor: new("new")}, regressedID: {Cursor: new("old")}},
	}}
	plans := s.projectConnectorReadyPolls(t.Context(), project, entry, route, true)
	if len(plans) != 2 || deref(plans[0].Cursor) != "new" || deref(plans[1].Cursor) != "old" ||
		deref(plans[0].Event) != sentrymcp.IssueNew || deref(plans[1].Event) != sentrymcp.IssueRegressed {
		t.Fatalf("wrong Sentry subscriptions: %+v", plans)
	}
	batch := wire.ProjectEventBatch{SubscriptionId: openedID, Events: []wire.MCPOccurrence{{Name: sentrymcp.IssueNew,
		Data: map[string]wire.JSONValue{"ref": []byte(`"sentry:issue:org/app#123"`)}}}}
	if err := validateProjectPollBatch(*route, &batch); err != nil {
		t.Fatal(err)
	}
	batch.SubscriptionId = regressedID
	if err := validateProjectPollBatch(*route, &batch); err == nil {
		t.Fatal("an issue-opened occurrence used the regression subscription")
	}
	batch.SubscriptionId = openedID
	batch.Events[0].Data["ref"] = []byte(`"sentry:issue:org/elsewhere#123"`)
	if err := validateProjectPollBatch(*route, &batch); err == nil {
		t.Fatal("an issue from another project used this subscription")
	}
}

func TestProjectConnectorConfigurationIsRevisionedAndScoped(t *testing.T) {
	t.Parallel()

	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	host := p.host("PROJECT-CONNECTORS").member.Host
	unjoined := p.host("UNJOINED-CONNECTORS").member.Host
	joined := wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Project: "mail", Name: "Mail", Folder: "file:///mail"}}}
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, joined)
	owner := p.s.ownerOf(host)
	save := wire.ProjectConnectorSet{Project: "mail", Name: "mailbox", Definition: &wire.ProjectConnectorDefinition{
		Kind: "email", Endpoint: "imaps://imap.example.com", UserSecret: "MAIL_USER", PasswordSecret: "MAIL_PASSWORD",
	}}
	var rpc *RPCError
	if _, err := p.s.methods.setProjectConnector(t.Context(), save, "foreign", false); !errors.As(err, &rpc) || rpc.Code != notInProject {
		t.Fatalf("foreign user changed the connector: %v", err)
	}
	first, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(first.Connectors) != 1 || first.Connectors[0].Definition.Endpoint != "imaps://imap.example.com:993" {
		t.Fatalf("first save: %+v, %v", first, err)
	}
	if len(first.EventSources) != 1 || first.EventSources[0].Level != "project" ||
		first.EventSources[0].State != "unavailable" || first.EventSources[0].Owner == "" {
		t.Fatalf("project event transport is disabled: %+v", first.EventSources)
	}
	read := busSay[wire.ProjectConnectors](t, p, host, wire.CallProjectsConnectors.Name, wire.ProjectScope{Project: new("mail")})
	if len(read.Connectors) != 1 || !reflect.DeepEqual(read.Connectors[0], first.Connectors[0]) {
		t.Fatalf("project machine received %+v", read)
	}
	if _, err := p.s.machineProjectConnectors(t.Context(), unjoined, "mail"); !errors.As(err, &rpc) || rpc.Code != notInProject {
		t.Fatalf("a machine with no project folder read the connector: %v", err)
	}
	if _, err := p.s.methods.HostSaid(host, wire.CallProjectsSetConnector.Name, nil); !errors.As(err, &rpc) || rpc.Code != methodNotFound {
		t.Fatalf("machine channel supports connector writes: %v", err)
	}
	if _, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false); !errors.As(err, &rpc) || rpc.Code != changedElsewhere {
		t.Fatalf("stale revision accepted: %v", err)
	}
	save.Revision = first.Connectors[0].Revision
	unchanged, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(unchanged.Connectors) != 1 || unchanged.Connectors[0].Revision != save.Revision {
		t.Fatalf("unchanged save: %+v, %v", unchanged, err)
	}
	save.Definition.PasswordSecret = "NEXT_PASSWORD"
	next, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(next.Connectors) != 1 || next.Connectors[0].Revision <= save.Revision {
		t.Fatalf("revised save: %+v, %v", next, err)
	}
	save.Revision, save.Definition = next.Connectors[0].Revision, nil
	removed, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(removed.Connectors) != 0 {
		t.Fatalf("remove: %+v, %v", removed, err)
	}
	foreign := &records.Project{ID: "mail", Owner: "elsewhere"}
	if p.s.canEditProjectConnectors(foreign, owner, false) {
		t.Fatal("another project's record was visible to the caller")
	}
}

func TestProjectEmailPollResumesCommittedCursorOnSecondMachine(t *testing.T) {
	t.Parallel()

	initial := time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Now = func() time.Time { return initial.Add(time.Duration(elapsed.Load())) }
	})
	p.s.cfg.ProjectEvents = true
	const project = "email-project"
	const folderA = "file:///email-a"
	const folderB = "file:///email-b"
	first, second := p.host("EMAIL-POLLER-A").member.Host, p.host("EMAIL-POLLER-B").member.Host
	for machine, folder := range map[string]wire.URL{first: folderA, second: folderB} {
		busSay[wire.MachineProjects](t, p, machine, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
			Folders: []wire.JoinedFolder{{Project: project, Name: "Email project", Folder: folder}},
		})
	}
	configured, err := p.s.methods.setProjectConnector(t.Context(), wire.ProjectConnectorSet{
		Project: project, Name: "mailbox", Definition: &wire.ProjectConnectorDefinition{
			Kind: "email", Endpoint: "imaps://imap.example.com", UserSecret: "MAIL_USER", PasswordSecret: "MAIL_PASSWORD",
		},
	}, p.s.ownerOf(first), false)
	if err != nil || len(configured.Connectors) != 1 || configured.Connectors[0].TopicId == nil {
		t.Fatalf("connector registration: %+v, %v", configured, err)
	}
	topic := *configured.Connectors[0].TopicId
	if len(configured.EventSources) != 1 || configured.EventSources[0].State != "waitingForLeader" {
		t.Fatalf("email before leadership: %+v", configured.EventSources)
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: topic.Organisation(), ProjectId: project}
	if err := p.s.syncProjectWorkflows(t.Context(), first, wire.ProjectWorkflowSync{ProjectId: project, FolderId: folderA,
		Workflows: []wire.ProjectWorkflowRegistration{{WorkflowId: "receive", Version: "approved",
			Triggers: []wire.ProjectWorkflowTrigger{{TopicId: topic, Name: emailmcp.EventName}}}},
	}); err != nil {
		t.Fatal(err)
	}
	leaseRequest := wire.ProjectEventLeaseRequest{Scope: scope, FolderId: folderA}
	grant := busSay[wire.ProjectEventLeaseResult](t, p, first, wire.CallBusProjectLease.Name, leaseRequest)
	if !grant.Granted || grant.Generation == nil {
		t.Fatalf("first grant: %+v", grant)
	}
	stored, err := p.s.readEventProject(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	sources := p.s.methods.projectConnectorEventSources(t.Context(), stored)
	if len(sources) != 1 || sources[0].State != "available" || sources[0].Machine == nil {
		t.Fatalf("email under a valid lease: %+v", sources)
	}
	leaseRequest.Generation = grant.Generation
	plan := busSay[wire.ProjectEventPolls](t, p, first, wire.CallBusProjectPolls.Name, leaseRequest)
	if len(plan.Polls) != 1 || plan.Polls[0].Cursor != nil {
		t.Fatalf("first poll plan: %+v", plan)
	}
	const mailID = "INBOX:17:9"
	event := wire.MCPOccurrence{
		EventId: emailmcp.ProjectOccurrenceID(topic, mailID), Name: emailmcp.EventName, Timestamp: initial.Format(time.RFC3339),
		Data: map[string]wire.JSONValue{"id": []byte(`"INBOX:17:9"`)},
	}
	batch := wire.ProjectEventBatch{
		Scope: scope, Source: plan.Polls[0].Source, SubscriptionId: plan.Polls[0].SubscriptionId,
		FolderId: folderA, Generation: *grant.Generation, BatchId: "first", Events: []wire.MCPOccurrence{event}, Cursor: new("cursor-1"),
	}
	bad := event
	bad.Data = map[string]wire.JSONValue{"id": event.Data["id"], "subject": []byte(`"subject text"`)}
	refused := batch
	refused.Events = []wire.MCPOccurrence{bad}
	if _, err := p.s.commitProjectEventBatch(t.Context(), first, &refused); err == nil {
		t.Fatal("the control plane accepted message text")
	}
	busSay[wire.ProjectEventCommitResult](t, p, first, wire.CallBusProjectCommit.Name, batch)
	busSay[wire.ProjectEventCommitResult](t, p, first, wire.CallBusProjectCommit.Name, batch)
	elapsed.Store(int64(busLeaseFor + time.Second))
	leaseRequest.FolderId, leaseRequest.Generation = folderB, nil
	grantB := busSay[wire.ProjectEventLeaseResult](t, p, second, wire.CallBusProjectLease.Name, leaseRequest)
	if !grantB.Granted || grantB.Generation == nil || *grantB.Generation <= *grant.Generation {
		t.Fatalf("grant after handover: %+v", grantB)
	}
	leaseRequest.Generation = grantB.Generation
	resumed := busSay[wire.ProjectEventPolls](t, p, second, wire.CallBusProjectPolls.Name, leaseRequest)
	if len(resumed.Polls) != 1 || deref(resumed.Polls[0].Cursor) != "cursor-1" {
		t.Fatalf("resume plan: %+v", resumed)
	}
	batch.BatchId, batch.PreviousCursor, batch.Cursor = "stale", new("cursor-1"), new("wrong")
	if _, err := p.s.commitProjectEventBatch(t.Context(), first, &batch); err == nil {
		t.Fatal("the old leader moved the cursor")
	}
	batch.FolderId, batch.Generation, batch.BatchId, batch.Cursor = folderB, *grantB.Generation, "empty", new("cursor-2")
	batch.Events, batch.Truncated = []wire.MCPOccurrence{}, new(true)
	busSay[wire.ProjectEventCommitResult](t, p, second, wire.CallBusProjectCommit.Name, batch)
	state := p.s.records.Project(project).Events.Subscriptions[batch.SubscriptionId]
	if deref(state.Cursor) != "cursor-2" || len(state.Pending) != 2 || state.TruncatedAt == nil {
		t.Fatalf("durable checkpoint after truncated empty poll: %+v", state)
	}
	replayed := projectEventRecord{
		Version: projectEventVersion, Occurrence: event,
		Routing: projectEventRouting{Organisation: scope.OrganisationId, Project: project, ScopeKind: "project",
			Connection: batch.Source.ConnectionId, Topic: topic},
	}
	for range 2 {
		if err := p.s.processProjectEvent(t.Context(), &replayed); err != nil {
			t.Fatal(err)
		}
	}
	runs := p.s.records.Project(project).Events.Runs
	if len(runs) != 1 {
		t.Fatalf("the repeated Email reference admitted %d runs", len(runs))
	}
	for _, run := range runs {
		if run.Machine != first || run.Start.Event.Occurrence.EventId != event.EventId {
			t.Fatalf("the repeated Email reference changed the workflow target: %+v", run)
		}
	}
}

func TestProjectGoogleChatSourceAcceptsOnlyScopedMessageReferences(t *testing.T) {
	t.Parallel()

	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.s.cfg.ProjectEvents = true
	host := p.host("CHAT-PROJECT-POLL").member.Host
	const project, folder, space = "chat-project", "file:///chat", "spaces/AAAA"
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
		Folders: []wire.JoinedFolder{{Project: project, Name: "Chat", Folder: folder}},
	})
	owner := p.s.ownerOf(host)
	request := wire.ProjectConnectorSet{Project: project, Name: "team-chat", Definition: &wire.ProjectConnectorDefinition{
		Kind: "googlechat", Endpoint: space, UserSecret: "CHAT_KEY",
		Subscription: new("projects/agents-chat/subscriptions/team-chat"),
	}}
	configured, err := p.s.methods.setProjectConnector(t.Context(), request, owner, false)
	if err != nil || len(configured.Connectors) != 1 || configured.Connectors[0].TopicId == nil {
		t.Fatalf("register Google Chat: %+v, %v", configured, err)
	}
	request.Name = "other-chat"
	var refusal *RPCError
	if _, err := p.s.methods.setProjectConnector(t.Context(), request, owner, false); !errors.As(err, &refusal) || refusal.Code != notPermitted {
		t.Fatalf("the dedicated subscription was reused: %v", err)
	}
	topic := *configured.Connectors[0].TopicId
	if err := p.s.syncProjectWorkflows(t.Context(), host, wire.ProjectWorkflowSync{ProjectId: project, FolderId: folder,
		Workflows: []wire.ProjectWorkflowRegistration{{WorkflowId: "hear-chat", Version: "approved",
			Triggers: []wire.ProjectWorkflowTrigger{{TopicId: topic, Name: googlechatmcp.MessageEvent}}}},
	}); err != nil {
		t.Fatal(err)
	}
	scope := wire.ProjectDeliveryScope{OrganisationId: topic.Organisation(), ProjectId: project}
	lease := wire.ProjectEventLeaseRequest{Scope: scope, FolderId: folder}
	grant := busSay[wire.ProjectEventLeaseResult](t, p, host, wire.CallBusProjectLease.Name, lease)
	if !grant.Granted || grant.Generation == nil {
		t.Fatalf("Google Chat lease: %+v", grant)
	}
	lease.Generation = grant.Generation
	polls := busSay[wire.ProjectEventPolls](t, p, host, wire.CallBusProjectPolls.Name, lease)
	if len(polls.Polls) != 1 {
		t.Fatalf("Google Chat plan: %+v", polls)
	}
	plan := polls.Polls[0]
	makeOccurrence := func(source, id string, at time.Time) wire.MCPOccurrence {
		message := source + "/messages/" + id
		return wire.MCPOccurrence{
			EventId: "googlechat:message:" + message, Name: googlechatmcp.MessageEvent, Timestamp: at.UTC().Format(time.RFC3339Nano),
			Data: map[string]wire.JSONValue{
				"space": []byte(mustMarshal(source)), "message": []byte(mustMarshal(message)),
				"sender": []byte(`"users/123"`),
			},
		}
	}
	beforeLink := time.Now().Add(-time.Minute)
	batch := wire.ProjectEventBatch{Scope: scope, Source: plan.Source, SubscriptionId: plan.SubscriptionId, FolderId: folder,
		Generation: *grant.Generation, BatchId: "chat", Cursor: new("next"), Events: []wire.MCPOccurrence{makeOccurrence("spaces/BBBB", "abc", beforeLink)}}
	if _, err := p.s.commitProjectEventBatch(t.Context(), host, &batch); err == nil {
		t.Fatal("the project accepted an event from another space")
	}
	batch.Events[0] = makeOccurrence(space, "abc", beforeLink)
	batch.Events[0].Data["text"] = []byte(`"private text"`)
	if _, err := p.s.commitProjectEventBatch(t.Context(), host, &batch); err == nil {
		t.Fatal("the project accepted message text")
	}
	delete(batch.Events[0].Data, "text")
	busSay[wire.ProjectEventCommitResult](t, p, host, wire.CallBusProjectCommit.Name, batch)
	event := projectEventRecord{Version: projectEventVersion, Occurrence: batch.Events[0],
		Routing: projectEventRouting{Organisation: topic.Organisation(), Project: project, ScopeKind: "project",
			Connection: plan.Source.ConnectionId, Topic: topic}}
	if err := p.s.processProjectEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	if runs := p.s.records.Project(project).Events.Runs; len(runs) != 0 {
		t.Fatal("an unlinked Google Chat sender started a project workflow")
	}
	link, err := records.Encode(linkRecord{Channel: googlechatmcp.Provider, Identity: "users/123", User: owner, ApprovedBy: owner, ApprovedAt: records.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.cfg.Store.Put(t.Context(), linkKey(googlechatmcp.Provider, "users/123"), link, store.Absent); err != nil {
		t.Fatal(err)
	}
	if err := p.s.processProjectEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	if runs := p.s.records.Project(project).Events.Runs; len(runs) != 0 {
		t.Fatal("a message from before the approval started a project workflow")
	}
	event.Occurrence = makeOccurrence(space, "def", time.Now())
	if err := p.s.processProjectEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	if runs := p.s.records.Project(project).Events.Runs; len(runs) != 1 {
		t.Fatalf("then the linked sender should admit one workflow, got %d", len(runs))
	}
}

// Event sources name the leader and say whether it answers each platform connector's reads (#10633).
func TestPlatformReadStateNamesWhyTheLeaderCannotRead(t *testing.T) {
	t.Parallel()

	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), nil)
	online := p.host("READ-LEADER").member.Host
	m := p.s.methods
	soon, past := p.s.now().Add(time.Minute), p.s.now().Add(-time.Minute)
	project := func(lease *records.ProjectEventLease, refusals ...wire.UserConnectorRefusal) *records.Project {
		return &records.Project{Events: &records.ProjectEventState{Lease: lease, UserRefusals: refusals}}
	}
	refusal := func(connector string, reason wire.UserConnectorRefusalReason) wire.UserConnectorRefusal {
		return wire.UserConnectorRefusal{Connector: connector, Reason: reason}
	}
	for name, test := range map[string]struct {
		project *records.Project
		history bool
		want    string
	}{
		"no lease":          {project(nil), true, "noLeader"},
		"expired lease":     {project(&records.ProjectEventLease{Machine: online, ExpiresAt: past}), true, "noLeader"},
		"leader offline":    {project(&records.ProjectEventLease{Machine: "GONE", ExpiresAt: soon}), true, "leaderOffline"},
		"no history":        {project(&records.ProjectEventLease{Machine: online, ExpiresAt: soon}), false, "noHistory"},
		"ready":             {project(&records.ProjectEventLease{Machine: online, ExpiresAt: soon}), true, "ready"},
		"no credential":     {project(&records.ProjectEventLease{Machine: online, ExpiresAt: soon}, refusal("Slack", wire.UserConnectorRefusalReasonNoCredential)), true, "noCredential"},
		"newer other cause": {project(&records.ProjectEventLease{Machine: online, ExpiresAt: soon}, refusal("slack", wire.UserConnectorRefusalReasonNotAllowed), refusal("slack", wire.UserConnectorRefusalReasonNoCredential)), true, "ready"},
		"another connector": {project(&records.ProjectEventLease{Machine: online, ExpiresAt: soon}, refusal("github", wire.UserConnectorRefusalReasonNoCredential)), true, "ready"},
	} {
		if got := m.platformReadState(test.project, "slack", test.history); got != test.want {
			t.Errorf("%s: read state %q, want %q", name, got, test.want)
		}
	}
	if m.eventLeader(project(nil)) != nil {
		t.Fatal("a project with no lease has a leader")
	}
	leader := m.eventLeader(project(&records.ProjectEventLease{Machine: online, Folder: "file:///leader", ExpiresAt: soon}))
	if leader == nil || !leader.Online || leader.Machine == "" || deref(leader.Folder) != "file:///leader" {
		t.Fatalf("leader: %+v", leader)
	}
}
