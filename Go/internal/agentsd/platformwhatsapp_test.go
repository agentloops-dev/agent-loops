package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectWhatsAppMessageRemainsReadableOnReceiver(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.PersonalHome = t.TempDir()
	history := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(d.PersonalHome, ".agents-secrets"), 0o700))
	must(t, os.WriteFile(filepath.Join(d.PersonalHome, ".agents-secrets", "secrets.env"),
		[]byte("WHATSAPP_PHONE_NUMBER_ID=48123\nWHATSAPP_STORE_DIR="+history+"\n"), 0o600))
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(t.TempDir()), "project": "p-whatsapp"})
	const topic = "urn:agentloops:topic:org:inbox"
	d.SetControlCapabilities(func() []string { return []string{wire.CapConnectorsWhatsappPlatform1} })
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallConnectorsWhatsAppPlatformAccess.Name:
			if params.(wire.WhatsAppPlatformAccess).TopicId != topic {
				return nil, errors.New("topic revoked")
			}
		}
		return mustRaw(wire.Empty{}), nil
	})
	delivery := wire.WhatsAppProjectMessage{
		ProjectId: "p-whatsapp", TopicId: topic, PhoneNumber: "48123", MessageId: "wamid.original",
		Person: "15550001234", Text: "Text for the local history", ReceivedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for range 2 {
		if err := d.keepWhatsAppProjectMessage(&delivery); err != nil {
			t.Fatal(err)
		}
	}
	messages := &whatsappmcp.Store{Dir: history}
	kept, err := messages.Messages("48123")
	if err != nil || len(kept) != 1 || kept[0].Text != delivery.Text {
		t.Fatalf("the standard WhatsApp history could not read the message: %+v, %v", kept, err)
	}
	d.platformReads.self = "h-1"
	d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-1", 1, nil }
	start := wire.ProjectWorkflowStart{
		Scope: wire.ProjectDeliveryScope{ProjectId: delivery.ProjectId},
		Event: wire.ProjectEventDelivery{
			Source: wire.ProjectEventSource{TopicId: topic},
			Occurrence: wire.MCPOccurrence{Data: map[string]wire.JSONValue{
				"number": mustRaw(delivery.PhoneNumber), "id": mustRaw(delivery.MessageId), "from": mustRaw(delivery.Person),
			}},
		},
	}
	trigger := mcpTrigger{event: whatsappmcp.MessageEvent, arguments: map[string]json.RawMessage{
		"text": mustRaw("text for *"), "space": mustRaw(delivery.Person), "direct": mustRaw(true),
	}}
	if match, err := d.projectWhatsAppFilter(&start, trigger); err != nil || !match {
		t.Fatalf("the saved message did not match: %v, %v", match, err)
	}
	trigger.arguments["text"] = mustRaw("other text *")
	if match, err := d.projectWhatsAppFilter(&start, trigger); err != nil || match {
		t.Fatalf("a different text pattern matched: %v, %v", match, err)
	}
	start.Event.Occurrence.Data["id"] = mustRaw("wamid.absent")
	if match, err := d.projectWhatsAppFilter(&start, trigger); err == nil || match {
		t.Fatalf("missing history was treated as a filter result: %v, %v", match, err)
	}
	// A machine that is not the leader does not filter on text it does not keep (#10630).
	start.Event.Occurrence.Data["id"] = mustRaw(delivery.MessageId)
	d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-2", 1, nil }
	if match, err := d.projectWhatsAppFilter(&start, trigger); err == nil || match {
		t.Fatalf("a machine that is not the leader filtered on its history: %v, %v", match, err)
	}
	delivery.TopicId, delivery.MessageId = "urn:agentloops:topic:org:revoked", "wamid.revoked"
	if err := d.keepWhatsAppProjectMessage(&delivery); err == nil {
		t.Fatal("the receiver kept a message for a revoked route")
	}
}

