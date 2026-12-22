package googlechatmcp

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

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
	if !spaceRule.MatchString(space) {
		return errors.New("give the project's Google Chat space as spaces/<id>")
	}
	client, _, _, err := g.services(ctx)
	if err != nil {
		return err
	}
	found, err := client.Spaces.Get(space).Context(ctx).Do()
	if err != nil {
		return apiError("Google Chat", err)
	}
	if found.Name != space {
		return errors.New("Google Chat did not verify the project's space")
	}
	return nil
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
		if received.Published.Before(start) {
			continue
		}
		if event, ok := projectMessageOccurrence(space, received); ok {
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
	if !ok || item.Kind != Message || item.Space != space {
		return wireOccurrence{}, false
	}
	message, inSpace := strings.CutPrefix(item.Message, space+"/messages/")
	sender, isUser := strings.CutPrefix(item.From.Name, "users/")
	if !inSpace || !isUser || !projectChatID.MatchString(message) || !projectChatID.MatchString(sender) {
		return wireOccurrence{}, false
	}
	return wireOccurrence{
		EventID: "googlechat:message:" + item.Message, Name: MessageEvent, Timestamp: item.At.UTC().Format(time.RFC3339Nano),
		Data: map[string]string{"space": item.Space, "message": item.Message, "sender": item.From.Name},
	}, true
}
