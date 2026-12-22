package googlechatmcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	chat "google.golang.org/api/chat/v1"
	"google.golang.org/api/googleapi"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// ProjectProvider is the connection prefix in the verified event source.
const ProjectProvider = "project-" + Provider

// This mode uses a dedicated Pub/Sub subscription for one project. Its MCP
// client presents a cursor only after accepting that batch durably.
type projectMessagePoll struct {
	mu    sync.Mutex
	space string
	boot  string
	seq   uint64
	held  *projectMessageBatch
}

type projectMessageCursor struct {
	Subscription string    `json:"subscription"`
	Space        string    `json:"space"`
	Start        time.Time `json:"start"`
	Boot         string    `json:"boot"`
	Seq          uint64    `json:"seq"`
}

type projectMessageBatch struct {
	base, cursor string
	acks         []string
	events       []wireOccurrence
	truncated    bool
}

var projectChatID = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var projectQuestionID = regexp.MustCompile(`^project-[A-Fa-f0-9]{8}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{12}$`)

const ProjectQuestionPrefix = "project-"

func IsProjectQuestionID(id string) bool { return projectQuestionID.MatchString(id) }

// ValidProjectQuestion checks the references kept by the control plane.
func ValidProjectQuestion(question, space string, thread, message *string, options []string) bool {
	if !projectQuestionID.MatchString(question) || !spaceRule.MatchString(space) ||
		thread != nil && (!threadRule.MatchString(*thread) || !strings.HasPrefix(*thread, space+"/")) ||
		message != nil && (thread == nil || !validProjectChatMessage(space, *message)) ||
		len(options) < 2 || len(options) > maxOptions {
		return false
	}
	seen := map[string]bool{}
	for _, id := range options {
		if !idRule.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *Events) UseProjectMessagePolling(space string) error {
	if !spaceRule.MatchString(space) {
		return errors.New("give the project's Google Chat space as spaces/<id>")
	}
	s.project = &projectMessagePoll{space: space, boot: time.Now().UTC().Format(time.RFC3339Nano)}
	return nil
}

func projectEventsList() map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{"events": []any{map[string]any{
		"name": MessageEvent, "title": "Google Chat project message",
		"description": "A message reference from the configured project space.",
		"delivery":    []string{"poll"},
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"space": str}, "additionalProperties": false},
		"payloadSchema": map[string]any{"type": "object", "properties": map[string]any{"space": str, "message": str, "sender": str},
			"required": []string{"space", "message", "sender"}, "additionalProperties": false},
	}}}
}

