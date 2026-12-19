package hostsetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type setupRetry struct {
	deadline time.Time
	delay    time.Duration
	last     error
	wake     func(time.Time) bool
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
	timer := time.NewTimer(time.Until(next))
	defer timer.Stop()
	var check <-chan time.Time
	if r.wake != nil {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		check = tick.C
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-check:
			if r.wake(next) && time.Now().Before(r.deadline) {
				return ctx.Err()
			}
		case <-timer.C:
			if !time.Now().Before(r.deadline) {
				return err
			}
			return ctx.Err()
		}
	}
}

// A step can run in the installer process. The marker crosses that process boundary
// and names one scheduled retry, so a later backoff cannot use a previous click.
func retryMarker(root string, step wire.MachineSetupStepID) string {
	return filepath.Join(root, "setup-retry-"+string(step))
}

// WakeScheduledRetry asks the installer to bring forward the displayed retry.
func WakeScheduledRetry(root string, step wire.MachineSetupStepID, at wire.Date) error {
	switch step {
	case wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects,
		wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke:
		// store-bounds: not a store: one fixed-size marker per retrying step, overwritten in place.
		return store.WriteAtomically(retryMarker(root, step), strconv.AppendFloat(nil, float64(at), 'f', -1, 64), 0o600)
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
		wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDUser:
		return nil // No retry waits on these.
	default:
		return nil
	}
}

func (r *Reporter) retryWake(step wire.MachineSetupStepID) func(time.Time) bool {
	return func(at time.Time) bool {
		data, err := os.ReadFile(retryMarker(r.root, step))
		if err != nil {
			return false
		}
		when, err := strconv.ParseFloat(string(data), 64)
		return err == nil && at.Sub(wire.Date(when).Time()).Abs() < time.Millisecond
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
	r.sayAt(&wire.MachineSetupReport{Step: step, State: wire.MachineSetupStateWaiting,
		Detail: new(cut(detail, detailMost))}, &next)
}
