package whatsappmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var platformNumber = regexp.MustCompile(`^[0-9]{4,32}$`)
var platformMessageID = regexp.MustCompile(`^wamid\.[A-Za-z0-9_+=./-]{1,256}$`)

func ValidPlatformNumber(id string) bool { return platformNumber.MatchString(id) }

// VerifyBusinessNumber checks that the phone-number ID belongs to the
// WhatsApp Business account accessible to the local API credential.
func (m *Meta) VerifyBusinessNumber(ctx context.Context, businessAccount string) error {
	account, err := m.Account()
	if err != nil {
		return err
	}
	if !ValidPlatformNumber(businessAccount) || !ValidPlatformNumber(account.PhoneNumberID) {
		return errors.New("give the WhatsApp business account and phone-number IDs")
	}
	client := m.HTTP
	if client == nil {
		client = defaultClient
	}
	var after string
	for range 4 {
		values := url.Values{"fields": {"id"}, "limit": {"100"}}
		if after != "" {
			values.Set("after", after)
		}
		endpoint := strings.TrimRight(account.APIURL, "/") + "/" + businessAccount + "/phone_numbers?" + values.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+account.Token)
		response, err := client.Do(request)
		if err != nil {
			return errors.New("could not reach the WhatsApp Graph API")
		}
		var listed struct {
			Data   []struct{ ID string } `json:"data"`
			Paging struct {
				Cursors struct{ After string } `json:"cursors"`
				Next    string                 `json:"next"`
			} `json:"paging"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&listed)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK || decodeErr != nil {
			return errors.New("Meta could not verify the account's phone numbers")
		}
		for _, number := range listed.Data {
			if number.ID == account.PhoneNumberID {
				return nil
			}
		}
		if listed.Paging.Next == "" || listed.Paging.Cursors.After == "" || after == listed.Paging.Cursors.After {
			break
		}
		after = listed.Paging.Cursors.After
	}
	return errors.New("the token does not show that phone number in the WhatsApp Business account")
}

type PlatformMessage struct {
	Occurrence wire.MCPOccurrence
	History    Stored
}

// DecodePlatformMessages selects messages and project answers for the verified receiving number.
func DecodePlatformMessages(body []byte, businessAccount, phone string) ([]PlatformMessage, error) {
	var request webhook
	if json.Unmarshal(body, &request) != nil || request.Object != "whatsapp_business_account" {
		return nil, errors.New("invalid WhatsApp Business webhook")
	}
	var out []PlatformMessage
	for _, entry := range request.Entry {
		if entry.ID != businessAccount {
			continue
		}
		for _, change := range entry.Changes {
			if change.Field != "messages" || change.Value.Metadata.PhoneNumberID != phone {
				continue
			}
			for i := range change.Value.Messages {
				if message, ok := decodePlatformMessage(&change.Value.Messages[i], phone); ok {
					out = append(out, message)
				}
			}
		}
	}
	return out, nil
}

func decodePlatformMessage(raw *incoming, phone string) (PlatformMessage, bool) {
	seconds, err := strconv.ParseInt(raw.Timestamp, 10, 64)
	if err != nil || seconds <= 0 || time.Unix(seconds, 0).UTC().Year() > 9999 ||
		!platformMessageID.MatchString(raw.ID) || !ValidPlatformNumber(raw.From) {
		return PlatformMessage{}, false
	}
	message, ok := item(raw, nil)
	if !ok {
		return PlatformMessage{}, false
	}
	received := time.Unix(seconds, 0).UTC()
	if message.Kind == Answer {
		if message.Type != "interactive" || !wire.ValidProjectChatQuestionID(message.Question) ||
			!idRule.MatchString(message.Answer) || !platformMessageID.MatchString(message.ReplyTo) {
			return PlatformMessage{}, false
		}
		return PlatformMessage{Occurrence: wire.MCPOccurrence{
			EventId: "whatsapp:answer:" + phone + "#" + message.Question, Name: AnswerEvent, Timestamp: received.Format(time.RFC3339),
			Data: map[string]wire.JSONValue{
				"number": platformJSON(phone), "from": platformJSON(message.From.WaID), "message": platformJSON(message.ReplyTo),
				"question": platformJSON(message.Question), "answer": platformJSON(message.Answer),
			},
		}}, true
	}
	data := map[string]wire.JSONValue{
		"number": platformJSON(phone), "id": platformJSON(message.ID), "from": platformJSON(message.From.WaID),
	}
	reply := message.ReplyTo
	if !platformMessageID.MatchString(reply) {
		reply = ""
	}
	if reply != "" {
		data["replyTo"] = platformJSON(reply)
	}
	return PlatformMessage{
		Occurrence: wire.MCPOccurrence{EventId: "whatsapp:message:" + phone + "#" + message.ID,
			Name: MessageEvent, Timestamp: received.Format(time.RFC3339), Data: data},
		History: Stored{ID: message.ID, Person: message.From.WaID, Text: cutText(message.Text), ReplyTo: reply, At: received},
	}, true
}

func PlatformSender(occurrence *wire.MCPOccurrence) (wire.ChannelSender, bool) {
	if ref, ok := ProjectAnswer(occurrence, ""); ok {
		return wire.ChannelSender{Channel: Provider, Identity: ref.Sender}, true
	}
	var person string
	if occurrence.Name != MessageEvent || json.Unmarshal(occurrence.Data["from"], &person) != nil || !ValidPlatformNumber(person) {
		return wire.ChannelSender{}, false
	}
	return wire.ChannelSender{Channel: Provider, Identity: person}, true
}

func ProjectAnswer(occurrence *wire.MCPOccurrence, number string) (wire.ProjectChatAnswerReference, bool) {
	var ref wire.ProjectChatAnswerReference
	if occurrence.Name != AnswerEvent || len(occurrence.Data) != 5 {
		return ref, false
	}
	for key, out := range map[string]*string{"number": &ref.Source, "from": &ref.Sender, "message": &ref.Message, "question": &ref.Question, "answer": &ref.Option} {
		if json.Unmarshal(occurrence.Data[key], out) != nil {
			return ref, false
		}
	}
	ref.Space = ref.Sender
	ref.Provider = Provider
	return ref, (number == "" || number == ref.Source) && ValidPlatformNumber(ref.Source) && numberRule.MatchString(ref.Sender) &&
		platformMessageID.MatchString(ref.Message) && wire.ValidProjectChatQuestionID(ref.Question) &&
		idRule.MatchString(ref.Option) && occurrence.EventId == "whatsapp:answer:"+ref.Source+"#"+ref.Question
}

func StorePlatformMessage(s *Store, number string, msg *Stored) error {
	if s.Dir == "" || !ValidPlatformNumber(number) || !ValidPlatformNumber(msg.Person) ||
		!platformMessageID.MatchString(msg.ID) || msg.At.IsZero() || msg.Text == "" {
		return errors.New("give a WhatsApp inbox and a verified message for its local history")
	}
	return s.Add(number, *msg)
}

func platformJSON(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
