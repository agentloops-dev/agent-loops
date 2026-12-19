package mcpevents

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/apicalls"
)

// Each events/poll answer carries what the forge last said of its rate limits (#6179).
func TestPollAnswerCarriesTheBudgets(t *testing.T) {
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f := &Front{Events: &callers{}, Budgets: func() []apicalls.Budget {
		return []apicalls.Budget{
			{Resource: "graphql", Limit: 5000, Remaining: 900, Reset: at.Add(12 * time.Minute), At: at},
			{Resource: "core", Limit: 5000, Remaining: 4210, At: at},
		}
	}}
	line := f.answer(context.Background(), &message{ID: json.RawMessage(`7`), Method: "events/poll", Params: json.RawMessage(`{"name":"pr.blocked"}`)})
	var reply struct {
		Result struct {
			Events  []any `json:"events"`
			Budgets []struct {
				Resource         string
				Limit, Remaining int
				ResetAt, At      *string
			} `json:"budgets"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		t.Fatal(err)
	}
	b := reply.Result.Budgets
	if len(b) != 2 || b[0].Resource != "graphql" || b[0].Remaining != 900 || b[0].Limit != 5000 {
		t.Fatalf("budgets %s", line)
	}
	if b[0].ResetAt == nil || *b[0].ResetAt != "2026-12-05T10:12:00Z" || b[0].At == nil || *b[0].At != "2026-12-05T10:00:00Z" {
		t.Fatalf("times %s", line)
	}
	if b[1].ResetAt != nil {
		t.Fatalf("a reset the forge did not say: %s", line)
	}

	f.Budgets = func() []apicalls.Budget { return nil }
	line = f.answer(context.Background(), &message{ID: json.RawMessage(`8`), Method: "events/poll", Params: json.RawMessage(`{}`)})
	var bare map[string]map[string]any
	_ = json.Unmarshal(line, &bare)
	if _, ok := bare["result"]["budgets"]; ok {
		t.Fatalf("no budgets is no field: %s", line)
	}
}
