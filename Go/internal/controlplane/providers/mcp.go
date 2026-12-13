package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpclient"
)

// The app's MCP client for providers: MCPToolClient, MCPClient and MCPStdioProcess, cut
// down to what a provider needs. A connection, its tools, and calls to them, over stdio.
// Logged: the server's name and what happened in a word, never its command, environment
// or any body.

const mcpProtocolVersion = "2025-06-18"

// mcpServer is MCPServer: a stdio server the control plane runs.
type mcpServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
}

// mcpFailure is MCPClient.Failure, worded as MCPToolClient.failure words it.
type mcpFailure struct {
	kind   string // auth, status, expired, unreachable, stopped, timeout, refused, notMCP
	words  string
	status int
	code   int
}

func (f *mcpFailure) Error() string {
	switch f.kind {
	case "auth":
		return "It wants a sign-in first."
	case "status":
		return fmt.Sprintf("It answered with HTTP %d.", f.status)
	case "expired":
		return "It forgot this session."
	case "stopped":
		if f.words == "" {
			return "The server stopped."
		}
		return f.words
	case "timeout":
		return "It didn’t answer in time."
	case "notMCP":
		return "What it answered isn’t MCP."
	}
	return f.words
}

// logWord is one word for the log: never the server's own text.
func (f *mcpFailure) logWord() string {
	switch f.kind {
	case "auth":
		return "auth required"
	case "status":
		return fmt.Sprintf("http %d", f.status)
	case "expired":
		return "session expired"
	case "timeout":
		return "timed out"
	case "refused":
		return fmt.Sprintf("refused %d", f.code)
	case "notMCP":
		return "not MCP"
	}
	return f.kind
}

// retriable: the connection went, so a new one may do what this one could not. Never
// after the server heard the call and said no, or ran out of time.
func (f *mcpFailure) retriable() bool {
	return f.kind == "stopped" || f.kind == "expired" || f.kind == "unreachable"
}

// mcpClient is MCPToolClient over MCPClient.
type mcpClient struct {
	server  mcpServer
	cwd     string
	timeout time.Duration
	log     func(string)

	mu      sync.Mutex
	session *mcp.ClientSession
}

func newMCPClient(server mcpServer, cwd string, timeout time.Duration, log func(string)) *mcpClient {
	return &mcpClient{server: server, cwd: cwd, timeout: timeout, log: log}
}

// connect starts the stdio server and completes the SDK handshake.
func (c *mcpClient) connect() error {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	cmd := exec.Command("/usr/bin/env", append([]string{c.server.Command}, c.server.Args...)...)
	env := mcpEnvironment()
	for k, v := range c.server.Env {
		env[k] = v
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if info, err := os.Stat(c.cwd); err == nil && info.IsDir() {
		cmd.Dir = c.cwd
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "Agent Loops", Version: "1"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Extensions: map[string]any{
			"io.modelcontextprotocol/ui": map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}},
		}},
	})
	transport := &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	session, err := client.Connect(ctx, mcpclient.Transport{Transport: transport}, &mcp.ClientSessionOptions{ProtocolVersion: mcpProtocolVersion})
	if err != nil {
		f := providerMCPFailure(ctx, err)
		if cmd.Process == nil && f.kind != "timeout" {
			f = &mcpFailure{kind: "stopped", words: "The server could not be started."}
		}
		c.log("mcp client: " + c.server.Name + " did not answer (" + f.logWord() + ")")
		return f
	}
	c.mu.Lock()
	c.session = session
	c.mu.Unlock()
	c.log("mcp client: " + c.server.Name + " answered")
	return nil
}

// end stops the stdio server. Safe to call more than once.
func (c *mcpClient) end() {
	c.mu.Lock()
	session := c.session
	c.session = nil
	c.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
	c.log("mcp client: " + c.server.Name + " ended")
}

