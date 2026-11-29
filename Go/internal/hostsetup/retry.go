package hostsetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type setupRetry struct {
	deadline time.Time
	delay    time.Duration
	last     error
}

func (r *setupRetry) attemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if r.deadline.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, r.deadline)
}

func (r *setupRetry) wait(ctx context.Context, err error, firstDelay time.Duration, report func(time.Time, string)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !r.deadline.IsZero() && errors.Is(err, context.DeadlineExceeded) && !time.Now().Before(r.deadline) {
		return r.last
	}
	if !setupNetworkError(err) {
		return err
	}
	r.last = err
	now := time.Now()
	if r.deadline.IsZero() {
		r.deadline = now.Add(controllink.JoinRetryWindow)
		r.delay = firstDelay
	}
	//nolint:gosec // G404: jitter does not protect a secret.
	wait := min(r.delay+rand.N(r.delay/4+1), 30*time.Second)
	next := now.Add(wait)
	if !next.Before(r.deadline) {
		return err
	}
	report(next, fmt.Sprintf("Trying again in %g s: %s", max(1, wait.Round(time.Second).Seconds()), err))
	r.delay = min(2*r.delay, 30*time.Second)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(next)):
		if !time.Now().Before(r.deadline) {
			return err
		}
		return ctx.Err()
	}
}

var setupHTTPStatus = regexp.MustCompile(`(?i)\b(?:answered |http[ /]+(?:status[ :]+)?|status(?: code)?[ :=]+|unexpected status |api error[: ]+|\bE)(408|429|500|502|503|504)\b|\b(408 Request Timeout|429 Too Many Requests|500 Internal Server Error|502 Bad Gateway|503 Service Unavailable|504 Gateway Timeout)\b`)

func setupNetworkError(err error) bool {
	var project projectNetworkError
	var dns *net.DNSError
	var socket *net.OpError
	if errors.As(err, &project) || errors.As(err, &dns) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.As(err, &socket) && (socket.Timeout() || socket.Net == "unix" && errors.Is(socket, syscall.ENOENT)) {
		return true
	}
	for _, errno := range []syscall.Errno{syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ETIMEDOUT, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.EPIPE} {
		if errors.Is(err, errno) {
			return true
		}
	}
	words := strings.ToLower(err.Error())
	if setupHTTPStatus.MatchString(words) {
		return true
	}
	for _, phrase := range []string{
		"couldn’t reach the internet to download", "no such host", "name resolution", "could not resolve host",
		"connection refused", "connection reset", "connection timed out", "network is unreachable",
		"i/o timeout", "client.timeout exceeded", "context deadline exceeded", "tls handshake timeout", "unexpected eof", "econnreset", "econnrefused", "etimedout",
		"enotfound", "eai_again", "network error", "error sending request", "this machine is not connected to the control plane",
	} {
		if strings.Contains(words, phrase) {
			return true
		}
	}
	return false
}

func (r *Reporter) retry(step wire.MachineSetupStepID, next time.Time, detail string) {
	r.sayAt(wire.MachineSetupReport{Step: step, State: wire.MachineSetupStateWaiting,
		Detail: new(cut(detail, detailMost))}, &next)
}
