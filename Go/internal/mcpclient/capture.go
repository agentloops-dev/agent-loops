// Package mcpclient contains transport adapters shared by the MCP clients.
package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type resultKey struct{}

// Capture returns a context that records the original result of a single SDK
// call. Some callers consume extension fields outside the SDK's typed results.
func Capture(ctx context.Context) (context.Context, func() json.RawMessage) {
	result := make(chan json.RawMessage, 1)
	return context.WithValue(ctx, resultKey{}, result), func() json.RawMessage {
		select {
		case raw := <-result:
			return raw
		default:
			return nil
		}
	}
}

// Transport preserves wire results while leaving request dispatch to the SDK.
// Negotiated is called with the legacy initialize response's protocol version.
type Transport struct {
	mcp.Transport
	Negotiated func(string)
}

func (t Transport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &connection{Connection: conn, negotiated: t.Negotiated, pending: make(map[jsonrpc.ID]pendingCall)}, nil
}

type pendingCall struct {
	result     chan json.RawMessage
	initialize bool
}

type connection struct {
	mcp.Connection
	negotiated func(string)
	mu         sync.Mutex
	pending    map[jsonrpc.ID]pendingCall
}

func (c *connection) Write(ctx context.Context, msg jsonrpc.Message) error {
	if req, ok := msg.(*jsonrpc.Request); ok && req.IsCall() {
		result, _ := ctx.Value(resultKey{}).(chan json.RawMessage)
		initialize := req.Method == "initialize"
		if result != nil || initialize {
			c.mu.Lock()
			c.pending[req.ID] = pendingCall{result, initialize}
			c.mu.Unlock()
			context.AfterFunc(ctx, func() {
				c.mu.Lock()
				delete(c.pending, req.ID)
				c.mu.Unlock()
			})
		}
	}
	return c.Connection.Write(ctx, msg)
}

func (c *connection) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	resp, ok := msg.(*jsonrpc.Response)
	if !ok {
		return msg, err
	}
	c.mu.Lock()
	call := c.pending[resp.ID]
	delete(c.pending, resp.ID)
	c.mu.Unlock()
	if call.result != nil {
		call.result <- resp.Result
	}
	if call.initialize && c.negotiated != nil {
		var result struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(resp.Result, &result) == nil {
			c.negotiated(result.ProtocolVersion)
		}
	}
	return msg, err
}

// Stopped reports a lost stdio peer, including an exit racing a pipe write.
func Stopped(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, mcp.ErrConnectionClosed)
}
