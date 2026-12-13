package agentsd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/mcpcatalog"
)

// A check of an MCP server as a session would reach it (MCPClient, #753): started or
// connected, initialize, notifications/initialized, tools/list to its end, then
// resources/list and events/list when it declares them (#1428), then ended.
// stdio is a line of JSON each way; http is MCP's streamable HTTP, an answer as JSON or
// as server-sent events, with the session id the server gives. sse is not spoken.

// mcpCheckFailure is MCPClient.Failure, said as MCPHandEntry.sentence says it.
type mcpCheckFailure struct {
	kind    string // authRequired, httpStatus, sessionExpired, unreachable, stopped, timedOut, refused, notMCP
	status  int
	message string
	// code and data are a refusal's JSON-RPC error, as the server gave them.
	code int
	data json.RawMessage
}

func (f *mcpCheckFailure) Error() string { return f.kind }

func (f *mcpCheckFailure) sentence(timeout time.Duration) string {
	switch f.kind {
	case "authRequired":
		return "It asks for a sign-in."
	case "httpStatus":
		return fmt.Sprintf("It answered with HTTP %d, not as an MCP server.", f.status)
	case "sessionExpired":
		return "It dropped the session it had just opened."
	case "unreachable":
		return f.message
	case "stopped":
		if f.message == "" || f.message == "The server stopped." {
			return "The server stopped before it answered."
		}
		return f.message
	case "timedOut":
		return fmt.Sprintf("It did not answer within %d seconds.", int(timeout.Seconds()))
	case "refused":
		if f.message == "" {
			return "It refused to start a session."
		}
		return "It refused: " + f.message
	}
	return "What came back was not MCP."
}

type mcpReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
	Method string `json:"method"`
}

// mcpConn is one way to a server: a request and its answer, or a notification.
type mcpConn interface {
	call(ctx context.Context, id int, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string) error
	end()
}

// mcpToolInfo is one tool as tools/list gave it, for Allow, Ask or Off (#4099).
type mcpToolInfo struct {
	name, title string
	// writes is MCP's annotations read safely: a tool writes unless it says it is read only,
	// and one that says it is destructive writes whatever else it says.
	writes bool
}

// toolInfos reads tools/list's tools, in its order, each name once.
func toolInfos(raw []json.RawMessage) []mcpToolInfo {
	out := make([]mcpToolInfo, 0, len(raw))
	seen := map[string]bool{}
	for _, r := range raw {
		var t struct {
			Name        string `json:"name"`
			Title       string `json:"title"`
			Annotations struct {
				Title           string `json:"title"`
				ReadOnlyHint    *bool  `json:"readOnlyHint"`
				DestructiveHint *bool  `json:"destructiveHint"`
			} `json:"annotations"`
		}
		if json.Unmarshal(r, &t) != nil || t.Name == "" || seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		title := t.Title
		if title == "" {
			title = t.Annotations.Title
		}
		readOnly := t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
		destructive := t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint
		out = append(out, mcpToolInfo{name: t.Name, title: title, writes: !readOnly || destructive})
	}
	return out
}

// checkMCP connects, lists the tools and ends: its tools and what it declares (#1428), or
// why it did not answer.
func checkMCP(ctx context.Context, s sdk.McpServer, cwd string, timeout time.Duration) ([]mcpToolInfo, mcpcatalog.Declared, error) {
	none := mcpcatalog.Declared{}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := connectToolSession(ctx, s, cwd)
	if err != nil {
		return nil, none, err
	}
	defer c.Close()
	var init struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	_ = json.Unmarshal(c.initialize, &init)
	var tools []json.RawMessage
	id := 2
	for cursor := ""; ; id++ {
		raw, err := c.toolsPage(ctx, cursor)
		if err != nil {
			return nil, none, err
		}
		var page struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil {
			return nil, none, &mcpCheckFailure{kind: "notMCP"}
		}
		tools = append(tools, page.Tools...)
		if page.NextCursor == "" || id > 50 {
			break
		}
		cursor = page.NextCursor
	}
	declared := mcpcatalog.Declared{Tools: len(tools) > 0}
	// What follows only adds levels: a server that refuses a list still answered.
	var resources []json.RawMessage
	if _, has := init.Capabilities["resources"]; has {
		if raw, err := c.resourcesPage(ctx, ""); err == nil {
			var page struct {
				Resources []json.RawMessage `json:"resources"`
			}
			_ = json.Unmarshal(raw, &page)
			resources = page.Resources
		}
	}
	views := makeViewCatalog("", tools, resources, time.Time{})
	declared.Views = len(views.Tools) > 0 || len(views.Resources) > 0
	if _, has := init.Capabilities["events"]; has {
		declared.HasEvents = true
		declared.Events = c.eventNames(ctx)
	}
	return toolInfos(tools), declared, nil
}

// answerHeard is answerOf, telling heard the method of a notification that is not the answer.
func answerHeard(raw []byte, id int, heard func(string)) (json.RawMessage, bool, error) {
	var r mcpReply
	if json.Unmarshal(raw, &r) != nil {
		return nil, false, nil
	}
	// A message with a method is the server's own: a notification, or a request of its own
	// whose id may be the same number as ours.
	if r.Method != "" {
		if heard != nil && len(r.ID) == 0 {
			heard(r.Method)
		}
		return nil, false, nil
	}
	if string(r.ID) != fmt.Sprint(id) {
		return nil, false, nil
	}
	if r.Error != nil {
		return nil, true, &mcpCheckFailure{kind: "refused", message: r.Error.Message, code: r.Error.Code, data: r.Error.Data}
	}
	if r.Result == nil {
		return nil, true, &mcpCheckFailure{kind: "notMCP"}
	}
	return r.Result, true, nil
}

