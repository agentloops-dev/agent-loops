package agentsd

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectConnectorAskRequiresAnAnswerToTheExactCall(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	agent := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.RuntimeID = "cursor"
		a.ClientPermission = new(wire.ClientPermissionModeAlwaysApprove)
	})
	if !d.agentAlwaysApproves(&agent) {
		t.Fatal("the session should use Always Approve")
	}
	l := d.live(agent.ID)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	args := map[string]string{"text": "exact `text`"}
	got := make(chan bool, 1)
	go func() { got <- l.askConnectorCall(ctx, "Send a message in support", sdk.ToolKindEdit, args) }()
	var req wire.PermissionRequest
	waitFor(t, "a connector approval card", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, pending := range l.pending {
			req = pending.req
		}
		return req.ID != ""
	})
	var raw map[string]string
	if err := json.Unmarshal(req.ToolCall.RawInput, &raw); err != nil || raw["text"] != args["text"] {
		t.Fatalf("the card did not retain the exact call: %s, %v", req.ToolCall.RawInput, err)
	}
	content := req.ToolCall.Content
	if len(content) != 1 || content[0].Content == nil || deref(content[0].Content.Text) != "```json\n{\n  \"text\": \"exact \\u0060text\\u0060\"\n}\n```" {
		t.Fatalf("the card did not show the proposed payload: %+v", content)
	}
	if l.answerAs(req.ID, "allow", &permissionAnswerer{agent: "lead"}) {
		t.Fatal("a session approved a person-only connector action")
	}
	if !l.answer(req.ID, "allow") || !<-got {
		t.Fatal("the person's approval did not allow the call")
	}
	if l.answer(req.ID, "allow") {
		t.Fatal("the approval survived the call")
	}
}
