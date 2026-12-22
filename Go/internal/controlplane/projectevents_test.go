package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestRegisterProjectEventRoute(t *testing.T) {
	t.Parallel()

	st := store.NewMemory()
	service := &Service{cfg: Config{Store: st}, records: records.New(st)}
	ctx := t.Context()
	for _, id := range []string{"first", "second"} {
		_, err := service.records.ChangeProject(ctx, id, func(*records.Project) (*records.Project, error) {
			return &records.Project{ID: id, Name: id, Owner: "owner", MadeAt: records.Now()}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	if _, err := service.registerProjectEventRoute(ctx, "other", "first", "app", "repo"); err == nil {
		t.Fatal("a non-owner registered a route")
	}
	if object, err := st.Get(ctx, projectEventDirectoryKey); object != nil || err != nil {
		t.Fatalf("refused registration wrote a directory: %v, %v", object, err)
	}

	first, err := service.registerProjectEventRoute(ctx, "owner", "first", "app", "repo")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		topic, err := service.registerProjectEventRoute(ctx, "owner", id, "app", "repo")
		if err != nil || topic != first {
			t.Fatalf("register route for %s: got topic %q, error %v, want %q", id, topic, err, first)
		}
		project := service.records.Project(id)
		if !project.Events.Routes[topic].Active {
			t.Fatalf("project %s has no active route for %s", id, topic)
		}
	}

	otherStore := store.NewMemory()
	other := &Service{cfg: Config{Store: otherStore}}
	_, otherTopic, err := other.registerProjectEventTopic(ctx, "app", "repo")
	if err != nil || otherTopic == first {
		t.Fatalf("another organisation got topic %q, error %v", otherTopic, err)
	}
}

func TestAddProjectEventRouteRejectsForeignOrganisation(t *testing.T) {
	t.Parallel()

	project := &records.Project{
		ID: "project", Owner: "owner", Events: &records.ProjectEventState{Organisation: "local"},
	}
	next, err := addProjectEventRoute(project, "owner", "foreign", "topic", "app", "repo")
	if next != nil || err == nil {
		t.Fatalf("foreign registration returned %v, %v", next, err)
	}
}

func TestCommitProjectEventBatch(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	st := &eventCommitStore{Memory: store.NewMemory()}
	service := &Service{cfg: Config{Store: st, Now: func() time.Time { return now }}, records: records.New(st)}
	ctx := t.Context()
	const topic = "urn:agentloops:topic:org:mail"
	const platformTopic = "urn:agentloops:topic:org:repository"
	const poll = "email:mailbox"
	_, err := service.records.ChangeProject(ctx, "project", func(*records.Project) (*records.Project, error) {
		return &records.Project{ID: "project", Name: "Project", Owner: "owner", MadeAt: records.At(now),
			Events: &records.ProjectEventState{
				Organisation: "org",
				Lease:        &records.ProjectEventLease{Machine: "machine", Folder: "folder", Generation: 2, ExpiresAt: now.Add(time.Minute)},
				Routes: map[string]records.ProjectEventRoute{
					topic:         {Connection: "project-email:project:1", Source: "mailbox", Active: true},
					platformTopic: {Connection: "github:app", Source: "repo", Active: true},
				},
				Subscriptions: map[string]records.ProjectEventCheckpoint{
					poll: {Topic: topic}, "webhook:" + platformTopic: {Topic: platformTopic},
				},
				Workflows: map[string]records.ProjectEventWorkflow{
					"mail": {Version: "approved", Triggers: map[string][]string{topic: {"email.received"}}},
				},
			}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	cursor := "next"
	batch := wire.ProjectEventBatch{
		Scope: wire.ProjectDeliveryScope{OrganisationId: "org", ProjectId: "project"}, FolderId: "folder",
		Source: wire.ProjectEventSource{ConnectionId: "project-email:project:1", TopicId: topic}, SubscriptionId: poll,
		BatchId: "batch", Generation: 1, Cursor: &cursor,
	}
	wrongSource := batch
	wrongSource.Source = wire.ProjectEventSource{ConnectionId: "github:app", TopicId: platformTopic}
	wrongSource.Generation, wrongSource.SubscriptionId = 2, "webhook:"+platformTopic
	var refused *RPCError
	if _, err := service.commitProjectEventBatch(ctx, "machine", &wrongSource); !errors.As(err, &refused) || refused.Code != notPermitted {
		t.Fatalf("machine batch on a webhook source: %v", err)
	}
	if _, err := service.commitProjectEventBatch(ctx, "machine", &batch); err == nil {
		t.Fatal("a former leader committed a batch")
	}
	if entries, err := st.List(ctx, projectEventSegmentPrefix); err != nil || len(entries) != 0 {
		t.Fatalf("former leader staged segments: %v, %v", entries, err)
	}

	batch.Generation = 2
	st.loseNextProjectReply = true
	for range 2 {
		result, err := service.commitProjectEventBatch(ctx, "machine", &batch)
		if err != nil || result.BatchId != batch.BatchId {
			t.Fatalf("commit result = %v, %v", result, err)
		}
	}
	project := service.records.Project("project")
	checkpoint := project.Events.Subscriptions[poll]
	if checkpoint.Cursor == nil || *checkpoint.Cursor != cursor ||
		len(checkpoint.Pending) != 1 || checkpoint.Head != checkpoint.Pending[0] {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
	entries, err := st.List(ctx, projectEventSegmentPrefix)
	if err != nil || len(entries) != 1 {
		t.Fatalf("staged segments = %v, %v", entries, err)
	}
	changed := "different"
	batch.Cursor = &changed
	if _, err := service.commitProjectEventBatch(ctx, "machine", &batch); err == nil {
		t.Fatal("a retry with a different cursor was accepted")
	}
}

type eventCommitStore struct {
	*store.Memory
	loseNextProjectReply bool
}

func (s *eventCommitStore) Put(ctx context.Context, key string, data []byte, when store.Condition) (string, error) {
	tag, err := s.Memory.Put(ctx, key, data, when)
	if err == nil && s.loseNextProjectReply && key == records.ProjectKey("project") {
		s.loseNextProjectReply = false
		return "", errors.New("lost project write response")
	}
	return tag, err
}

func TestProjectWaitSubscriptionsReplaceOnAuthenticatedLink(t *testing.T) {
	t.Parallel()

	plane := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	delivered := make(chan wire.ProjectEventDelivery, 4)
	plane.told = func(_, method string, params json.RawMessage) {
		if method == wire.NotifyBusProjectDeliver.Name {
			var delivery wire.ProjectEventDelivery
			if json.Unmarshal(params, &delivery) == nil {
				delivered <- delivery
			}
		}
	}
	host := plane.host("PROJECT-WAITS").member.Host
	plane.waitFor(func() bool { return plane.s.router.Holds(host) }, "machine link held")
	joined := wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Project: "project", Name: "Project", Folder: "file:///project"}}}
	busSay[wire.MachineProjects](t, plane, host, "projects/joined", joined)
	topic, err := plane.s.registerProjectEventRoute(t.Context(), plane.s.ownerOf(host), "project", "app", "repo")
	if err != nil {
		t.Fatal(err)
	}
	wait := wire.ProjectEventWait{TopicId: wire.VerifiedEventTopicId(topic), Name: "pr.*", WaitId: "earlier"}
	wait.Scope = wire.ProjectDeliveryScope{OrganisationId: wait.TopicId.Organisation(), ProjectId: "project"}
	for _, id := range []string{"earlier", "replacement"} {
		wait.WaitId = id
		subs := busSay[wire.BusSubscribed](t, plane, host, wire.CallBusProjectSubscribe.Name, wire.ProjectEventSubscribe{Waits: []wire.ProjectEventWait{wait}})
		if subs.Count != 1 {
			t.Fatalf("registered %d waits", subs.Count)
		}
	}
	event := projectEventRecord{
		Version: projectEventVersion,
		Occurrence: wire.MCPOccurrence{
			EventId: "event", Name: "pr.opened", Timestamp: "2026-12-21T10:00:00Z",
			Data: map[string]wire.JSONValue{},
		},
		Routing: projectEventRouting{
			Organisation: wait.Scope.OrganisationId, Project: "other", ScopeKind: "project", Connection: "app", Topic: wait.TopicId,
		},
	}
	if err := plane.s.deliverProjectWaits(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	event.Routing.Project = wait.Scope.ProjectId
	if err := plane.s.deliverProjectWaits(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-delivered:
		if got.Scope != wait.Scope || len(got.WaitIds) != 1 || got.WaitIds[0] != "replacement" {
			t.Fatalf("delivery = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("matching wait was not told")
	}
}

func TestProjectEventAdmissionKeepsOriginalRunAndTarget(t *testing.T) {
	t.Parallel()

	plane := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	var starts atomic.Int32
	plane.asked = func(_ string, method string, params json.RawMessage) (any, bool) {
		switch method {
		case wire.CallWorkflowsStartProjectRun.Name:
			starts.Add(1)
			return controllink.AskFailure{Code: storeUnavailable, Message: "start reply lost"}, true
		case wire.CallWorkflowsProjectRunReceipt.Name:
			var lookup wire.ProjectWorkflowRunLookup
			if err := json.Unmarshal(params, &lookup); err != nil {
				return nil, false
			}
			receipt := wire.ProjectWorkflowRunReceipt{RunId: lookup.RunId, Status: wire.ProjectWorkflowRunStatusUnknown}
			if starts.Load() != 0 {
				receipt.Status = wire.ProjectWorkflowRunStatusStarted
				receipt.SessionId = new("saved-session")
			}
			return receipt, true
		default:
			return nil, false
		}
	}
	first := plane.host("FIRST-RUN-TARGET").member.Host
	second := plane.host("SECOND-RUN-TARGET").member.Host
	plane.waitFor(func() bool { return plane.s.router.Holds(first) && plane.s.router.Holds(second) }, "both run targets connected")
	const folder = "file:///project"
	joined := wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Project: "project", Name: "Project", Folder: folder}}}
	busSay[wire.MachineProjects](t, plane, first, "projects/joined", joined)
	busSay[wire.MachineProjects](t, plane, second, "projects/joined", joined)
	topic, err := plane.s.registerProjectEventRoute(t.Context(), plane.s.ownerOf(first), "project", "app", "repo")
	if err != nil {
		t.Fatal(err)
	}
	topicID := wire.VerifiedEventTopicId(topic)
	_, err = plane.s.records.ChangeProject(t.Context(), "project", func(p *records.Project) (*records.Project, error) {
		events := *p.Events
		events.Workflows = map[string]records.ProjectEventWorkflow{
			"one": {Version: "first", Triggers: map[string][]string{topic: {"pr.opened"}}},
			"two": {Version: "second", Triggers: map[string][]string{topic: {"pr.opened"}}},
		}
		p.Events = &events
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	event := projectEventRecord{
		Version: projectEventVersion,
		Routing: projectEventRouting{
			Organisation: topicID.Organisation(), Project: "project", ScopeKind: "project", Connection: "app", Topic: topicID,
		},
		Occurrence: wire.MCPOccurrence{
			EventId: "occurrence", Name: "pr.opened", Timestamp: "2026-12-21T10:00:00Z",
			Data: map[string]wire.JSONValue{},
		},
	}
	run, err := plane.s.admitProjectRun(t.Context(), &event, "one", first, folder)
	if err != nil || run.Start.RunId == "" || run.Machine != first {
		t.Fatalf("initial run = %+v, %v", run, err)
	}
	retry, err := plane.s.admitProjectRun(t.Context(), &event, "one", second, folder)
	if err != nil || retry.Start.RunId != run.Start.RunId || retry.Machine != first {
		t.Fatalf("retry changed the original run: %+v, %v", retry, err)
	}
	other, err := plane.s.admitProjectRun(t.Context(), &event, "two", second, folder)
	if err != nil || other.Start.RunId == run.Start.RunId || other.Machine != second {
		t.Fatalf("another workflow got the same claim: %+v, %v", other, err)
	}
	scope := run.Start.Scope
	lost, err := plane.s.dispatchProjectRun(t.Context(), scope, run.Start.RunId)
	if err != nil || lost.Status != wire.ProjectWorkflowRunStatusUnknown {
		t.Fatalf("expected an unknown reply after starting: %+v, %v", lost, err)
	}
	for range 2 {
		recovered, err := plane.s.dispatchProjectRun(t.Context(), scope, run.Start.RunId)
		if err != nil || recovered.Status != wire.ProjectWorkflowRunStatusStarted || deref(recovered.SessionId) != "saved-session" {
			t.Fatalf("did not recover the stored receipt: %+v, %v", recovered, err)
		}
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("dispatch asked the target to start %d times", got)
	}
}
