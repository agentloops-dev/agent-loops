package controlplane

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectChatAnswerReplaysToItsOriginalWait(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	p.s.cfg.ProjectEventKafka = &ProjectEventKafkaConfig{}
	delivered := make(chan wire.ProjectEventDelivery, 8)
	p.told = func(_, method string, data json.RawMessage) {
		if method == wire.NotifyBusProjectDeliver.Name {
			var event wire.ProjectEventDelivery
			if json.Unmarshal(data, &event) == nil {
				delivered <- event
			}
		}
	}
	host := p.host("CHAT-QUESTION").member.Host
	const project, connector, space = "chat-questions", "support", "spaces/AAAA"
	ctx := t.Context()
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
		Folders: []wire.JoinedFolder{{Project: project, Name: "Chat", Folder: "file:///chat"}},
	})
	owner := p.s.ownerOf(host)
	configured, err := p.s.methods.setProjectConnector(ctx, wire.ProjectConnectorSet{Project: project, Name: connector,
		Definition: &wire.ProjectConnectorDefinition{Kind: googlechatmcp.Provider, Endpoint: space, UserSecret: "CHAT_KEY",
			Subscription: new("projects/agents-chat/subscriptions/chat-questions")}}, owner, false)
	if err != nil || len(configured.Connectors) != 1 {
		t.Fatalf("set connector: %+v, %v", configured, err)
	}
	entry := configured.Connectors[0]
	topic := *entry.TopicId
	scope := wire.ProjectDeliveryScope{ProjectId: project, OrganisationId: topic.Organisation()}
	question := wire.ProjectChatQuestionWait{ID: wire.ProjectChatQuestionPrefix + records.NewUUID(), Session: wire.UUID(records.NewUUID())}
	thread, msg := space+"/threads/original", space+"/messages/question"
	post := wire.ProjectChatQuestionPost{Scope: scope, TopicId: topic, Connector: connector, Provider: googlechatmcp.Provider, Revision: entry.Revision,
		Question: question, Caller: wire.ConnectorActionUse{Kind: "session", ID: string(question.Session)},
		Space: space, Thread: &thread, Options: []string{"yes", "no"}}
	if err := p.s.postProjectChatQuestion(ctx, host, &post); err == nil {
		t.Fatal("a session without a grant reserved a question")
	}
	dest := projectGoogleChatDestination(p.s.records.Project(project), connector)
	dest.Target.Item = &thread
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: connector, Connection: dest.Connection, Revision: entry.Revision,
		Target: dest.Target, Operation: wire.ConnectorActionOperation{Name: googlechatmcp.ProjectAskThread, Writes: true},
		Caller: wire.ConnectorActionCaller{Scope: scope, Kind: "session", ID: string(question.Session), Person: owner},
		Level:  wire.ConnectorToolLevelAllow}
	if _, err := p.s.setProjectActionGrant(ctx, owner, &wire.ConnectorActionGrantSet{Project: project, ID: grant.ID, Grant: &grant}); err != nil {
		t.Fatal(err)
	}
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)
	linked, err := records.Encode(linkRecord{Channel: googlechatmcp.Provider, Identity: "users/123", User: owner, ApprovedBy: owner, ApprovedAt: records.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.cfg.Store.Put(ctx, linkKey(googlechatmcp.Provider, "users/123"), linked, store.Absent); err != nil {
		t.Fatal(err)
	}
	answerProjectChatQuestion(t, p, &post, dest.Connection, msg)
	post.Message = &msg
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)

	wait := wire.ProjectEventWait{Scope: scope, TopicId: topic, Name: googlechatmcp.AnswerEvent, WaitId: "other",
		ChatQuestion: &wire.ProjectChatQuestionWait{ID: question.ID, Session: wire.UUID(records.NewUUID())}}
	sub := busSay[wire.BusSubscribed](t, p, host, wire.CallBusProjectSubscribe.Name, wire.ProjectEventSubscribe{Waits: []wire.ProjectEventWait{wait}})
	if sub.Count != 0 {
		t.Fatal("another session claimed this question")
	}
	wait.WaitId, wait.ChatQuestion = "original", &question
	broad := wire.ProjectEventWait{Scope: scope, TopicId: topic, Name: "question.*", WaitId: "broad"}
	busSay[wire.BusSubscribed](t, p, host, wire.CallBusProjectSubscribe.Name, wire.ProjectEventSubscribe{Waits: []wire.ProjectEventWait{wait, broad}})
	select {
	case got := <-delivered:
		if len(got.WaitIds) != 1 || got.WaitIds[0] != "original" || string(got.Occurrence.Data["answer"]) != `"yes"` {
			t.Fatalf("the early answer went to the wrong wait: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the original wait did not receive the early answer")
	}
	wait.WaitId = "replacement"
	sub = busSay[wire.BusSubscribed](t, p, host, wire.CallBusProjectSubscribe.Name, wire.ProjectEventSubscribe{Waits: []wire.ProjectEventWait{wait}})
	if sub.Count != 0 {
		t.Fatal("a replacement wait claimed the original answer")
	}
}

func answerProjectChatQuestion(t *testing.T, p *plane, post *wire.ProjectChatQuestionPost, connection, message string) {
	t.Helper()
	event := projectEventRecord{Version: projectEventVersion, Routing: projectEventRouting{Organisation: post.Scope.OrganisationId,
		Project: post.Scope.ProjectId, ScopeKind: "project", Connection: connection, Topic: post.TopicId},
		Occurrence: wire.MCPOccurrence{EventId: "googlechat:answer:" + post.Question.ID, Name: googlechatmcp.AnswerEvent,
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Data: map[string]json.RawMessage{
				"sender": []byte(`"users/456"`), "space": []byte(mustMarshal(post.Space)), "thread": []byte(mustMarshal(*post.Thread)),
				"question": []byte(mustMarshal(post.Question.ID)), "answer": []byte(`"yes"`), "message": []byte(mustMarshal(message)),
			}}}
	if err := p.s.processProjectKafkaEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	q := p.s.records.Project(post.Scope.ProjectId).Events.ChatQuestions[post.Question.ID]
	if q.Answer != nil {
		t.Fatal("an unlinked sender answered the question")
	}
	event.Occurrence.Data["sender"] = []byte(`"users/123"`)
	event.Occurrence.Data["thread"] = []byte(mustMarshal(post.Space + "/threads/foreign"))
	if err := p.s.processProjectKafkaEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
	q = p.s.records.Project(post.Scope.ProjectId).Events.ChatQuestions[post.Question.ID]
	if q.Answer != nil {
		t.Fatal("an answer from another thread was accepted")
	}
	event.Occurrence.Data["thread"] = []byte(mustMarshal(*post.Thread))
	if err := p.s.processProjectKafkaEvent(t.Context(), &event); err != nil {
		t.Fatal(err)
	}
}
