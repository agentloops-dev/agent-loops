package googlechatmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectChatAnswerPollKeepsAnEarlyReferenceWithoutLabels(t *testing.T) {
	t.Parallel()
	const space = "spaces/AAA"
	const question = "project-7F8CC020-EDC6-4BC1-9D85-1FFD6FF8B944"
	now := time.Now()
	click := chatEvent("CARD_CLICKED", space, "SPACE", map[string]any{"name": "users/123", "type": "HUMAN"}, map[string]any{
		"message": map[string]any{"name": space + "/messages/card", "thread": map[string]string{"name": space + "/threads/one"}},
		"common": map[string]any{"invokedFunction": answerFunction, "parameters": map[string]string{
			"question": question, "answer": "yes", "label": "Private choice label",
		}},
	})
	raw, err := json.Marshal(click)
	if err != nil {
		t.Fatal(err)
	}
	events, acks, _ := collectProjectMessages([]Received{{ID: "card", AckID: "ack", Published: now, Data: raw}}, space, now.Add(time.Second), nil)
	if len(events) != 1 || len(acks) != 1 || events[0].Name != AnswerEvent || events[0].Data["question"] != question {
		t.Fatalf("the first poll lost the answer reference: %+v", events)
	}
	event, err := json.Marshal(events[0])
	if err != nil || strings.Contains(string(event), "Private choice label") {
		t.Fatalf("the poll carried a private choice label: %s, %v", event, err)
	}
}

func TestProjectChatFiltersCheckMessageAndSpaceLocally(t *testing.T) {
	t.Parallel()
	const space = "spaces/AAA"
	const name = space + "/messages/one"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/" + name:
			fakeAnswer(w, map[string]any{
				"name": name, "text": "@app Start build", "argumentText": "Start build",
				"sender": map[string]string{"name": "users/123"},
			})
		case "/v1/" + space:
			fakeAnswer(w, map[string]string{"name": space, "spaceType": "SPACE"})
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	g := &Google{Account: func() (Account, error) {
		return Account{ChatURL: server.URL + "/", PubSubURL: server.URL + "/"}, nil
	}}
	for _, tc := range []struct {
		name, sender, filters string
		match                 bool
	}{
		{"match", "users/123", `{"space":"spaces/AAA","text":"start *","direct":false}`, true},
		{"other space", "users/123", `{"space":"spaces/BBB"}`, false},
		{"wrong sender", "users/456", `{"text":"start *"}`, false},
		{"space is not direct", "users/123", `{"direct":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			occurrence := wire.MCPOccurrence{EventId: "googlechat:message:" + name, Name: MessageEvent,
				Data: map[string]json.RawMessage{
					"space": json.RawMessage(`"spaces/AAA"`), "message": json.RawMessage(`"spaces/AAA/messages/one"`),
					"sender": json.RawMessage(`"` + tc.sender + `"`),
				}}
			match, err := g.MatchProjectMessage(t.Context(), &occurrence, space, json.RawMessage(tc.filters))
			if err != nil || match != tc.match {
				t.Fatalf("match = %t, error = %v, want %t", match, err, tc.match)
			}
		})
	}
}

func TestProjectChatPollAcknowledgesOnlyTheCommittedCursor(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pubsub := newFakeGoogle(t)
	events := &Events{Inbox: NewInbox(pubsub.google(), nil), Context: ctx}
	if err := events.UseProjectMessagePolling("spaces/AAA"); err != nil {
		t.Fatal(err)
	}
	front := NewFront("test", events, NewServer("test", events))
	read, output := io.Pipe()
	input, write := io.Pipe()
	go func() { _ = front.Serve(ctx, input, output); _ = output.Close() }()
	defer write.Close()
	client := &frontClient{t: t, out: write, lines: bufio.NewScanner(read)}
	meta := mcpevents.BetaRequestMeta()
	describe := client.call(1, "events/list", map[string]any{"_meta": meta})
	list := describe["result"].(map[string]any)
	if list["resultType"] != "complete" || len(list["events"].([]any)) != 1 {
		t.Fatalf("the project connector declares: %v", describe)
	}
	base := map[string]any{"_meta": meta, "name": MessageEvent, "arguments": map[string]string{"space": "spaces/AAA"}}
	result := func(id int) map[string]any {
		t.Helper()
		reply := client.call(id, "events/poll", base)
		body, ok := reply["result"].(map[string]any)
		if !ok {
			t.Fatalf("project poll: %v", reply)
		}
		return body
	}
	first := result(2)
	if len(first["events"].([]any)) != 0 || first["cursor"] == nil {
		t.Fatalf("initial cursor: %v", first)
	}
	sender := map[string]any{"name": "users/123", "displayName": "Private profile", "type": "HUMAN"}
	message := func(space, name string) map[string]any {
		return chatEvent("MESSAGE", space, "SPACE", sender, map[string]any{"message": map[string]any{
			"name": space + "/messages/" + name, "text": "Private message text",
		}})
	}
	main := pubsub.send(message("spaces/AAA", "matching"))
	other := pubsub.send(message("spaces/BBB", "foreign"))
	base["cursor"] = first["cursor"]
	base["arguments"] = map[string]string{"space": "spaces/BBB"}
	if foreign := client.call(6, "events/poll", base); foreign["error"] == nil {
		t.Fatal("the project connector accepted a different space")
	}
	base["arguments"] = map[string]string{"space": "spaces/AAA"}
	next := result(3)
	pulled := next["events"].([]any)
	if len(pulled) != 1 {
		t.Fatalf("the poll did not restrict the space: %v", pulled)
	}
	event := pulled[0].(map[string]any)
	if event["eventId"] != "googlechat:message:spaces/AAA/messages/matching" ||
		!reflect.DeepEqual(event["data"], map[string]any{"space": "spaces/AAA", "message": "spaces/AAA/messages/matching", "sender": "users/123"}) {
		t.Fatalf("the poll did not return only a message reference: %v", event)
	}
	if again := result(4); !reflect.DeepEqual(again, next) {
		t.Fatalf("an uncommitted poll did not replay its batch: %v", again)
	}
	if acked, _, _ := pubsub.snapshot(); len(acked) != 0 {
		t.Fatalf("Pub/Sub was acknowledged before the cursor advanced: %v", acked)
	}
	base["cursor"] = next["cursor"]
	if confirmed := result(5); len(confirmed["events"].([]any)) != 0 {
		t.Fatalf("the next poll still had events: %v", confirmed)
	}
	if acked, _, _ := pubsub.snapshot(); !reflect.DeepEqual(acked, []string{"ack-" + main, "ack-" + other}) {
		t.Fatalf("Pub/Sub acknowledgement after cursor advance: %v", acked)
	}
	// Pub/Sub can redeliver after the first process exits. The provider
	// reference must have the same occurrence ID on the next process.
	restarted := &Events{Inbox: NewInbox(pubsub.google(), nil), Context: ctx}
	if err := restarted.UseProjectMessagePolling("spaces/AAA"); err != nil {
		t.Fatal(err)
	}
	pubsub.send(message("spaces/AAA", "matching"))
	raw, _ := json.Marshal(base)
	replay, problem := restarted.pollProjectMessages(ctx, raw)
	if problem != nil {
		t.Fatal(problem)
	}
	if returned := replay["events"].([]wireOccurrence); len(returned) != 1 || returned[0].EventID != event["eventId"] {
		t.Fatalf("the replay changed the message identity: %v", returned)
	}
}
