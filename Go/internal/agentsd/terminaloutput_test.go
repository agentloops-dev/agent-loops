package agentsd

import (
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// nextTerminalOutput is the next agent/terminalOutput c hears, or nil when deadline comes.
func nextTerminalOutput(t *testing.T, c *conn, deadline <-chan time.Time) *wire.TerminalOutputNotification {
	t.Helper()
	for {
		select {
		case line := <-c.out:
			var m message
			mustUnmarshal(t, []byte(line), &m)
			if m.Method != wire.NotifyAgentTerminalOutput.Name {
				continue
			}
			var n wire.TerminalOutputNotification
			mustUnmarshal(t, m.Params, &n)
			return &n
		case <-deadline:
			return nil
		}
	}
}

// A terminal's output goes to the clients showing its agent, gathered into one
// notification, and to none other; a client that comes to show the agent later gets what
// the terminal holds, whole (#10544).
func TestATerminalsOutputGoesOnlyToTheClientsShowingItsAgent(t *testing.T) {
	d, showing := start(t, t.TempDir())
	defer d.Shutdown()
	other := newConn()
	go d.Accept(other)
	t.Cleanup(func() { close(other.in) })
	a := seeded(t, d, t.TempDir(), nil)
	showing.call(t, 1, "presence/report", map[string]any{"active": true, "showing": a.ID})
	other.call(t, 1, "presence/report", map[string]any{"active": true})

	l := d.live(a.ID)
	l.TerminalOutput("term-1", []byte("one "))
	l.TerminalOutput("term-1", []byte("two"))
	n := nextTerminalOutput(t, showing, afterLimit(t))
	if n == nil || n.AgentID != a.ID || n.TerminalID != "term-1" || n.Chunk != "one two" || n.Whole != nil {
		t.Fatalf("showing client heard %+v, want one two for term-1", n)
	}
	// Both heard the same flush, so a few flush ticks are enough to see that none came.
	quiet := time.NewTimer(3 * terminalFlushEvery)
	defer quiet.Stop()
	if n := nextTerminalOutput(t, other, quiet.C); n != nil {
		t.Fatalf("a client not showing the agent heard %+v", n)
	}

	other.call(t, 2, "presence/report", map[string]any{"active": true, "showing": a.ID})
	n = nextTerminalOutput(t, other, afterLimit(t))
	if n == nil || n.Chunk != "one two" || n.Whole == nil || !*n.Whole {
		t.Fatalf("a client that came to show the agent heard %+v, want the whole terminal", n)
	}
}

// One notification carries at most terminalChunkMost, the last part kept and marked
// whole; a character a write splits goes whole with the next write (#10544).
func TestATerminalsOutputIsBoundedAndKeepsItsCharacters(t *testing.T) {
	d, showing := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	showing.call(t, 1, "presence/report", map[string]any{"active": true, "showing": a.ID})
	l := d.live(a.ID)

	l.TerminalOutput("term-1", []byte(strings.Repeat("a", 3*terminalChunkMost)+"END"))
	n := nextTerminalOutput(t, showing, afterLimit(t))
	if n == nil || len(n.Chunk) != terminalChunkMost || !strings.HasSuffix(n.Chunk, "END") || n.Whole == nil || !*n.Whole {
		t.Fatalf("over the cap: %d bytes, whole %v", len(n.Chunk), n.Whole)
	}

	e := []byte("é")
	l.TerminalOutput("term-2", append([]byte("caf"), e[0]))
	n = nextTerminalOutput(t, showing, afterLimit(t))
	if n == nil || n.Chunk != "caf" {
		t.Fatalf("split character: first %+v, want caf", n)
	}
	l.TerminalOutput("term-2", e[1:])
	n = nextTerminalOutput(t, showing, afterLimit(t))
	if n == nil || n.Chunk != "é" || n.Whole != nil {
		t.Fatalf("split character: second %+v, want é", n)
	}

	// Only the last terminalsHeldMost terminals are kept for a chat that comes into view.
	for i := range terminalsHeldMost + 2 {
		l.TerminalOutput("t"+string(rune('a'+i)), []byte("x"))
	}
	l.terminals.mu.Lock()
	held := len(l.terminals.held)
	l.terminals.mu.Unlock()
	if held != terminalsHeldMost {
		t.Fatalf("held %d terminals, want %d", held, terminalsHeldMost)
	}
}