// #10630: the leader answers read_messages from the history it keeps; a machine that does not keep
// it reports no credential, and a connector of any name is read by the WhatsApp reader.
func TestTheLeaderReadsAProjectsWhatsAppHistoryAndOthersReportNoCredential(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.PersonalHome = t.TempDir()
	history := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(d.PersonalHome, ".agents-secrets"), 0o700))
	must(t, os.WriteFile(filepath.Join(d.PersonalHome, ".agents-secrets", "secrets.env"),
		[]byte("WHATSAPP_PHONE_NUMBER_ID=48123\nWHATSAPP_STORE_DIR="+history+"\n"), 0o600))
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(t.TempDir()), "project": "p-whatsapp"})
	const topic = "urn:agentloops:topic:org:inbox"
	leader := true
	d.SetControlCapabilities(func() []string {
		return []string{wire.CapConnectorsWhatsappPlatform1, wire.CapProjectsConnectors1}
	})
	d.SetControlAsk(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsConnectors.Name:
			id := wire.VerifiedEventTopicId(topic)
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{{
				Name: "support-inbox", Definition: wire.ProjectConnectorDefinition{Kind: whatsappmcp.Provider, Endpoint: "1234567890/48123"}, TopicId: &id,
			}}}), nil
		case wire.CallConnectorsWhatsAppPlatformAccess.Name:
			if !leader {
				return nil, errors.New("not the leader")
			}
		}
		return mustRaw(wire.Empty{}), nil
	})
	must(t, d.keepWhatsAppProjectMessage(&wire.WhatsAppProjectMessage{
		ProjectId: "p-whatsapp", TopicId: topic, PhoneNumber: "48123", MessageId: "wamid.one",
		Person: "15550001234", Text: "hello from the leader's history", ReceivedAt: time.Now().UTC().Format(time.RFC3339),
	}))
	if d.platformReaderFor("p-whatsapp", "support-inbox") == nil {
		t.Fatal("a WhatsApp connector with its own name has no reader")
	}
	ctx := withPlatformScope(t.Context(), "p-whatsapp", "support-inbox")
	got, err := d.whatsAppLeaderRead(ctx, whatsappmcp.ProjectReadMessages, mustRaw(map[string]string{"conversation": "15550001234"}))
	if err != nil || !strings.Contains(string(got), "hello from the leader's history") {
		t.Fatalf("the leader did not read its history: %s, %v", got, err)
	}
	if _, err := d.whatsAppLeaderRead(ctx, whatsappmcp.ProjectReadMessages, mustRaw(map[string]string{})); err == nil {
		t.Fatal("a read with no conversation was answered")
	}
	leader = false
	if _, err := d.whatsAppLeaderRead(ctx, whatsappmcp.ProjectReadMessages, mustRaw(map[string]string{"conversation": "15550001234"})); !errors.Is(err, ErrNoPlatformCredential) {
		t.Fatalf("a machine without the history did not report no credential: %v", err)
	}
}

// #10631: the leader answers a project's Slack read_messages with its own bot token; a machine
// without the secret reports no credential, and the token is never in the answer.
func TestTheLeaderReadsAProjectsSlackChannelAndOthersReportNoCredential(t *testing.T) {
	t.Parallel()

	slack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer xoxb-leader" && r.PostFormValue("token") != "xoxb-leader" {
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid_auth"}`))
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/api/") {
		case "auth.test":
			_, _ = w.Write([]byte(`{"ok":true,"team_id":"T1","bot_id":"B1","user_id":"UBOT"}`))
		case "bots.info":
			_, _ = w.Write([]byte(`{"ok":true,"bot":{"id":"B1","app_id":"A1"}}`))
		case "conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C1","is_member":true}}`))
		case "conversations.history":
			_, _ = w.Write([]byte(`{"ok":true,"has_more":false,"messages":[{"ts":"1762300000.000100","user":"U2","text":"hello from the leader's Slack"}]}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer slack.Close()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.PersonalHome = t.TempDir()
	d.platformReads.slackAPI = slack.URL + "/api/"
	must(t, os.MkdirAll(filepath.Join(d.PersonalHome, ".agents-secrets"), 0o700))
	secrets := filepath.Join(d.PersonalHome, ".agents-secrets", "secrets.env")
	must(t, os.WriteFile(secrets, []byte("SLACK_LEADER_BOT=xoxb-leader\n"), 0o600))
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(t.TempDir()), "project": "p-slack"})
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1} })
	botName := "SLACK_LEADER_BOT"
	d.SetControlAsk(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == wire.CallProjectsConnectors.Name {
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{{
				Name: "team-chat", Definition: wire.ProjectConnectorDefinition{Kind: slackmcp.Provider, Endpoint: "T1/C1/A1/B1", UserSecret: botName},
			}}}), nil
		}
		return mustRaw(wire.Empty{}), nil
	})
	if d.platformReaderFor("p-slack", "team-chat") == nil {
		t.Fatal("a Slack connector with its own name has no reader")
	}
	ctx := withPlatformScope(t.Context(), "p-slack", "team-chat")
	got, err := d.slackLeaderRead(ctx, slackmcp.ProjectReadMessages, mustRaw(map[string]string{"conversation": "C1"}))
	if err != nil || !strings.Contains(string(got), "hello from the leader's Slack") || strings.Contains(string(got), "xoxb-leader") {
		t.Fatalf("the leader did not read its channel: %s, %v", got, err)
	}
	if _, err := d.slackLeaderRead(ctx, slackmcp.ProjectReadMessages, mustRaw(map[string]string{"conversation": "C2"})); err == nil {
		t.Fatal("a channel outside the project was read")
	}
	if _, err := d.slackLeaderRead(ctx, "slack/send_message", mustRaw(map[string]string{})); err == nil {
		t.Fatal("a write was answered as a read")
	}
	// A machine whose secret is not set has no credential: no other token is borrowed.
	must(t, os.WriteFile(secrets, []byte("OTHER=1\n"), 0o600))
	if _, err := d.slackLeaderRead(ctx, slackmcp.ProjectReadMessages, mustRaw(map[string]string{"conversation": "C1"})); !errors.Is(err, ErrNoPlatformCredential) {
		t.Fatalf("a machine without the token did not report no credential: %v", err)
	}
}