func request(id int, method string, params any) []byte {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	return b
}

// stdioMCP is a server the check starts, ended when the check is.
type stdioMCP struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan []byte
	// gone is closed as the check ends, so the reader never waits on a line nobody takes.
	gone chan struct{}
	// heard is told each notification's method, seen while a call waits for its answer.
	heard func(string)
	// stop is the start's context: once it ends, end kills the server without waiting.
	stop context.Context
}

// startStdioMCP starts the server. ctx is the check's: when it ends before the server
// starts, it is not started, and when it ends before the check ends, end does not wait for
// the server to go (#6886). A connection that outlives its start gives context.Background.
func startStdioMCP(ctx context.Context, s *sdk.McpServerStdio, cwd string) (*stdioMCP, error) {
	env := mcpServerEnvironment(ctx)
	if ctx.Err() != nil {
		return nil, &mcpCheckFailure{kind: "timedOut"}
	}
	cmd := loginCommand(env, s.Command, s.Args...)
	cmd.Dir = cwd
	for _, e := range s.Env {
		cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, &mcpCheckFailure{kind: "stopped", message: "It could not be started."}
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, &mcpCheckFailure{kind: "stopped", message: "It could not be started."}
	}
	if err := cmd.Start(); err != nil {
		return nil, &mcpCheckFailure{kind: "stopped", message: "It could not be started: " + strings.TrimPrefix(err.Error(), "exec: ") + "."}
	}
	log.Printf("mcp client: %s started (pid %d)", s.Name, cmd.Process.Pid)
	c := &stdioMCP{cmd: cmd, in: in, lines: make(chan []byte, 16), gone: make(chan struct{}), stop: ctx}
	go func() {
		r := bufio.NewReaderSize(out, 64*1024)
		defer close(c.lines)
		for {
			line, err := r.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				select {
				case c.lines <- line:
				case <-c.gone:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return c, nil
}

func (c *stdioMCP) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	if _, err := c.in.Write(append(request(id, method, params), '\n')); err != nil {
		return nil, &mcpCheckFailure{kind: "stopped", message: "The server stopped."}
	}
	for {
		select {
		case <-ctx.Done():
			return nil, &mcpCheckFailure{kind: "timedOut"}
		case line, ok := <-c.lines:
			if !ok {
				return nil, &mcpCheckFailure{kind: "stopped", message: "The server stopped."}
			}
			if r, done, err := answerHeard(line, id, c.heard); done {
				return r, err
			}
		}
	}
}

func (c *stdioMCP) notify(_ context.Context, method string) error {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		return &mcpCheckFailure{kind: "stopped", message: "The server stopped."}
	}
	return nil
}

// end closes its input, the way to ask a stdio server to go, then ends it: at once when
// the start's context has ended (the host stops, or the check ran out of time).
func (c *stdioMCP) end() {
	close(c.gone)
	c.in.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }() // how a server that is asked to go exits says nothing
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
		_ = c.cmd.Process.Kill() // it may have ended already
		<-done
	case <-c.stop.Done():
		_ = c.cmd.Process.Kill()
		<-done
	}
}

// httpMCP uses the SDK transport directly for the event polling client, which
// handles connector-specific notifications and keeps its own request sequence.
type httpMCP struct {
	url     string
	headers []sdk.HttpHeader
	conn    mcp.Connection
	heard   func(string)
}

func (c *httpMCP) write(ctx context.Context, msg *jsonrpc.Request) error {
	if c.conn == nil {
		transport := &mcpHTTPTransport{headers: c.headers}
		conn, err := transport.stream(c.url).Connect(ctx)
		if err != nil {
			return classifyToolError(ctx, err, false)
		}
		c.conn = conn
	}
	return classifyToolError(ctx, c.conn.Write(ctx, msg), false)
}

func (c *httpMCP) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	requestID, _ := jsonrpc.MakeID(float64(id))
	if err := c.write(ctx, &jsonrpc.Request{ID: requestID, Method: method, Params: raw}); err != nil {
		return nil, err
	}
	for {
		msg, err := c.conn.Read(ctx)
		if err != nil {
			return nil, classifyToolError(ctx, err, false)
		}
		switch reply := msg.(type) {
		case *jsonrpc.Request:
			if !reply.IsCall() && c.heard != nil {
				c.heard(reply.Method)
			}
		case *jsonrpc.Response:
			if reply.ID == requestID {
				return reply.Result, classifyToolError(ctx, reply.Error, false)
			}
		}
	}
}

func (c *httpMCP) notify(ctx context.Context, method string) error {
	return c.write(ctx, &jsonrpc.Request{Method: method})
}

func (c *httpMCP) end() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

// mcpFailureOf is the failure an error is, or "It could not be reached."
func mcpFailureOf(err error) *mcpCheckFailure {
	var f *mcpCheckFailure
	if errors.As(err, &f) {
		return f
	}
	return &mcpCheckFailure{kind: "unreachable", message: "It could not be reached."}
}