func (s *Events) pollProjectMessages(ctx context.Context, raw json.RawMessage) (map[string]any, *rpcError) {
	req, problem := mcpevents.ParseParams(raw)
	if problem != nil {
		return nil, problem
	}
	if req.Name != MessageEvent {
		return nil, mcpevents.NoEvent(req.Name, []string{MessageEvent})
	}
	maxAge, problem := mcpevents.ReplayAgeLimit(raw)
	if problem != nil {
		return nil, problem
	}
	args, problem := checkArgs(req.Name, req.Arguments)
	if problem != nil {
		return nil, problem
	}
	p := s.project
	if (args.space != "" && args.space != p.space) || args.text != nil || args.direct != nil {
		return nil, invalidParams("only the configured project space can be selected on this subscription")
	}
	account, err := s.Inbox.Google.Account()
	if err != nil {
		return nil, eventsError(err)
	}
	if err := s.Inbox.Google.VerifyProjectSpace(ctx, p.space); err != nil {
		return nil, eventsError(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if req.FirstPoll() {
		if p.held != nil {
			return nil, mcpevents.RefusedCursor()
		}
		c := projectMessageCursor{Subscription: account.Subscription, Space: p.space, Start: time.Now().UTC(), Boot: p.boot}
		return projectMessageResponse(mcpevents.EncodeCursor(c), []wireOccurrence{}, false, false), nil
	}
	var c projectMessageCursor
	var requested string
	if !mcpevents.DecodeCursor(req.Cursor, &c) || c.Subscription != account.Subscription || c.Space != p.space || c.Start.IsZero() ||
		c.Boot == "" || json.Unmarshal(req.Cursor, &requested) != nil {
		return nil, mcpevents.RefusedCursor()
	}
	if held := p.held; held != nil {
		switch requested {
		case held.base:
			return projectMessageResponse(held.cursor, held.events, true, held.truncated), nil
		case held.cursor:
			// If the ACK fails, Pub/Sub can redeliver. The client already
			// committed the previous batch and can deduplicate by event ID.
			p.held = nil
			if err := s.Inbox.Google.Ack(ctx, held.acks); err != nil {
				return nil, eventsError(err)
			}
		default:
			return nil, mcpevents.RefusedCursor()
		}
	}
	limit := req.Limit()
	pulled, err := s.Inbox.Google.Pull(ctx, limit)
	if err != nil {
		return nil, eventsError(err)
	}
	if len(pulled) == 0 {
		return projectMessageResponse(requested, []wireOccurrence{}, false, false), nil
	}
	pulled = pulled[:min(len(pulled), limit)]
	events, acks, truncated := collectProjectMessages(pulled, p.space, c.Start, maxAge)
	p.seq++
	c.Boot, c.Seq = p.boot, p.seq
	next := mcpevents.EncodeCursor(c)
	p.held = &projectMessageBatch{base: requested, cursor: next, acks: acks, events: events, truncated: truncated}
	return projectMessageResponse(next, events, true, truncated), nil
}

// VerifyProjectSpace uses Chat app authentication to check access before a poll.
func (g *Google) VerifyProjectSpace(ctx context.Context, space string) error {
	_, err := g.projectSpace(ctx, space)
	return err
}

func (g *Google) projectSpace(ctx context.Context, space string) (*chat.Space, error) {
	if !spaceRule.MatchString(space) {
		return nil, errors.New("give the project's Google Chat space as spaces/<id>")
	}
	client, _, _, err := g.services(ctx)
	if err != nil {
		return nil, err
	}
	found, err := client.Spaces.Get(space).Context(ctx).Do()
	if err != nil {
		return nil, apiError("Google Chat", err)
	}
	if found.Name != space {
		return nil, errors.New("Google Chat did not verify the project's space")
	}
	return found, nil
}

func (g *Google) projectMessage(ctx context.Context, space, name string) (*chat.Message, error) {
	if !validProjectChatMessage(space, name) {
		return nil, errors.New("give a message in the configured project space")
	}
	client, reader, _, _, err := g.clients(ctx)
	if err != nil {
		return nil, err
	}
	message, err := client.Spaces.Messages.Get(name).Context(ctx).Do()
	var refusal *googleapi.Error
	if errors.As(err, &refusal) && refusal.Code == http.StatusForbidden {
		message, err = reader.Spaces.Messages.Get(name).Context(ctx).Do()
	}
	if err != nil {
		return nil, apiError("Google Chat", err)
	}
	if message.Name != name {
		return nil, errors.New("Google Chat returned a different message")
	}
	return message, nil
}

// MatchProjectMessage applies workflow filters on the machine that runs the workflow.
// The event carries references only. Check the sender before using any fetched text.
func (g *Google) MatchProjectMessage(ctx context.Context, occurrence *wire.MCPOccurrence, space string, raw json.RawMessage) (bool, error) {
	actor, valid := ProjectMessageSender(occurrence, space)
	if !valid || space == "" {
		return false, nil
	}
	filter, problem := checkArgs(MessageEvent, raw)
	if problem != nil {
		return false, problem
	}
	if filter.space != "" && filter.space != space {
		return false, nil
	}
	item := Item{Kind: Message, Space: space}
	if filter.text != nil {
		var name string
		if err := json.Unmarshal(occurrence.Data["message"], &name); err != nil {
			return false, err
		}
		message, err := g.projectMessage(ctx, space, name)
		if err != nil {
			return false, err
		}
		if message.Sender == nil || message.Sender.Name != actor.Identity {
			return false, nil
		}
		item.Text = cmp.Or(strings.TrimSpace(message.ArgumentText), strings.TrimSpace(message.Text))
	}
	if filter.direct != nil {
		found, err := g.projectSpace(ctx, space)
		if err != nil {
			return false, err
		}
		item.SpaceType = spaceType(found.SpaceType, found.Type)
		switch item.SpaceType {
		case "DIRECT_MESSAGE", "GROUP_CHAT", "SPACE":
		default:
			return false, errors.New("Google Chat returned an unknown space type")
		}
	}
	return filter.match(&item), nil
}

func ValidProjectScope(space, subscription string) bool {
	return spaceRule.MatchString(space) && subscriptionRule.MatchString(subscription)
}

// ProjectMessageSender checks the reference before the project's actor check.
func ProjectMessageSender(occurrence *wire.MCPOccurrence, space string) (wire.ChannelSender, bool) {
	if occurrence.Name != MessageEvent || len(occurrence.Data) != 3 {
		return wire.ChannelSender{}, false
	}
	var sender, message, source string
	if json.Unmarshal(occurrence.Data["sender"], &sender) != nil || json.Unmarshal(occurrence.Data["message"], &message) != nil ||
		json.Unmarshal(occurrence.Data["space"], &source) != nil ||
		(space != "" && source != space) || !spaceRule.MatchString(source) || occurrence.EventId != "googlechat:message:"+message {
		return wire.ChannelSender{}, false
	}
	id, isUser := strings.CutPrefix(sender, "users/")
	key, inSpace := strings.CutPrefix(message, source+"/messages/")
	if !isUser || !inSpace || !projectChatID.MatchString(id) || !projectChatID.MatchString(key) {
		return wire.ChannelSender{}, false
	}
	return wire.ChannelSender{Channel: Provider, Identity: sender}, true
}

// ProjectAnswerReference contains identifiers from the card the Chat app posted.
// The control plane checks the original post and the linked respondent.
type ProjectAnswerReference struct {
	Question, Space, Message, Thread, Option, Sender string
}

func ProjectAnswer(occurrence *wire.MCPOccurrence, space string) (ProjectAnswerReference, bool) {
	var ref ProjectAnswerReference
	if occurrence.Name != AnswerEvent || len(occurrence.Data) != 6 {
		return ref, false
	}
	for key, value := range map[string]*string{
		"question": &ref.Question, "space": &ref.Space, "message": &ref.Message,
		"thread": &ref.Thread, "answer": &ref.Option, "sender": &ref.Sender,
	} {
		if json.Unmarshal(occurrence.Data[key], value) != nil {
			return ref, false
		}
	}
	sender, isUser := strings.CutPrefix(ref.Sender, "users/")
	ok := (space == "" || ref.Space == space) && occurrence.EventId == "googlechat:answer:"+ref.Question &&
		projectQuestionID.MatchString(ref.Question) && idRule.MatchString(ref.Option) &&
		validProjectChatMessage(ref.Space, ref.Message) && threadRule.MatchString(ref.Thread) &&
		strings.HasPrefix(ref.Thread, ref.Space+"/") && isUser && projectChatID.MatchString(sender)
	return ref, ok
}

func collectProjectMessages(pulled []Received, space string, start time.Time, maxAge *int64) ([]wireOccurrence, []string, bool) {
	events := make([]wireOccurrence, 0, len(pulled))
	acks := make([]string, 0, len(pulled))
	var cutoff time.Time
	if maxAge != nil {
		ms := min(*maxAge, math.MaxInt64/int64(time.Millisecond))
		cutoff = time.Now().Add(-time.Duration(ms) * time.Millisecond)
	}
	truncated := false
	for i := range pulled {
		received := &pulled[i]
		if received.AckID != "" {
			acks = append(acks, received.AckID)
		}
		if event, ok := projectMessageOccurrence(space, received); ok && (event.Name == AnswerEvent || !received.Published.Before(start)) {
			if !cutoff.IsZero() && received.Published.Before(cutoff) {
				truncated = true
			} else {
				events = append(events, event)
			}
		}
	}
	return events, acks, truncated
}

type wireOccurrence struct {
	EventID   string            `json:"eventId"`
	Name      string            `json:"name"`
	Timestamp string            `json:"timestamp"`
	Data      map[string]string `json:"data"`
}

func projectMessageResponse(cursor string, events []wireOccurrence, more, truncated bool) map[string]any {
	return map[string]any{"events": events, "cursor": cursor, "hasMore": more, "truncated": truncated, "nextPollMs": nextPollMs}
}

func projectMessageOccurrence(space string, received *Received) (wireOccurrence, bool) {
	item, ok := parse(received)
	if !ok || item.Space != space {
		return wireOccurrence{}, false
	}
	message, inSpace := strings.CutPrefix(item.Message, space+"/messages/")
	sender, isUser := strings.CutPrefix(item.From.Name, "users/")
	if !inSpace || !isUser || !projectChatID.MatchString(message) || !projectChatID.MatchString(sender) {
		return wireOccurrence{}, false
	}
	if item.Kind == Answer {
		if !projectQuestionID.MatchString(item.Question) || !threadRule.MatchString(item.Thread) ||
			!strings.HasPrefix(item.Thread, space+"/") || !idRule.MatchString(item.Answer) {
			return wireOccurrence{}, false
		}
		return wireOccurrence{
			EventID: "googlechat:answer:" + item.Question, Name: AnswerEvent, Timestamp: item.At.UTC().Format(time.RFC3339Nano),
			Data: map[string]string{"space": space, "message": item.Message, "thread": item.Thread,
				"sender": item.From.Name, "question": item.Question, "answer": item.Answer},
		}, true
	}
	return wireOccurrence{
		EventID: "googlechat:message:" + item.Message, Name: MessageEvent, Timestamp: item.At.UTC().Format(time.RFC3339Nano),
		Data: map[string]string{"space": item.Space, "message": item.Message, "sender": item.From.Name},
	}, true
}
