package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

// enrolEvery is the first retry delay and the interval for looking for a replacement code.
var enrolEvery = time.Second

const enrolMaxDelay = 30 * time.Second

// enrol retries a code within the join window. It waits for a replacement
// after a refusal or when the window ends.
func enrol(ctx context.Context, code string, codeFile string,
	try func(context.Context, *controllink.Code) (*controllink.Membership, error)) *controllink.Membership {
	for ctx.Err() == nil {
		if member := enrolCode(ctx, code, try); member != nil {
			return member
		}
		for ctx.Err() == nil {
			if !waitToEnrol(ctx, enrolEvery) {
				return nil
			}
			if b, err := os.ReadFile(codeFile); err == nil {
				if fresh := strings.TrimSpace(string(b)); fresh != "" && fresh != code {
					log.Printf("a new host code: enrolling with it")
					code = fresh
					break
				}
			}
		}
	}
	return nil
}

func enrolCode(ctx context.Context, code string,
	try func(context.Context, *controllink.Code) (*controllink.Membership, error)) *controllink.Membership {
	c, err := controllink.ParseCode(code)
	if err != nil {
		log.Printf("the host code: %v; waiting for a new one", err)
		return nil
	}
	member, err := try(ctx, c)
	if err == nil {
		return member
	}
	ctx, cancel := context.WithTimeout(ctx, controllink.JoinRetryWindow)
	defer cancel()
	for delay := enrolEvery; ctx.Err() == nil; delay = min(2*delay, enrolMaxDelay) {
		if why, ok := refusedForGood(err); ok {
			log.Printf("could not enrol: the control plane refused the host code (%s); waiting for a new one", why)
			return nil
		}
		wait := min(delay+rand.N(delay/4+1), enrolMaxDelay) //nolint:gosec // G404: jitter does not protect a secret
		log.Printf("could not enrol: %v; trying again in %s", err, wait.Round(time.Millisecond))
		if !waitToEnrol(ctx, wait) {
			break
		}
		member, err = try(ctx, c)
		if err == nil {
			return member
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		log.Printf("could not enrol after %s: %v; waiting for a new host code", controllink.JoinRetryWindow, err)
	}
	return nil
}

func waitToEnrol(ctx context.Context, delay time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return ctx.Err() == nil
	}
}

// refusedForGood says why the control plane will never take this code again.
func refusedForGood(err error) (string, bool) {
	// A code for another control plane than the one the organisation pins (#998, FR-027).
	var pinned *agentsd.PinRefused
	if errors.As(err, &pinned) {
		return pinned.Words, true
	}
	var r *controllink.Refusal
	if !errors.As(err, &r) {
		return "", false
	}
	switch r.Reason {
	case controllink.Expired, controllink.Spent, controllink.Unknown, controllink.Forgotten, controllink.BadProof,
		controllink.WrongControlPlane, controllink.BadMessage:
		return r.Reason, true
	}
	return "", false
}

// joinStatusFile is HostJoinFile.name (#113): how this host's join stands, for Agents Host
// and the control plane beside it, which show its problem while it keeps failing.
const joinStatusFile = "control-join.json"

// joinProblem is the problem the last run's control-join.json says, or "".
func joinProblem(root string) string {
	var said struct {
		Problem *string `json:"problem"`
	}
	b, err := os.ReadFile(filepath.Join(root, joinStatusFile))
	if err != nil || json.Unmarshal(b, &said) != nil || said.Problem == nil {
		return ""
	}
	return *said.Problem
}

// writeJoinStatus is HostJoinFile.write: the uplink's state and why its last dial failed,
// so a host refused for ever says why where a person looks (#1996). Dates without
// fractions, as Swift's ISO 8601 decoder reads them.
func writeJoinStatus(root string, connected bool, problem string) {
	type status struct {
		Member    bool    `json:"member"`
		Connected bool    `json:"connected"`
		Problem   *string `json:"problem,omitempty"`
		At        string  `json:"at"`
	}
	said := status{Member: true, Connected: connected, At: time.Now().UTC().Format(time.RFC3339)}
	if problem != "" {
		said.Problem = &problem
	}
	data, err := json.Marshal(struct {
		PID    int    `json:"pid"`
		Status status `json:"status"`
	}{os.Getpid(), said})
	if err != nil {
		return
	}
	file := filepath.Join(root, joinStatusFile)
	// store-bounds: not a store: the join status of this run, with its pid, for Agents Host.
	if err := os.WriteFile(file+".tmp", data, 0o600); err == nil {
		if err := os.Rename(file+".tmp", file); err != nil {
			log.Printf("%s: %v", joinStatusFile, err)
		}
	}
}
