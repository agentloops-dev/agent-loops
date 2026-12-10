package acp

import (
	"bytes"
	"encoding/json"
	"sync"
)

// The SDK hands a prompt's answer to Prompt only once every update read before it was handed
// on, but updates read after it go on to the sink at once, on another goroutine. So the first
// words of a cycle the runtime began after it answered (Claude's on a background command's
// end, #4323) could reach the sink before the caller of Prompt knew the prompt was answered,
// and were taken for the prompt's own last words (#9091). answerGate holds the runtime's
// output from the line after a prompt's answer until PromptThen's then has run.

var (
	sessionPromptMarker = []byte(`"session/prompt"`)
	// requestHead and methodKey are how the SDK writes a request: jsonrpc, id, then method.
	requestHead = []byte(`{"jsonrpc":"2.0","id":`)
	methodKey   = []byte(`,"method":`)
)

// answerGate is the session/prompt request in flight and the hold after its answer.
type answerGate struct {
	mu sync.Mutex
	// prompt is the id of the session/prompt last written, as written; inFlight is whether
	// its caller still waits for it. The SDK sends one prompt at a time on a session.
	prompt   []byte
	inFlight bool
	// held is open while the output waits for an answered prompt's caller; nil when nothing
	// is held.
	held chan struct{}
}

// promptID is the id of a session/prompt request line. The SDK's own layout is read without
// a decode, which allocates (#2733); any other is decoded.
func promptID(line []byte) ([]byte, bool) {
	if !bytes.Contains(line, sessionPromptMarker) {
		return nil, false
	}
	if rest, ok := bytes.CutPrefix(line, requestHead); ok {
		if id, after, ok := bytes.Cut(rest, methodKey); ok && bytes.HasPrefix(after, sessionPromptMarker) {
			return id, true
		}
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(line, &m) != nil || m.Method != "session/prompt" || len(m.ID) == 0 {
		return nil, false
	}
	return bytes.TrimSpace(m.ID), true
}

// wrote notes a session/prompt request the SDK writes to the runtime.
func (g *answerGate) wrote(line []byte) {
	id, ok := promptID(line)
	if !ok {
		return
	}
	g.mu.Lock()
	g.prompt = append(g.prompt[:0], id...)
	g.inFlight = true
	g.mu.Unlock()
}

// read looks at a line of the runtime's output before the SDK reads it: the answer to the
// prompt in flight holds the lines after it (wait) until that prompt's caller is done.
func (g *answerGate) read(line []byte) {
	g.mu.Lock()
	waiting := g.inFlight
	g.mu.Unlock()
	if !waiting || bytes.Contains(line, sessionUpdateMarker) {
		return
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(line, &m) != nil || m.Method != "" || len(m.ID) == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight && bytes.Equal(bytes.TrimSpace(m.ID), g.prompt) && g.held == nil {
		g.held = make(chan struct{})
	}
}

// wait holds the next read while an answered prompt's caller is not done with it. The SDK
// reads the next line only after it has handed the answer on, so the answer is not held.
func (g *answerGate) wait() {
	g.mu.Lock()
	held := g.held
	g.mu.Unlock()
	if held != nil {
		<-held
	}
}

// answered is a prompt's caller done with its answer, or with its call: the output goes on,
// and a later answer to it is no longer anyone's.
func (g *answerGate) answered() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inFlight = false
	if g.held != nil {
		close(g.held)
		g.held = nil
	}
}
