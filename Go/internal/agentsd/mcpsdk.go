package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpclient"
)

const mcpToolProtocol = "2025-06-18"

type toolSession struct {
	*mcp.ClientSession
	initialize json.RawMessage
	stdio      bool
}

type eventListResult struct {
	mcp.ResultBase
	Events []struct {
		Name string `json:"name"`
	} `json:"events"`
}

func connectToolSession(ctx context.Context, s sdk.McpServer, cwd string) (*toolSession, error) {
	var transport mcp.Transport
	var command *exec.Cmd
	var negotiated func(string)
	switch {
	case s.Stdio != nil:
		env := mcpServerEnvironment(ctx)
		if ctx.Err() != nil {
			return nil, &mcpCheckFailure{kind: "timedOut"}
		}
		cmd := loginCommand(env, s.Stdio.Command, s.Stdio.Args...)
		cmd.Dir = cwd
		for _, e := range s.Stdio.Env {
			cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
		}
		command = cmd
		transport = mcpclient.StdioTransport{Command: cmd, StopOnCancel: true}
	case s.Http != nil:
		if _, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Http.Url, nil); err != nil {
			return nil, &mcpCheckFailure{kind: "unreachable", message: "That is not an address."}
		}
		httpTransport := &mcpHTTPTransport{headers: s.Http.Headers}
		transport = httpTransport.stream(s.Http.Url)
		negotiated = func(version string) { httpTransport.protocol.Store(&version) }
	default:
		return nil, &mcpCheckFailure{kind: "notMCP"}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "Agent Loops", Version: "1"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	if err := mcp.AddSendingCustomMethod[*mcp.ListToolsParams, *eventListResult](client, mcpEventsListMethod); err != nil {
		return nil, err
	}
	callCtx, raw := mcpclient.Capture(ctx)
	session, err := client.Connect(callCtx, mcpclient.Transport{Transport: transport, Negotiated: negotiated}, &mcp.ClientSessionOptions{ProtocolVersion: mcpToolProtocol})
	if err != nil {
		if command != nil && command.Process == nil && ctx.Err() == nil {
			return nil, &mcpCheckFailure{kind: "stopped", message: "It could not be started: " + strings.TrimPrefix(err.Error(), "exec: ") + "."}
		}
		return nil, classifyToolError(ctx, err, s.Stdio != nil)
	}
	return &toolSession{ClientSession: session, initialize: raw(), stdio: s.Stdio != nil}, nil
}

func (s *toolSession) toolsPage(ctx context.Context, cursor string) (json.RawMessage, error) {
	callCtx, raw := mcpclient.Capture(ctx)
	params := &mcp.ListToolsParams{}
	params.Cursor = cursor
	_, err := s.ListTools(callCtx, params)
	return raw(), classifyToolError(ctx, err, s.stdio)
}

func (s *toolSession) resourcesPage(ctx context.Context, cursor string) (json.RawMessage, error) {
	callCtx, raw := mcpclient.Capture(ctx)
	params := &mcp.ListResourcesParams{}
	params.Cursor = cursor
	_, err := s.ListResources(callCtx, params)
	return raw(), classifyToolError(ctx, err, s.stdio)
}

func (s *toolSession) callTool(ctx context.Context, name string, args any) (json.RawMessage, error) {
	callCtx, raw := mcpclient.Capture(ctx)
	_, err := s.CallTool(callCtx, &mcp.CallToolParams{Name: name, Arguments: args})
	return rawToolResult(ctx, raw(), err, s.stdio)
}

// rawToolResult permits connector-defined content types already consumed by
// callers. A wire error has no result and still follows normal classification.
func rawToolResult(ctx context.Context, result json.RawMessage, err error, stdio bool) (json.RawMessage, error) {
	if len(result) != 0 && ctx.Err() == nil {
		return result, nil
	}
	return result, classifyToolError(ctx, err, stdio)
}

func (s *toolSession) eventNames(ctx context.Context) (events []string) {
	result, err := mcp.CallCustomMethod[*mcp.ListToolsParams, *eventListResult](ctx, s.ClientSession, mcpEventsListMethod, &mcp.ListToolsParams{})
	if err == nil {
		for _, event := range result.Events {
			events = append(events, event.Name)
		}
	}
	return events
}

func toolSessionError(err error, timeout time.Duration) error {
	return docsSearchError(mcpFailureOf(err).sentence(timeout))
}

func classifyToolError(ctx context.Context, err error, stdio bool) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return &mcpCheckFailure{kind: "timedOut"}
	}
	var failure *mcpCheckFailure
	var rpc *jsonrpc.Error
	var network *url.Error
	switch {
	case errors.As(err, &failure):
		return failure
	case errors.Is(err, mcp.ErrSessionMissing):
		return &mcpCheckFailure{kind: "sessionExpired"}
	case errors.As(err, &network):
		return &mcpCheckFailure{kind: "unreachable", message: "It could not be reached."}
	case errors.As(err, &rpc):
		return &mcpCheckFailure{kind: "refused", message: rpc.Message, code: int(rpc.Code), data: rpc.Data}
	case stdio && mcpclient.Stopped(err):
		return &mcpCheckFailure{kind: "stopped"}
	default:
		return &mcpCheckFailure{kind: "notMCP"}
	}
}

// mcpHTTPTransport applies configured headers and retains the status categories
// used by connector checks. The SDK owns session IDs and SSE framing.
type mcpHTTPTransport struct {
	headers  []sdk.HttpHeader
	endpoint *url.URL
	protocol atomic.Pointer[string]
}

func (t *mcpHTTPTransport) stream(endpoint string) *mcp.StreamableClientTransport {
	t.endpoint, _ = url.Parse(endpoint)
	client := *http.DefaultClient
	client.Transport = t
	return &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &client, DisableStandaloneSSE: true, MaxRetries: -1}
}

func (t *mcpHTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	session := req.Header.Get("Mcp-Session-Id")
	if version := t.protocol.Load(); version != nil {
		req.Header.Set("MCP-Protocol-Version", *version)
	}
	// The transport sees redirects too. Reapply connector credentials only
	// at the configured origin.
	if req.Response == nil || (t.endpoint != nil && req.URL.Scheme == t.endpoint.Scheme && req.URL.Host == t.endpoint.Host) {
		for _, header := range t.headers {
			req.Header.Set(header.Name, header.Value)
		}
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	base := http.DefaultClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	res, err := base.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost {
		return res, err
	}
	var failure *mcpCheckFailure
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		failure = &mcpCheckFailure{kind: "authRequired"}
	case res.StatusCode == http.StatusNotFound && session != "":
		failure = &mcpCheckFailure{kind: "sessionExpired"}
	case res.StatusCode >= 400:
		failure = &mcpCheckFailure{kind: "httpStatus", status: res.StatusCode}
	}
	if failure != nil {
		_ = res.Body.Close()
		return nil, failure
	}
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if kind != "text/event-stream" && !strings.EqualFold(kind, "application/json") {
		// Some older connectors serve JSON responses without a JSON media type.
		res.Header.Set("Content-Type", "application/json")
	}
	return res, nil
}
