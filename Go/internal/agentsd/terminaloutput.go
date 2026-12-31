package agentsd

import (
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What a terminal the host runs for a runtime (ACP terminal/create) prints goes to the
// chats that show its agent as agent/terminalOutput (#10544), for the tool call's terminal
// row. The data is bounded: one notification carries at most terminalChunkMost, the last
// part kept, and the host keeps the last terminalChunkMost of at most terminalsHeldMost
// terminals per agent, for a chat that comes into view later.
const (
	terminalChunkMost  = 64 << 10
	terminalsHeldMost  = 8
	terminalFlushEvery = 100 * time.Millisecond
)

// terminalStream is one agent's terminal output: what each terminal still holds, and what
// has not gone to the clients yet. Its zero value is ready.
type terminalStream struct {
	mu sync.Mutex
	// held is the last part of each terminal, and order the held terminals, the one
	// written to least recently first.
	held  map[string][]byte
	order []string
	// pending is what goes at the next flush, and whole the terminals whose pending
	// replaces what a client holds (its head was dropped, or a chat came into view).
	pending map[string][]byte
	whole   map[string]bool
	// due is whether a flush is set.
	due bool
}

// TerminalOutput is acp.TerminalSink: a write to one of the runtime's terminals.
func (l *live) TerminalOutput(terminalID string, chunk []byte) {
	ts := &l.terminals
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.held == nil {
		ts.held, ts.pending, ts.whole = map[string][]byte{}, map[string][]byte{}, map[string]bool{}
	}
	h, _ := lastPart(append(ts.held[terminalID], chunk...))
	ts.held[terminalID] = h
	if at := slices.Index(ts.order, terminalID); at >= 0 {
		ts.order = slices.Delete(ts.order, at, at+1)
	}
	ts.order = append(ts.order, terminalID)
	for len(ts.order) > terminalsHeldMost {
		delete(ts.held, ts.order[0])
		ts.order = ts.order[1:]
	}
	p, cut := lastPart(append(ts.pending[terminalID], chunk...))
	ts.pending[terminalID] = p
	if cut {
		ts.whole[terminalID] = true
	}
	l.flushSoon()
}

// lastPart is b's last terminalChunkMost bytes, in a slice of its own when it was cut, and
// whether it was.
func lastPart(b []byte) ([]byte, bool) {
	if len(b) <= terminalChunkMost {
		return b, false
	}
	return append([]byte(nil), b[len(b)-terminalChunkMost:]...), true
}

// flushSoon sets a flush when none is set. ts.mu is held.
func (l *live) flushSoon() {
	if l.terminals.due {
		return
	}
	l.terminals.due = true
	time.AfterFunc(terminalFlushEvery, l.d.jobFunc("terminal output", l.flushTerminals))
}

// flushTerminals sends what each terminal printed since the last flush to the clients
// showing the agent. The end of a character a write split is kept for the next write.
func (l *live) flushTerminals() {
	ts := &l.terminals
	ts.mu.Lock()
	ts.due = false
	type out struct {
		id, chunk string
		whole     bool
	}
	var outs []out
	for id, p := range ts.pending {
		send, rest := completeRunes(p)
		if len(send) > 0 || ts.whole[id] {
			outs = append(outs, out{id, strings.ToValidUTF8(string(send), ""), ts.whole[id]})
		}
		if len(rest) > 0 {
			ts.pending[id] = append([]byte(nil), rest...)
		} else {
			delete(ts.pending, id)
		}
		delete(ts.whole, id)
	}
	ts.mu.Unlock()
	slices.SortFunc(outs, func(a, b out) int { return strings.Compare(a.id, b.id) })
	showers := l.d.showers(l.id)
	if len(showers) == 0 {
		return
	}
	for _, o := range outs {
		n := wire.TerminalOutputNotification{AgentID: l.id, TerminalID: o.id, Chunk: o.chunk}
		if o.whole {
			n.Whole = new(true)
		}
		sendEach(l.d, wire.NotifyAgentTerminalOutput, func(c *Client) (wire.TerminalOutputNotification, bool) {
			return n, showers[c.ID]
		})
	}
}

// completeRunes splits off the start of a character b ends in the middle of.
func completeRunes(b []byte) (send, rest []byte) {
	for back := 1; back <= utf8.UTFMax-1 && back <= len(b); back++ {
		c := b[len(b)-back]
		if c < utf8.RuneSelf {
			break
		}
		if utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-back:]) {
				return b[:len(b)-back], b[len(b)-back:]
			}
			break
		}
	}
	return b, nil
}

// resendTerminals sends what each of the agent's held terminals holds, whole, at the next
// flush: a chat came into view and has none of it.
func (d *Daemon) resendTerminals(id wire.UUID) {
	d.mu.Lock()
	l := d.lives[id]
	d.mu.Unlock()
	if l == nil {
		return
	}
	ts := &l.terminals
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.order) == 0 {
		return
	}
	for _, t := range ts.order {
		ts.pending[t] = append([]byte(nil), ts.held[t]...)
		ts.whole[t] = true
	}
	l.flushSoon()
}
