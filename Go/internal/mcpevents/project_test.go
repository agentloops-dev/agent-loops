package mcpevents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type referencePollFunc func(context.Context, json.RawMessage) (map[string]any, *Error)

func (f referencePollFunc) Poll(ctx context.Context, raw json.RawMessage) (map[string]any, *Error) {
	return f(ctx, raw)
}

func TestProjectReferencePollKeepsScopeAndDiscardsProviderText(t *testing.T) {
	t.Parallel()

	calls := 0
	ref := wire.Ref{Provider: "gitlab", Type: "mr", Topic: "group/repository", ID: "42"}
	source := referencePollFunc(func(_ context.Context, raw json.RawMessage) (map[string]any, *Error) {
		t.Helper()
		req, bad := ParseParams(raw)
		if bad != nil {
			t.Fatal(bad)
		}
		calls++
		switch calls {
		case 1:
			if !req.FirstPoll() {
				t.Fatal("the first request carried an upstream cursor")
			}
			return (Poller{}).Answer(nil, "upstream-before", false, false), nil
		case 2, 3:
			if string(req.Cursor) != `"upstream-before"` {
				t.Fatalf("unexpected upstream cursor: %s", req.Cursor)
			}
			event := Enveloped(map[string]any{
				"eventId": "stable-event", "name": "pr.opened", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
				"data": map[string]any{"title": "private provider text", "number": 42},
			}, ref, "key")
			return (Poller{}).Answer([]any{event}, "upstream-after", false, false), nil
		default:
			t.Fatal("the adapter sent an unexpected request to the provider")
			return nil, nil
		}
	})
	poll := ProjectReferences{Source: source, Scope: "project", Provider: "gitlab"}
	args := map[string]any{"name": "pr.opened", "arguments": map[string]string{"project": "group/repository"}}
	call := func() (map[string]any, *Error) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return poll.Poll(t.Context(), raw)
	}
	first, bad := call()
	if bad != nil || first["cursor"] == nil || first["cursor"] == "upstream-before" {
		t.Fatalf("first scoped poll: %v, %v", first, bad)
	}
	args["cursor"] = first["cursor"]
	args["arguments"] = map[string]string{"project": "group/other"}
	if _, err := call(); err == nil || calls != 1 {
		t.Fatal("another project used the saved cursor")
	}
	args["arguments"] = map[string]string{"project": "group/repository"}
	result, bad := call()
	if bad != nil {
		t.Fatal(bad)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private provider text") || strings.Contains(string(data), "stable-event") {
		t.Fatalf("the provider event was not reduced to its reference: %s, %v", data, err)
	}
	events := result["events"].([]wire.MCPOccurrence)
	if len(events) != 1 || len(events[0].Data) != 1 || string(events[0].Data["ref"]) != `"gitlab:mr:group/repository#42"` {
		t.Fatalf("incorrect message reference: %v", events)
	}
	retry, bad := call()
	if bad != nil || retry["events"].([]wire.MCPOccurrence)[0].EventId != events[0].EventId {
		t.Fatalf("retry changed the occurrence identity: %v, %v", retry, bad)
	}
}
