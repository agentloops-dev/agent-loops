package agentsd

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const summaryFlag = "flag:session-summary"

// summaryTextLimit is the most UTF-8 bytes a SITREP keeps (#8003).
const summaryTextLimit = 1000

// summaryTurn binds each SITREP to the prompt that supplied its turn ID.
type summaryTurn struct {
	mu sync.Mutex
	// id is the turn ID of the newest prompt that carried the SITREP brief. It stays after
	// that turn ends (#8099): a runtime that works on after its prompt's answer (Codex, an
	// unprompted turn) has no newer ID to send. A newer turn's start replaces it.
	id wire.UUID
	// asked is the queued prompt that asks for a SITREP: one outstanding request a session
	// (#8003). Empty when none waits.
	asked wire.UUID
}

const sitrepRequest = "SITREP requested: the person opened this session's Summary and there is none yet. " +
	"Call update_session_summary now with a short SITREP: current work, progress, and the next action or blocker."

// sitrepBrief is the standing instruction in each turn while Session summary is on.
const sitrepBrief = " when you reach a milestone, hit or clear a blocker, or need the person to act. " +
	"Write a SITREP in short sentences: current work, progress, and the next action or blocker. " +
	"Keep it under 1,000 bytes. Send it before you wait."

func (l *live) beginSummaryTurn(id wire.UUID) {
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	l.summary.id = id
}

// refusal says why a SITREP for turn is refused, so the agent can recover in one call
// (#8099); nil when it may be saved. Called with s.mu held.
func (s *summaryTurn) refusal(turn wire.UUID, on bool) error {
	switch {
	case !on:
		return Invalid("Session summary is off, so no SITREP is kept. Do not send one until a turn asks for it.")
	case s.id == "":
		return Invalid("No turn of this session has asked for a SITREP, so there is no turn ID to send. Do not send one until a turn asks for it.")
	case s.id != turn:
		return Invalid("Turn %s is not the newest turn. Send the SITREP again with turn %s.", turn, s.id)
	}
	return nil
}

func (d *Daemon) updateSessionSummary(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	turn := wire.UUID(argString(args, "turn"))
	raw := strings.TrimSpace(argString(args, "text"))
	if turn == "" || raw == "" {
		return "", Invalid("A SITREP needs its turn ID and text.")
	}
	text, cropped := cropSitrep(raw)
	if text == "" {
		return "", Invalid("No complete sentence of the SITREP fits in %d bytes. The previous SITREP is kept. Send a shorter one.", summaryTextLimit)
	}
	l := d.live(id)
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	if err := l.summary.refusal(turn, d.flagOn(summaryFlag)); err != nil {
		return "", err
	}
	asked := l.summary.asked
	saved := d.changeAgent(id, false, func(a *wire.Agent) {
		a.Summary = &wire.SessionSummary{Text: text, At: new(now()), ThroughTurn: &turn, State: wire.SessionSummaryStateWritten}
		// A request that a spontaneous update has satisfied is not run (#8003).
		if asked != "" {
			a.QueuedPrompts = slices.DeleteFunc(a.QueuedPrompts, func(q wire.QueuedPrompt) bool { return q.ID == asked })
		}
	})
	if saved == nil {
		return "", &Error{Code: wire.FailureCouldNotSave, Message: "The SITREP could not be saved."}
	}
	l.summary.asked = ""
	if cropped {
		return "SITREP saved, cropped to its last complete sentence within " + strconv.Itoa(summaryTextLimit) +
			" bytes. Saved text: " + text + "\nIf critical information was lost, send a condensed replacement.", nil
	}
	return "SITREP saved.", nil
}

// summarise is agents/summarise: it reads the saved SITREP. With Session summary on and no
// SITREP saved, it also asks the session for one (#8003): one request at a time, however
// many views, refreshes and reconnects ask. A session at rest starts a turn for it; a running
// one gets it queued for its next turn.
func (d *Daemon) summarise(r wire.AgentRequest) (wire.SessionSummary, error) {
	a := d.Store.Agent(r.AgentID)
	if a == nil {
		return wire.SessionSummary{}, &Error{Code: CodeNoSuchAgent, Message: "no agent " + string(r.AgentID)}
	}
	if (a.Summary != nil && a.Summary.Text != "") || a.Purpose != nil || !d.flagOn(summaryFlag) {
		return d.savedSummary(r.AgentID), nil
	}
	l := d.live(r.AgentID)
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	if l.summary.asked != "" {
		return d.savedSummary(r.AgentID), nil
	}
	q := wire.QueuedPrompt{ID: store.NewUUID(), Text: sitrepRequest, QueuedAt: now(), From: wire.PromptOriginApp}
	l.summary.asked = q.ID
	d.changeAgent(r.AgentID, false, func(a *wire.Agent) {
		if a.Summary == nil || a.Summary.Text == "" {
			a.Summary = &wire.SessionSummary{State: wire.SessionSummaryStateWriting}
		}
	})
	if err := d.enqueue(r.AgentID, q, false); err != nil {
		l.summary.asked = ""
		d.failSitrep(r.AgentID)
	}
	return d.savedSummary(r.AgentID), nil
}

func (d *Daemon) savedSummary(id wire.UUID) wire.SessionSummary {
	if a := d.Store.Agent(id); a != nil && a.Summary != nil {
		return *a.Summary
	}
	return wire.SessionSummary{State: wire.SessionSummaryStateWritten}
}

// failSitrep ends a request that got no SITREP: pending clears, and the next open may ask again.
func (d *Daemon) failSitrep(id wire.UUID) {
	d.changeAgent(id, false, func(a *wire.Agent) {
		if a.Summary != nil && a.Summary.Text == "" {
			a.Summary.State = wire.SessionSummaryStateFailed
		}
	})
}

// endSitrepRequest runs when the turn that took prompt ends: with no SITREP saved, the request failed.
func (l *live) endSitrepRequest(prompt wire.UUID) {
	l.summary.mu.Lock()
	defer l.summary.mu.Unlock()
	if l.summary.asked == "" || l.summary.asked != prompt {
		return
	}
	l.summary.asked = ""
	l.d.failSitrep(l.id)
}

// cropSitrep keeps text within summaryTextLimit bytes: an exact fit stays whole; longer text
// keeps its longest prefix that ends in a complete sentence. Empty when no sentence fits.
func cropSitrep(s string) (string, bool) {
	if len(s) <= summaryTextLimit {
		return s, false
	}
	end := 0
	for i := 0; i < summaryTextLimit; i++ {
		if (s[i] == '.' || s[i] == '!' || s[i] == '?') && strings.IndexByte(" \n\t\r", s[i+1]) >= 0 {
			end = i + 1
		}
	}
	return strings.TrimSpace(s[:end]), true
}

func (d *Daemon) registerSummary() {
	On(d, wire.CallAgentsSummarise, func(ctx context.Context, c *Client, r wire.AgentRequest) (wire.SessionSummary, error) {
		return d.summarise(r)
	})
}
