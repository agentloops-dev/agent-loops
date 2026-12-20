package agentsd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A call open over a sleep gets progress at the wake (#10028). #6544 answers a held wait
// once agentsd sees a sleep, but the client counts the sleep too: its idle timer ("sent no
// response or progress for N s") ran out at the wake, before agentsd's one-second look saw
// the sleep, and the call ended in an error. From 2026-12-19 to 2026-12-20, 39 calls in 14
// sessions failed so, each open over a dark-wake sleep.
//
// So a tools/call that lasts more than callBeatAfter is sent as an event stream (Streamable
// HTTP), and its client gets a progress notification every callBeatEvery, and at once on a
// wake or a sleep that agentsd sees. A client that sends a progressToken in the call's
// _meta gets notifications/progress, which resets its idle timer; a client without one gets
// a comment line, which counts as bytes on the stream. A call that ends before callBeatAfter
// is answered as plain JSON, as before.
//
// This covers a client whose idle timer a progress notification or a stream byte resets
// (Claude Code's MCP client does, and so does any client built on the MCP SDK's
// resetTimeoutOnProgress). It cannot cover a client whose timer runs out at the wake before
// any byte can reach it, or one that does not send "Accept: text/event-stream": then the
// call still ends in the client's error, and the wait is kept, as before.

var (
	callBeatAfter = time.Second
	callBeatEvery = 5 * time.Second
)

// callBeat is one tools/call that may be sent as an event stream.
type callBeat struct {
	w     http.ResponseWriter
	flush http.Flusher
	token json.RawMessage // the client's progressToken, or none

	mu       sync.Mutex
	streamed bool // the stream's headers are written
	ended    bool
	n        int
}

// startCallBeat begins beating for a call. stop must be called before the answer is
// written; it returns the writer for the answer.
func (d *Daemon) startCallBeat(w http.ResponseWriter, token json.RawMessage) (b *callBeat, stop func(answer any)) {
	f, _ := w.(http.Flusher)
	b = &callBeat{w: w, flush: f, token: token}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	if f != nil {
		d.beatMu.Lock()
		if d.beats == nil {
			d.beats = map[*callBeat]struct{}{}
		}
		d.beats[b] = struct{}{}
		d.beatMu.Unlock()
		wg.Add(1)
		started := d.goJobAt("call beat", callerSite(0), func() {
			defer wg.Done()
			first := time.NewTimer(callBeatAfter)
			defer first.Stop()
			select {
			case <-first.C:
			case <-quit:
				return
			}
			b.beat()
			tick := time.NewTicker(callBeatEvery)
			defer tick.Stop()
			for {
				select {
				case <-tick.C:
					b.beat()
				case <-quit:
					return
				}
			}
		})
		if !started {
			wg.Done()
		}
	}
	return b, func(answer any) {
		close(quit)
		wg.Wait()
		d.beatMu.Lock()
		delete(d.beats, b)
		d.beatMu.Unlock()
		b.finish(answer)
	}
}

// beat sends one progress notification, or a comment line, and starts the stream if it
// has not started.
func (b *callBeat) beat() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended {
		return
	}
	if !b.streamed {
		h := b.w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		b.w.WriteHeader(http.StatusOK)
		b.streamed = true
	}
	if len(b.token) == 0 {
		_, _ = fmt.Fprint(b.w, ": still working\n\n") // a client that has gone cannot be told
	} else {
		b.n++
		note := map[string]any{"jsonrpc": "2.0", "method": "notifications/progress",
			"params": map[string]any{"progressToken": b.token, "progress": b.n, "message": "Still working."}}
		raw, _ := json.Marshal(note)
		_, _ = fmt.Fprintf(b.w, "event: message\ndata: %s\n\n", raw)
	}
	b.flush.Flush()
}

// finish writes the call's answer: the last event of a stream, or plain JSON.
func (b *callBeat) finish(answer any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ended = true
	if !b.streamed {
		writeJSON(b.w, answer, "")
		return
	}
	raw, _ := json.Marshal(answer)
	_, _ = fmt.Fprintf(b.w, "event: message\ndata: %s\n\n", raw)
	b.flush.Flush()
}

// beatOpenCalls sends progress now to every call open as a stream, or about to be: on a
// sleep or a wake, before the client's idle timer can count it.
func (d *Daemon) beatOpenCalls() {
	d.beatMu.Lock()
	open := make([]*callBeat, 0, len(d.beats))
	for b := range d.beats {
		open = append(open, b)
	}
	d.beatMu.Unlock()
	for _, b := range open {
		if b.flush != nil {
			b.beat()
		}
	}
}

// progressTokenOf is the progressToken in a tools/call's params, or none.
func progressTokenOf(params json.RawMessage) json.RawMessage {
	var p struct {
		Meta struct {
			Token json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil || string(p.Meta.Token) == "null" {
		return nil
	}
	return p.Meta.Token
}

// acceptsStream is whether the client takes an event stream for a POST's answer.
func acceptsStream(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream")
}

// streamedToolCall answers one tools/call with progress while it is open (#10028).
func (d *Daemon) streamedToolCall(w http.ResponseWriter, r *http.Request, g *appGrant, m *message) {
	_, stop := d.startCallBeat(w, progressTokenOf(m.Params))
	result, rerr := d.appToolsHandle(r.Context(), g, m.Method, m.Params)
	if rerr != nil {
		stop(mcpFailure(m.ID, rerr.Code, rerr.Message))
		return
	}
	stop(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
}
