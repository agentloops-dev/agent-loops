package mcpevents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/apicalls"
)

// The front: MCP's stdio transport, one JSON-RPC message a line. It answers events/list and
// events/poll itself, and hands every other message to a go-sdk server with the server's
// tools, and that server's messages back as they come. MCP's SDKs have no events (a
// working-group draft), so the front also adds the `events` capability and the events' words
// to its answer to initialize.

// Source answers events/poll.
type Source interface {
	Poll(ctx context.Context, raw json.RawMessage) (map[string]any, *Error)
}

// Front serves one client over stdio.
type Front struct {
	Events Source
	// List is events/list's answer.
	List func() map[string]any
	// BetaList and BetaPoll serve requests that opt in to the Events Beta extension.
	BetaList func() map[string]any
	BetaPoll func(context.Context, json.RawMessage) (map[string]any, *Error)
	Upstream *mcp.Server
	// Name, Title and Version are the serverInfo of the answer to initialize, and
	// Instructions its words.
	Name, Title, Version, Instructions string
	// Context, when set, is the context the server behind runs in, made from Serve's.
	Context func(context.Context) context.Context
	// Budgets is what the forge last said is left of each of its rate limits; each events/poll
	// answer carries them as `budgets`, so the daemon can show them (#6179). Unset, it is the
	// budgets of the meters this process made (apicalls.Budgets).
	Budgets func() []apicalls.Budget
}

// maxLine is the longest message read; a longer one ends the connection, as the SDK's does.
const maxLine = 64 << 20

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

// Serve reads in until it ends and writes to out, then stops the server behind it.
func (f *Front) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if f.Context != nil {
		ctx = f.Context(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.Upstream.AddReceivingMiddleware(namesTheTool)
	toUpstream, upstreamIn := io.Pipe()
	upstreamOut, fromUpstream := io.Pipe()
	upstreamDone := make(chan error, 1)
	go func() {
		upstreamDone <- f.Upstream.Run(ctx, &mcp.IOTransport{Reader: toUpstream, Writer: fromUpstream})
		_ = fromUpstream.Close()
	}()

	c := &connection{front: f, out: out, upstreamIn: upstreamIn, initIDs: map[string]string{}}
	relayed := make(chan struct{})
	go func() {
		defer close(relayed)
		c.relay(upstreamOut)
	}()

	readErr := c.read(ctx, in)
	c.answering.Wait()
	_ = upstreamIn.Close()
	<-relayed
	cancel()
	<-upstreamDone //nolint:errcheck // the upstream ends because cancel stopped it; the client's read is what Serve says
	return readErr
}

// connection is one client's Serve: what its reader and the relay from the server behind share.
type connection struct {
	front      *Front
	out        io.Writer
	upstreamIn io.Writer
	writeMu    sync.Mutex
	// initIDs are the ids of the initialize requests the server behind has not answered yet.
	initMu    sync.Mutex
	initIDs   map[string]string
	answering sync.WaitGroup
}

// write puts line on out, one line at a time.
func (c *connection) write(line []byte) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _ = c.out.Write(append(bytes.TrimRight(line, "\r\n"), '\n'))
}

// relay writes each line of the server behind to out until it ends, with the events added to
// its answer to initialize.
func (c *connection) relay(upstreamOut io.Reader) {
	r := bufio.NewReaderSize(upstreamOut, 64<<10)
	for {
		line, err := ReadLine(r)
		if len(line) > 0 {
			c.write(c.initializedIfInit(line))
		}
		if err != nil {
			return
		}
	}
}

// initializedIfInit is line with the events added when it answers an initialize request, else
// line.
func (c *connection) initializedIfInit(line []byte) []byte {
	var m message
	if json.Unmarshal(line, &m) != nil || len(m.ID) == 0 || m.Method != "" || len(m.Result) == 0 {
		return line
	}
	c.initMu.Lock()
	method := c.initIDs[string(m.ID)]
	delete(c.initIDs, string(m.ID))
	c.initMu.Unlock()
	switch method {
	case "initialize":
		return c.front.initialized(line)
	case "server/discover":
		return c.front.discovered(line)
	default:
		return line
	}
}

// read reads in until it ends, answers the events requests and hands every other line to the
// server behind. Its error is the read's or the hand-over's; the end of in is none.
func (c *connection) read(ctx context.Context, in io.Reader) error {
	r := bufio.NewReaderSize(in, 64<<10)
	var readErr error
	for {
		line, err := ReadLine(r)
		if len(bytes.TrimSpace(line)) > 0 {
			if werr := c.handle(ctx, line); werr != nil {
				readErr = werr
			}
		}
		if err != nil || readErr != nil {
			if err != nil && err != io.EOF {
				readErr = err
			}
			return readErr
		}
	}
}

// handle answers one events request itself, in the background, or hands line to the server
// behind; its error is the hand-over's.
func (c *connection) handle(ctx context.Context, line []byte) error {
	var m message
	parsed := json.Unmarshal(line, &m) == nil
	if parsed && (m.Method == "events/list" || m.Method == "events/poll") {
		if len(m.ID) == 0 {
			return nil // a notification is answered with nothing
		}
		c.answering.Add(1)
		go func() {
			defer c.answering.Done()
			c.write(c.front.answer(ctx, &m))
		}()
		return nil
	}
	if parsed && len(m.ID) > 0 && (m.Method == "initialize" || (m.Method == "server/discover" && c.front.BetaList != nil)) {
		c.initMu.Lock()
		c.initIDs[string(m.ID)] = m.Method
		c.initMu.Unlock()
	}
	_, err := c.upstreamIn.Write(append(bytes.TrimRight(line, "\r\n"), '\n'))
	return err
}

