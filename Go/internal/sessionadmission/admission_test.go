package sessionadmission

import (
	"context"
	"errors"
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
