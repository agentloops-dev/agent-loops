package sessionadmission

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const (
	hostA    = "10000000-0000-4000-8000-000000000001"
	hostB    = "10000000-0000-4000-8000-000000000002"
	sessionA = "20000000-0000-4000-8000-000000000001"
	sessionB = "20000000-0000-4000-8000-000000000002"
	turnC    = "30000000-0000-4000-8000-000000000003"
)

func TestProjectAdmissionConcurrentClaimsAndRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	newLedger := func() Ledger { return Ledger{Store: store.NewFolder(root), Key: "project.json"} }
	ledger := newLedger()
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	owners := []string{hostA, hostB}
	limits := Limits{Working: 1, Total: 2, Pending: 1}
	if err := ledger.Enroll(ctx, hostA, owners, limits, nil); err != nil {
		t.Fatal(err)
	}
	if state, err := ledger.Snapshot(ctx); err != nil || state.Active {
		t.Fatalf("cutover started without the second host: %#v, %v", state, err)
	}
	if err := ledger.Enroll(ctx, hostB, owners, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}

	type result struct {
		host string
		req  Reserve
		err  error
	}
	answers := make(chan result, 2)
	start := make(chan struct{})
	for _, pair := range [][2]string{{hostA, sessionA}, {hostB, sessionB}} {
		go func() {
			<-start
			req := Reserve{Session: pair[1], Token: pair[1], Total: true, Working: true, Queue: true, At: time.Now().UTC()}
			_, err := newLedger().Reserve(ctx, pair[0], req)
			answers <- result{pair[0], req, err}
		}()
	}
	close(start)
	first, second := <-answers, <-answers
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, ErrWorking) {
		t.Fatalf("one winner and one queued start required, got %v and %v", first.err, second.err)
	}
	ledger = newLedger()
	state, err := ledger.Snapshot(ctx)
	if err != nil || state.Limits != limits || len(state.Sessions) != 1 || state.Working() != 1 || len(state.Starts) != 1 {
		t.Fatalf("limits, active claim and pending start must survive restart: %#v, %v", state, err)
	}
	if err := ledger.Release(ctx, second.host, first.req.Session, first.req.Token, false); !errors.Is(err, ErrOwner) {
		t.Fatalf("another machine tried to release the active claim: %v", err)
	}
	if err := ledger.Release(ctx, first.host, first.req.Session, first.req.Token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, second.host, second.req); err != nil {
		t.Fatalf("queued start could not claim the released place: %v", err)
	}
	if err := ledger.Release(ctx, second.host, second.req.Session, second.req.Token, false); err != nil {
		t.Fatal(err)
	}
	resume := Reserve{Session: first.req.Session, Token: turnC, Working: true, At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, first.host, resume); err != nil {
		t.Fatalf("an admitted session must resume while total is full: %v", err)
	}
	if err := ledger.Release(ctx, first.host, first.req.Session, first.req.Token, false); err != nil {
		t.Fatal(err)
	}
	if claim, err := ledger.Reserve(ctx, first.host, resume); err != nil || claim.Working != turnC {
		t.Fatalf("a stale release altered the new turn: %#v, %v", claim, err)
	}
}

// Each wake of a wait takes the working place again with a new token. Those turns
// must not use the budget for starts, and an older turn token must not come back (#8356).
func TestProjectAdmissionTurnsDoNotUseTheStartBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, Limits{Working: 2, Total: 2, Pending: 1}, nil); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	start := Reserve{Session: sessionA, Token: sessionA, Total: true, Working: true, At: at}
	if _, err := ledger.Reserve(ctx, hostA, start); err != nil {
		t.Fatal(err)
	}
	token := start.Token
	var first Reserve
	for i := range maxReceipts + 10 {
		if err := ledger.Release(ctx, hostA, sessionA, token, false); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Millisecond)
		turn := Reserve{Session: sessionA, Token: testUUID(i), Working: true, At: at}
		if _, err := ledger.Reserve(ctx, hostA, turn); err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		if i == 0 {
			first = turn
		}
		token = turn.Token
	}
	state, err := ledger.Snapshot(ctx)
	if err != nil || len(state.Receipts) != 2 {
		t.Fatalf("want the start's receipt and the newest turn's only, got %d, %v", len(state.Receipts), err)
	}
	if err := ledger.Release(ctx, hostA, sessionA, token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, hostA, first); !errors.Is(err, ErrStale) {
		t.Fatalf("a late retry of an older turn token took a place: %v", err)
	}
	next := Reserve{Session: sessionB, Token: sessionB, Total: true, Working: true, At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, hostA, next); err != nil {
		t.Fatalf("a new start was refused after many turns: %v", err)
	}
}

