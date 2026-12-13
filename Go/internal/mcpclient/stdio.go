package mcpclient

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// StdioTransport feeds an MCP subprocess's pipes into the SDK's IOTransport.
// Connector stdout can contain startup banners, which are skipped per line.
type StdioTransport struct {
	Command      *exec.Cmd
	StopOnCancel bool
}

func (t StdioTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	stdout, err := t.Command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := t.Command.StdinPipe()
	if err != nil {
		_ = stdout.Close()
		return nil, err
	}
	if err := t.Command.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	stop := func() bool { return false }
	if t.StopOnCancel {
		stop = context.AfterFunc(ctx, func() { _ = t.Command.Process.Kill() })
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), mcp.DefaultMaxLineLength)
	transport := &mcp.IOTransport{
		Reader: &stdioReader{ReadCloser: stdout, scanner: scanner},
		Writer: &stdioWriter{WriteCloser: stdin, cmd: t.Command, stop: stop},
	}
	return transport.Connect(ctx)
}

type stdioReader struct {
	io.ReadCloser
	scanner *bufio.Scanner
	line    []byte
}

func (r *stdioReader) Read(p []byte) (int, error) {
	for len(r.line) == 0 {
		if !r.scanner.Scan() {
			if err := r.scanner.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		line := r.scanner.Bytes()
		if _, err := jsonrpc.DecodeMessage(line); err == nil {
			r.line = append(append(r.line[:0], line...), '\n')
		}
	}
	n := copy(p, r.line)
	r.line = r.line[n:]
	return n, nil
}

type stdioWriter struct {
	io.WriteCloser
	cmd  *exec.Cmd
	stop func() bool
}

func (w *stdioWriter) Close() error {
	defer w.stop()
	err := w.WriteCloser.Close()
	done := make(chan struct{})
	go func() {
		_ = w.cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return err
	case <-timer.C:
	}
	_ = w.cmd.Process.Signal(syscall.SIGTERM)
	timer.Reset(time.Second)
	select {
	case <-done:
		return err
	case <-timer.C:
	}
	killErr := w.cmd.Process.Kill()
	<-done
	return errors.Join(err, killErr)
}
