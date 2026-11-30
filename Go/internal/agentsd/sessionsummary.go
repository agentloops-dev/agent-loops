package agentsd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const summaryFlag = "flag:session-summary"
const summaryTextLimit = 600

// summaryTurn binds each recap to the prompt that supplied its turn ID.
type summaryTurn struct {
	mu sync.Mutex
	id wire.UUID
}

func (l *live) beginSummaryTurn(id wire.UUID) {
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	l.summary.id = id
}

func (d *Daemon) updateSessionSummary(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	turn := wire.UUID(argString(args, "turn"))
	text := cleanSummary(argString(args, "text"))
	if turn == "" || text == "" {
		return "", Invalid("A recap needs its turn ID and text.")
	}
	l := d.live(id)
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	if l.summary.id != turn || !d.flagOn(summaryFlag) {
		return "", Invalid("This turn cannot update the summary.")
	}
	saved := d.changeAgent(id, false, func(a *wire.Agent) {
		a.Summary = &wire.SessionSummary{Text: text, At: new(now()), ThroughTurn: &turn, State: wire.SessionSummaryStateWritten}
	})
	if saved == nil {
		return "", &Error{Code: wire.FailureCouldNotSave, Message: "The recap could not be saved."}
	}
	return "Summary saved.", nil
}

func (d *Daemon) summarise(r wire.AgentRequest) (wire.SessionSummary, error) {
	a := d.Store.Agent(r.AgentID)
	if a == nil {
		return wire.SessionSummary{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
	}
	if a.Summary != nil {
		return *a.Summary, nil
	}
	return wire.SessionSummary{State: wire.SessionSummaryStateWritten}, nil
}

// cleanSummary is the answer as a summary keeps it: trimmed, and cut to its limit of characters.
func cleanSummary(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > summaryTextLimit {
		s = strings.TrimSpace(string(r[:summaryTextLimit-1])) + "…"
	}
	return s
}

func (d *Daemon) registerSummary() {
	On(d, wire.CallAgentsSummarise, func(ctx context.Context, c *Client, r wire.AgentRequest) (wire.SessionSummary, error) {
		return d.summarise(r)
	})
}