// listTools is every tool, as the server described it, through nextCursor: at most 10
// pages and 500 tools.
func (c *mcpClient) listTools() ([]any, error) {
	var items []any
	var cursor string
	for range 10 {
		params := &mcp.ListToolsParams{}
		params.Cursor = cursor
		result, err := c.result(0, func(ctx context.Context, session *mcp.ClientSession) error {
			_, err := session.ListTools(ctx, params)
			return err
		})
		var failure *mcpFailure
		if errors.As(err, &failure) && failure.kind == "refused" && failure.code == CodeMethodNotFound {
			break
		}
		if err != nil {
			return nil, err
		}
		if result == nil {
			break
		}
		page, _ := arr(get(result, "tools"))
		items = append(items, page...)
		cursor, _ = str(get(result, "nextCursor"))
		if cursor == "" || len(items) >= 500 {
			break
		}
	}
	if len(items) > 500 {
		items = items[:500]
	}
	var out []any
	for _, raw := range items {
		if _, ok := str(get(raw, "name")); ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

// toolNames is every tool's name.
func (c *mcpClient) toolNames() ([]string, error) {
	tools, err := c.listTools()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, strOr(get(t, "name")))
	}
	return names, nil
}

// callTool is tools/call's whole result; timeout overrides the client's own.
func (c *mcpClient) callTool(name string, arguments any, timeout time.Duration) (any, error) {
	result, err := c.result(timeout, func(ctx context.Context, session *mcp.ClientSession) error {
		_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		return err
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, &mcpFailure{kind: "notMCP"}
	}
	return result, nil
}

// result preserves application fields in tool replies while the SDK handles MCP.
func (c *mcpClient) result(timeout time.Duration, call func(context.Context, *mcp.ClientSession) error) (any, error) {
	if timeout <= 0 {
		timeout = c.timeout
	}
	c.mu.Lock()
	session := c.session
	c.mu.Unlock()
	if session == nil {
		return nil, &mcpFailure{kind: "stopped", words: "The server is not running."}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	callCtx, raw := mcpclient.Capture(ctx)
	err := call(callCtx, session)
	if reply := raw(); len(reply) != 0 {
		if result, decodeErr := parseJSON(reply); decodeErr == nil {
			return result, nil
		}
		return nil, &mcpFailure{kind: "notMCP"}
	}
	if err != nil {
		return nil, providerMCPFailure(ctx, err)
	}
	return nil, &mcpFailure{kind: "notMCP"}
}

func providerMCPFailure(ctx context.Context, err error) *mcpFailure {
	var rpc *jsonrpc.Error
	switch {
	case ctx.Err() != nil:
		return &mcpFailure{kind: "timeout"}
	case errors.As(err, &rpc):
		return &mcpFailure{kind: "refused", words: rpc.Message, code: int(rpc.Code)}
	case mcpclient.Stopped(err):
		return &mcpFailure{kind: "stopped"}
	default:
		return &mcpFailure{kind: "notMCP"}
	}
}

// mcpEnvironment is RuntimeEnvironment.forMCPServers in the control plane: only what any
// program needs of its own environment, never all of it (#727).
func mcpEnvironment() map[string]string {
	allowed := []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ",
		"LANG", "LANGUAGE", "LC_*", "TERM", "COLORTERM", "XDG_*", "__CF_USER_TEXT_ENCODING",
		"EDITOR", "VISUAL", "PAGER", "SSH_AUTH_SOCK",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
		"DEVELOPER_DIR", "JAVA_HOME", "GOPATH", "GOROOT", "CARGO_HOME", "RUSTUP_HOME", "PYENV_ROOT", "NVM_DIR",
		"AGENTS_*",
	}
	out := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		for _, pattern := range allowed {
			if prefix, ok := strings.CutSuffix(pattern, "*"); ok && strings.HasPrefix(name, prefix) || name == pattern {
				out[name] = value
				break
			}
		}
	}
	return out
}
