package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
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
	delivery.TopicId, delivery.MessageId = "urn:agentloops:topic:org:revoked", "wamid.revoked"
	if err := d.keepWhatsAppProjectMessage(&delivery); err == nil {
		t.Fatal("the receiver kept a message for a revoked route")
	}
}
