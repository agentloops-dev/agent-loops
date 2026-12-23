//go:build live

package whatsappmcp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The WhatsApp project route on a real Meta business number (#10350, spec task T032), run by
// hand, never by CI:
//
//	AGENTS_LIVE_WHATSAPP_TOKEN=… AGENTS_LIVE_WHATSAPP_BUSINESS=<WABA id> \
//	AGENTS_LIVE_WHATSAPP_NUMBER=<phone-number id> AGENTS_LIVE_WHATSAPP_APP_SECRET=… \
//	[AGENTS_LIVE_WHATSAPP_TO=<recipient wa id, on the test number's list>] \
//	go test -tags live -run WhatsAppProjectRouteLive -v ./internal/whatsappmcp/
//
// It skips when a required variable is not set. With TO set it also sends one text and one
// button message to that person, and checks that the quoted answer refers to the sent message.
// Tokens never reach a log.

func liveEnv(t *testing.T, names ...string) []string {
	t.Helper()
	out := make([]string, len(names))
	for i, name := range names {
		if out[i] = os.Getenv(name); out[i] == "" {
			t.Skipf("%s is not set: no real WhatsApp business number", name)
		}
	}
	return out
}

func TestWhatsAppProjectRouteLive(t *testing.T) {
	env := liveEnv(t, "AGENTS_LIVE_WHATSAPP_TOKEN", "AGENTS_LIVE_WHATSAPP_BUSINESS", "AGENTS_LIVE_WHATSAPP_NUMBER", "AGENTS_LIVE_WHATSAPP_APP_SECRET")
	token, business, number, secret := env[0], env[1], env[2], env[3]
	meta := &Meta{Account: func() (Account, error) {
		return Account{Token: token, PhoneNumberID: number, AppSecret: secret, VerifyToken: "unused", APIURL: DefaultAPIURL}, nil
	}}
	ctx := t.Context()

	// The route registers only a number that the token shows in the business account.
	if err := meta.VerifyBusinessNumber(ctx, business); err != nil {
		t.Fatalf("verify the number: %v", err)
	}
	if err := meta.VerifyBusinessNumber(ctx, "1"+business); err == nil {
		t.Fatal("verified the number in a business account the token cannot see")
	}

	// A signed webhook is the app secret's HMAC; routing is by the receiving number's id.
	now := strconv.FormatInt(time.Now().Unix(), 10)
	body := liveWebhook(business, number, map[string]any{
		"id": "wamid.LIVE" + now, "type": "text", "from": "15551234567", "timestamp": now, "text": map[string]string{"body": "hello"},
	})
	if !signed(body, "sha256="+hmacHex(body, secret), secret) || signed(body, "sha256="+hmacHex(body, secret+"x"), secret) {
		t.Fatal("the signature check does not match the app secret")
	}
	found, err := DecodePlatformMessages(body, business, number)
	if err != nil || len(found) != 1 || found[0].Occurrence.Name != MessageEvent {
		t.Fatalf("route by receiving number: %+v, %v", found, err)
	}
	if other, _ := DecodePlatformMessages(body, business, number+"0"); len(other) != 0 {
		t.Fatal("a message for one number was routed to another")
	}
	if other, _ := DecodePlatformMessages(body, "1"+business, number); len(other) != 0 {
		t.Fatal("a message for one business account was routed to another")
	}

	to := os.Getenv("AGENTS_LIVE_WHATSAPP_TO")
	if to == "" {
		t.Log("AGENTS_LIVE_WHATSAPP_TO is not set: skipped the send and button answer")
		return
	}
	question := wire.ProjectChatQuestionPrefix + "7F8CC020-EDC6-4BC1-9D85-1FFD6FF8B944"
	id, err := meta.Send(ctx, map[string]any{"to": to, "type": "interactive", "interactive": map[string]any{
		"type": "button", "body": map[string]string{"text": "Agent Loops live check: press Yes"},
		"action": map[string]any{"buttons": []map[string]any{{"type": "reply", "reply": map[string]string{"id": optionID(question, "yes"), "title": "Yes"}}}},
	}})
	if err != nil || !platformMessageID.MatchString(id) {
		t.Fatalf("send the button message: %q, %v", id, err)
	}
	t.Logf("sent %s: press Yes on the phone, then run the answer step", id)

	// What Meta sends when the person presses the button quotes the sent message.
	answer := liveWebhook(business, number, map[string]any{
		"id": "wamid.LIVEANS" + now, "type": "interactive", "from": to, "timestamp": now, "context": map[string]string{"id": id},
		"interactive": map[string]any{"type": "button_reply", "button_reply": map[string]string{"id": optionID(question, "yes"), "title": "Yes"}},
	})
	got, err := DecodePlatformMessages(answer, business, number)
	if err != nil || len(got) != 1 {
		t.Fatalf("decode the answer: %+v, %v", got, err)
	}
	ref, ok := ProjectAnswer(&got[0].Occurrence, number)
	if !ok || ref.Message != id || ref.Question != question || ref.Option != "yes" {
		t.Fatalf("the answer does not refer to the original message: %+v", ref)
	}
}

func liveWebhook(business, number string, message map[string]any) []byte {
	body, _ := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{map[string]any{
		"id": business, "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
			"messaging_product": "whatsapp", "metadata": map[string]string{"phone_number_id": number, "display_phone_number": "15550000000"},
			"messages": []any{message},
		}}},
	}}})
	return body
}

func hmacHex(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return fmt.Sprintf("%x", mac.Sum(nil))
}