// A ledger written before turns were marked holds turn receipts that count as starts.
// They stop counting once the ledger is next written (#8356).
func TestProjectAdmissionUnmarkedTurnReceiptsStopCounting(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	r := Record{
		Sessions: map[string]Claim{sessionA: {Host: hostA, Total: sessionA}},
		Receipts: map[string]Receipt{sessionA: {Session: sessionA, Host: hostA, At: now}},
	}
	for i := range maxReceipts {
		r.Receipts[testUUID(i)] = Receipt{Session: sessionA, Host: hostA, At: now}
	}
	r.pruneReceipts(now)
	if got := r.starts(); got != 1 {
		t.Fatalf("want one start, got %d", got)
	}
}

func TestProjectAdmissionImportsExistingOverLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := l.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := l.Enroll(ctx, hostA, []string{hostA}, Limits{Working: 1, Total: 1, Pending: 1},
		map[string]Claim{sessionA: {Total: sessionA}, sessionB: {Total: sessionB}}); err != nil {
		t.Fatal(err)
	}
	req := Reserve{Session: turnC, Token: turnC, At: time.Now().UTC(), Total: true}
	if _, err := l.Reserve(ctx, hostA, req); !errors.Is(err, ErrTotal) {
		t.Fatalf("restore exceeded total: %v", err)
	}
	if err := l.Release(ctx, hostA, sessionA, sessionA, true); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(ctx, hostA, sessionB, sessionB, true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Reserve(ctx, hostA, req); err != nil {
		t.Fatalf("restore did not use the released place: %v", err)
	}
}

// An owner that never enrolls must not hold the project: the control plane lists only
// the machines that are online, so the ledger activates without it, and the machine
// enrolls with its inventory when it connects (#8224).
func TestProjectAdmissionActivatesWithoutAnOwnerThatNeverEnrolls(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	l := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := l.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	online := []string{hostA}
	if err := l.Enroll(ctx, hostA, []string{hostA, hostB}, Limits{Working: 1, Total: 3, Pending: 1}, nil); err != nil {
		t.Fatal(err)
	}
	// A snapshot with the second machine in the list leaves the ledger preparing.
	if answer, err := l.Apply(ctx, hostA, []string{hostA, hostB}, Request{Operation: Snapshot}); err != nil || answer.Active {
		t.Fatalf("an owner that has not enrolled must hold activation while it is listed: %#v, %v", answer, err)
	}
	answer, err := l.Apply(ctx, hostA, online, Request{Operation: Snapshot})
	if err != nil || !answer.Active || answer.Limits.Working != 1 {
		t.Fatalf("the online owner alone must activate the ledger: %#v, %v", answer, err)
	}
	req := Reserve{Session: sessionA, Token: sessionA, At: time.Now().UTC(), Total: true, Working: true}
	if _, err := l.Reserve(ctx, hostA, req); err != nil {
		t.Fatalf("a start on the online machine must be admitted: %v", err)
	}
	req = Reserve{Session: sessionB, Token: sessionB, At: time.Now().UTC(), Total: true}
	if _, err := l.Reserve(ctx, hostB, req); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a machine that has not enrolled must not reserve: %v", err)
	}
	// The late machine enrolls into the active ledger, with a session it already has.
	if err := l.Enroll(ctx, hostB, []string{hostA, hostB}, DefaultLimits(), map[string]Claim{sessionB: {Total: sessionB}}); err != nil {
		t.Fatalf("a late machine must enroll: %v", err)
	}
	state, err := l.Snapshot(ctx)
	if err != nil || len(state.Sessions) != 2 || state.Sessions[sessionB].Host != hostB {
		t.Fatalf("the late machine's inventory must be imported: %#v, %v", state, err)
	}
	if _, err := l.Reserve(ctx, hostB, Reserve{Session: turnC, Token: turnC, At: time.Now().UTC(), Total: true}); err != nil {
		t.Fatalf("the enrolled late machine must reserve: %v", err)
	}
}

func testUUID(i int) string { return fmt.Sprintf("40000000-0000-4000-8000-%012d", i) }