// ReadLine is the next line without its newline; err is set at the end, and is
// io.ErrShortBuffer for a line longer than 64 MB.
func ReadLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, more, err := r.ReadLine()
		line = append(line, part...)
		if len(line) > maxLine {
			return nil, io.ErrShortBuffer
		}
		if err != nil {
			return line, err
		}
		if !more {
			return line, nil
		}
	}
}

// answer is the line answering an events request.
func (f *Front) answer(ctx context.Context, m *message) []byte {
	reply := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	list, poll := f.List, func(ctx context.Context, params json.RawMessage) (map[string]any, *Error) {
		return f.Events.Poll(ctx, params)
	}
	explicit, beta := betaRequested(m.Params)
	if explicit && f.BetaList != nil {
		if !beta || f.BetaPoll == nil {
			reply["error"] = Error{Code: -32601, Message: "The Events extension is not enabled for this request."}
		} else {
			list, poll = f.BetaList, f.BetaPoll
		}
	}
	if reply["error"] == nil {
		var result map[string]any
		if m.Method == "events/list" {
			result = list()
		} else if polled, err := poll(pollCaller(ctx, m.Params), m.Params); err != nil {
			reply["error"] = err
		} else {
			result = polled
			budgets := f.Budgets
			if budgets == nil {
				budgets = apicalls.Budgets
			}
			if b := budgets(); len(b) > 0 && result != nil && !beta {
				result["budgets"] = budgetsOnTheWire(b)
			}
		}
		if result != nil {
			if beta && f.BetaList != nil {
				result["resultType"] = "complete"
			}
			reply["result"] = result
		}
	}
	line, err := json.Marshal(reply)
	if err != nil {
		line, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID,
			"error": Error{Code: -32603, Message: err.Error()}})
	}
	return line
}

// budgetsOnTheWire is b as events/poll's `budgets`: resource, limit, remaining, resetAt (when
// the forge said) and at, the times in RFC 3339.
func budgetsOnTheWire(b []apicalls.Budget) []map[string]any {
	out := make([]map[string]any, 0, len(b))
	for _, x := range b {
		w := map[string]any{"resource": x.Resource, "limit": x.Limit, "remaining": x.Remaining,
			"at": x.At.UTC().Format(time.RFC3339)}
		if !x.Reset.IsZero() {
			w["resetAt"] = x.Reset.UTC().Format(time.RFC3339)
		}
		out = append(out, w)
	}
	return out
}

// pollCaller is ctx with the poll's event named as the caller of the forge's API (#6164).
func pollCaller(ctx context.Context, params json.RawMessage) context.Context {
	var p struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(params, &p)
	return apicalls.WithCaller(ctx, "event "+p.Name)
}

// namesTheTool names a tool call's tool as the caller of the forge's API (#6164).
func namesTheTool(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && method == "tools/call" {
			ctx = apicalls.WithCaller(ctx, "tool "+p.Name)
		}
		return next(ctx, method, req)
	}
}

// initialized is the answer of the server behind it to initialize with the events added: the
// capability, which the Agents daemon looks for before it lists them, their words, and this
// server's name.
func (f *Front) initialized(line []byte) []byte {
	var reply map[string]json.RawMessage
	if json.Unmarshal(line, &reply) != nil {
		return line
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(reply["result"], &result) != nil {
		return line
	}
	capabilities := map[string]json.RawMessage{}
	_ = json.Unmarshal(result["capabilities"], &capabilities)
	capabilities["events"] = json.RawMessage(`{"listChanged":false}`)
	result["capabilities"], _ = json.Marshal(capabilities)
	result["instructions"], _ = json.Marshal(f.Instructions)
	result["serverInfo"], _ = json.Marshal(map[string]string{"name": f.Name, "title": f.Title, "version": f.Version})
	reply["result"], _ = json.Marshal(result)
	out, err := json.Marshal(reply)
	if err != nil {
		return line
	}
	return out
}

// discovered includes the Events extension in the SDK's discovery result
// for a front that handles the Beta events methods.
func (f *Front) discovered(line []byte) []byte {
	var reply map[string]json.RawMessage
	var result map[string]json.RawMessage
	if json.Unmarshal(line, &reply) != nil || json.Unmarshal(reply["result"], &result) != nil || result == nil {
		return line
	}
	capabilities := map[string]json.RawMessage{}
	_ = json.Unmarshal(result["capabilities"], &capabilities)
	if capabilities == nil {
		capabilities = map[string]json.RawMessage{}
	}
	extensions := map[string]json.RawMessage{}
	_ = json.Unmarshal(capabilities["extensions"], &extensions)
	if extensions == nil {
		extensions = map[string]json.RawMessage{}
	}
	extensions[ExtensionID] = json.RawMessage(`{"listChanged":false}`)
	capabilities["extensions"], _ = json.Marshal(extensions)
	result["capabilities"], _ = json.Marshal(capabilities)
	reply["result"], _ = json.Marshal(result)
	out, err := json.Marshal(reply)
	if err != nil {
		return line
	}
	return out
}
