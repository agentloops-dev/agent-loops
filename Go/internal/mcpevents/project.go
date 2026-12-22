package mcpevents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// ProjectReferences adapts a scoped provider poll to Events Beta. The
// provider's normal poll still checks its arguments and uses its credentials.
// The adapter binds its cursor to those arguments and returns references.
type ProjectReferences struct {
	Source   Source
	List     func() map[string]any
	Scope    string
	Provider string
	Site     string
	Target   func(context.Context) (string, error)
	ScopeRef func(wire.Ref, map[string]any) (wire.Ref, bool)
}

type referenceCursor struct {
	Scope    string `json:"scope"`
	Position string `json:"position"`
}

// ReferenceInScope accepts only the reference from the selected provider, resource and topic.
func ReferenceInScope(provider, resource, topic, name string, occurrence *wire.MCPOccurrence) bool {
	if occurrence.Name != name || len(occurrence.Data) != 1 {
		return false
	}
	var value string
	if json.Unmarshal(occurrence.Data["ref"], &value) != nil {
		return false
	}
	ref, err := wire.ParseRef(value)
	canonicalTopic := strings.ToLower(topic)
	return err == nil && ref.Provider == provider && ref.Type == resource && ref.Topic == canonicalTopic
}

func (p *ProjectReferences) Describe() map[string]any {
	list := p.List()
	ref := map[string]any{"type": "string", "description": "The provider resource affected by the event."}
	payload := map[string]any{"type": "object", "properties": map[string]any{"ref": ref},
		"required": []string{"ref"}, "additionalProperties": false}
	for _, item := range list["events"].([]any) {
		event := item.(map[string]any)
		event["payloadSchema"] = payload
		event["description"] = "An occurrence for a resource that matches this subscription."
		if input, ok := event["inputSchema"].(map[string]any); ok && p.Scope != "" {
			required, _ := input["required"].([]string)
			if !slices.Contains(required, p.Scope) {
				input["required"] = append(required, p.Scope)
			}
		}
	}
	return list
}

func (p *ProjectReferences) Poll(ctx context.Context, raw json.RawMessage) (map[string]any, *Error) {
	req, bad := ParseParams(raw)
	if bad != nil {
		return nil, bad
	}
	age, bad := ReplayAgeLimit(raw)
	if bad != nil {
		return nil, bad
	}
	var args map[string]any
	decoder := json.NewDecoder(bytes.NewReader(req.Arguments))
	decoder.UseNumber()
	if len(req.Arguments) > 2048 || len(req.Arguments) != 0 && decoder.Decode(&args) != nil {
		return nil, InvalidParams("give the event's project scope and filter arguments")
	}
	if p.Scope != "" {
		if target, ok := args[p.Scope].(string); !ok || strings.TrimSpace(target) == "" {
			return nil, InvalidParams("give %s for the project subscription", p.Scope)
		}
	}
	var target string
	if p.Target != nil {
		var err error
		target, err = p.Target(ctx)
		if err != nil || target == "" {
			return nil, InvalidParams("the provider project is unavailable")
		}
	}
	scope, err := json.Marshal([]any{p.Provider, p.Site, target, req.Name, args})
	if err != nil {
		return nil, InvalidParams("give serializable subscription arguments")
	}
	tag := fmt.Sprintf("%x", sha256.Sum256(scope))
	var position string
	if !req.FirstPoll() {
		var saved referenceCursor
		if len(req.Cursor) > 64<<10 || !DecodeCursor(req.Cursor, &saved) || saved.Scope != tag || saved.Position == "" {
			return nil, RefusedCursor()
		}
		position = saved.Position
	}
	params := map[string]any{"name": req.Name, "arguments": req.Arguments, "maxEvents": req.MaxEvents}
	if position != "" {
		params["cursor"] = position
	}
	legacy, err := json.Marshal(params)
	if err != nil {
		return nil, InvalidParams("give serializable poll parameters")
	}
	answer, bad := p.Source.Poll(ctx, legacy)
	if bad != nil {
		return nil, bad
	}
	return p.projectPollAnswer(answer, tag, age)
}

func (p *ProjectReferences) projectPollAnswer(answer map[string]any, tag string, age *int64) (map[string]any, *Error) {
	items, eventsOK := answer["events"].([]any)
	position, cursorOK := answer["cursor"].(string)
	if !eventsOK || !cursorOK || position == "" {
		return nil, &Error{Code: -32603, Message: "the provider did not return a resumable poll"}
	}
	var cutoff time.Time
	if age != nil {
		// Cap before converting milliseconds to a duration.
		const history = 365 * 24 * time.Hour
		cutoff = time.Now().Add(-time.Duration(min(*age, history.Milliseconds())) * time.Millisecond)
	}
	events := make([]wire.MCPOccurrence, 0, len(items))
	for _, item := range items {
		occurrence, at, ok := p.projectReference(item)
		if !ok {
			return nil, &Error{Code: -32603, Message: "the provider did not return a reference for an occurrence"}
		}
		if !cutoff.IsZero() && at.Before(cutoff) {
			answer["truncated"] = true
			continue
		}
		events = append(events, *occurrence)
	}
	answer["events"] = events
	answer["cursor"] = EncodeCursor(referenceCursor{Scope: tag, Position: position})
	return answer, nil
}

func (p *ProjectReferences) projectReference(item any) (*wire.MCPOccurrence, time.Time, bool) {
	entry, ok := item.(map[string]any)
	if !ok {
		return nil, time.Time{}, false
	}
	id, _ := entry["eventId"].(string)
	name, _ := entry["name"].(string)
	subject, _ := entry["subject"].(string)
	stamp, _ := entry["timestamp"].(string)
	ref, refErr := wire.ParseRef(subject)
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if id == "" || name == "" || refErr != nil || ref.Provider != p.Provider || err != nil {
		return nil, time.Time{}, false
	}
	if p.ScopeRef != nil {
		ref, ok = p.ScopeRef(ref, entry)
		if !ok || ref.Check() != nil {
			return nil, time.Time{}, false
		}
	}
	refJSON, _ := json.Marshal(ref.String())
	digest := sha256.Sum256([]byte(name + "\x00" + ref.String() + "\x00" + id))
	event := &wire.MCPOccurrence{EventId: fmt.Sprintf("%s:%x", p.Provider, digest), Name: name, Timestamp: stamp,
		Data: map[string]wire.JSONValue{"ref": refJSON}}
	return event, at, true
}
