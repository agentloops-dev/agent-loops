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
	connector := projectMCPUse{name: "support-slack", credential: "SUPPORT_SLACK_TOKEN"}
	tool := projectToolCall{Name: "Send a message", Arguments: mustRaw(args)}
	check := wire.ConnectorActionCheck{
		Containers: []string{"C0123456789"},
		Action: wire.ConnectorActionUse{
			Operation: wire.ConnectorActionOperation{Name: "slack/send_message", Writes: true},
			Item:      new("1234567890.123456"),
		},
	}
	got := make(chan bool, 1)
	go func() { got <- d.askProjectTool(ctx, agent.ID, &connector, &tool, &check) }()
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
	const title = "Send a message in support-slack, destination C0123456789, credential SUPPORT_SLACK_TOKEN, item 1234567890.123456"
	if req.ToolCall.Title != title || deref(req.ToolCall.Kind) != string(sdk.ToolKindEdit) {
		t.Fatalf("the card did not identify the write, account and destination: %+v", req.ToolCall)
	}
	if len(req.Options) != 2 || req.Options[0].Kind != wire.PermissionOptionKindAllowOnce ||
		req.Options[1].Kind != wire.PermissionOptionKindRejectOnce {
		t.Fatalf("the card offered more than one-time approval or refusal: %+v", req.Options)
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
