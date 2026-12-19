package sessionadmission

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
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
	limits := Limits{Working: 1, Total: 1, Pending: 1}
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
			_, err := newLedger().Reserve(ctx, pair[0], &req)
			answers <- result{pair[0], req, err}
		}()
	}
	close(start)
	first, second := <-answers, <-answers
	if first.err != nil {
		first, second = second, first
	}
	// At the total an agent's start is refused, and nothing is queued (#8542).
	if first.err != nil || !errors.Is(second.err, ErrTotal) {
		t.Fatalf("one winner and one refused start required, got %v and %v", first.err, second.err)
	}
	ledger = newLedger()
	state, err := ledger.Snapshot(ctx)
	if err != nil || state.Limits != limits || len(state.Sessions) != 1 || state.Working() != 1 || len(state.Starts) != 0 {
		t.Fatalf("limits and the active claim must survive restart, with no pending start: %#v, %v", state, err)
	}
	if err := ledger.Release(ctx, second.host, first.req.Session, first.req.Token, false); !errors.Is(err, ErrOwner) {
		t.Fatalf("another machine tried to release the active claim: %v", err)
	}
	if err := ledger.Release(ctx, first.host, first.req.Session, first.req.Token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, second.host, &second.req); !errors.Is(err, ErrTotal) {
		t.Fatalf("a free working place must not admit a start past the total: %v", err)
	}
	resume := Reserve{Session: first.req.Session, Token: turnC, Working: true, At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, first.host, &resume); err != nil {
		t.Fatalf("an admitted session must resume while total is full: %v", err)
	}
	if err := ledger.Release(ctx, first.host, first.req.Session, first.req.Token, false); err != nil {
		t.Fatal(err)
	}
	if claim, err := ledger.Reserve(ctx, first.host, &resume); err != nil || claim.Working != turnC {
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
	if _, err := l.Reserve(ctx, hostA, &req); !errors.Is(err, ErrTotal) {
		t.Fatalf("restore exceeded total: %v", err)
	}
	if err := l.Release(ctx, hostA, sessionA, sessionA, true); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(ctx, hostA, sessionB, sessionB, true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Reserve(ctx, hostA, &req); err != nil {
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
	if _, err := l.Reserve(ctx, hostA, &req); err != nil {
		t.Fatalf("a start on the online machine must be admitted: %v", err)
	}
	req = Reserve{Session: sessionB, Token: sessionB, At: time.Now().UTC(), Total: true}
	if _, err := l.Reserve(ctx, hostB, &req); !errors.Is(err, ErrUnavailable) {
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
	if _, err := l.Reserve(ctx, hostB, &Reserve{Session: turnC, Token: turnC, At: time.Now().UTC(), Total: true}); err != nil {
		t.Fatalf("the enrolled late machine must reserve: %v", err)
	}
}

func TestProjectAdmissionReplaysCommittedReceipt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}
	req := Reserve{Session: sessionA, Token: turnC, Total: true, Working: true, At: time.Now().UTC()}
	claim, err := ledger.Reserve(ctx, hostA, &req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ledger.Reserve(ctx, hostA, &req)
	if err != nil || got != claim {
		t.Fatalf("replay = %#v, %v, want %#v", got, err, claim)
	}
}

func TestProjectAdmissionRejectsCancelledReceipt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}
	req := Reserve{Session: sessionA, Token: turnC, Total: true, Queue: true, Hold: ErrWorkflow.Error(), At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, hostA, &req); !errors.Is(err, ErrWorkflow) {
		t.Fatalf("reserve with hold: %v, want %v", err, ErrWorkflow)
	}
	if err := ledger.CancelStart(ctx, hostA, req.Session, req.Token); err != nil {
		t.Fatal(err)
	}
	req.Hold = ""
	if _, err := ledger.Reserve(ctx, hostA, &req); !errors.Is(err, ErrStale) {
		t.Fatalf("replay after cancel: %v, want %v", err, ErrStale)
	}
}

// Each wake from a wait gives back the working place and takes it again with a new token
// (#8081). Those turns are not starts: they must not fill the 24-hour start bound (#8356),
// and a late retry of an older token must not take a place again.
func TestProjectAdmissionTurnsDoNotUseTheStartBound(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	start := Reserve{Session: sessionA, Token: sessionA, Total: true, Working: true, At: at}
	if _, err := ledger.Reserve(ctx, hostA, &start); err != nil {
		t.Fatal(err)
	}
	token := sessionA
	var first Reserve
	for i := range maxReceipts + 5 {
		if err := ledger.Release(ctx, hostA, sessionA, token, false); err != nil {
			t.Fatalf("release %d: %v", i, err)
		}
		at = at.Add(time.Millisecond)
		token = records.NewUUID()
		req := Reserve{Session: sessionA, Token: token, Working: true, At: at}
		if i == 0 {
			first = req
		}
		if _, err := ledger.Reserve(ctx, hostA, &req); err != nil {
			t.Fatalf("turn %d could not take its working place: %v", i, err)
		}
	}
	state, err := ledger.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Receipts) != 2 {
		t.Fatalf("one start and one working receipt must be kept, got %d", len(state.Receipts))
	}
	if err := ledger.Release(ctx, hostA, sessionA, token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, hostA, &first); !errors.Is(err, ErrStale) {
		t.Fatalf("a late retry of an older working token: %v, want %v", err, ErrStale)
	}
	other := Reserve{Session: sessionB, Token: sessionB, Total: true, Working: true, At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, hostA, &other); err != nil {
		t.Fatalf("a new start after many turns: %v", err)
	}
}

// A record written before #8356 kept one receipt for each working place. Those count as
// one start for their session, so the record does not stay full for 24 hours.
func TestProjectAdmissionOldWorkingReceiptsCountOnce(t *testing.T) {
	t.Parallel()
	r := &Record{Receipts: map[string]Receipt{}}
	at := time.Now().UTC()
	for range maxReceipts {
		r.Receipts[records.NewUUID()] = Receipt{Session: sessionA, Host: hostA, At: at}
	}
	r.Receipts[records.NewUUID()] = Receipt{Session: sessionB, Host: hostA, At: at, Working: true}
	if got := r.startsInWindow(); got != 1 {
		t.Fatalf("starts in the window: %d, want 1", got)
	}
}

// A full receipts window refuses new starts, never a cancel (#8344): a queued start that
// waits there can still be stopped or archived, and it leaves the queue.
func TestProjectAdmissionCancelsWithTheReceiptsWindowFull(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if err := ledger.update(ctx, func(r *Record) (bool, error) {
		if r.Receipts == nil {
			r.Receipts = map[string]Receipt{}
		}
		if r.Starts == nil {
			r.Starts = map[string]Start{}
		}
		for range maxReceipts {
			r.Receipts[records.NewUUID()] = Receipt{Session: records.NewUUID(), Host: hostA, At: at}
		}
		r.Starts[sessionB] = Start{Host: hostA, Request: sessionB, At: at, Wait: ErrWorking.Error()}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.CancelStart(ctx, hostA, sessionB, sessionB); err != nil {
		t.Fatalf("a full window refused the cancel: %v", err)
	}
	state, err := ledger.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Starts[sessionB]; ok {
		t.Fatal("the cancelled start is still queued")
	}
	if len(state.Receipts) > maxReceipts {
		t.Fatalf("the cancel grew the receipts past their bound: %d", len(state.Receipts))
	}
}

// A person's start (Override) is never queued and never refused (#8341, #8542): with the
// total full it takes its places at once, and the places still count, so a helper's start
// is refused at the total, with no queue, and nothing limits how many work.
func TestProjectAdmissionOverrideStartsPastEveryLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	l := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := l.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := l.Enroll(ctx, hostA, []string{hostA}, Limits{Working: 1, Total: 1, Pending: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Apply(ctx, hostA, []string{hostA}, Request{Operation: Snapshot}); err != nil {
		t.Fatal(err)
	}
	helper := func(session string) Reserve {
		return Reserve{Session: session, Token: session, At: time.Now().UTC(), Total: true, Working: true, Queue: true}
	}
	const (
		helperQueued  = "20000000-0000-4000-8000-000000000003"
		helperRefused = "20000000-0000-4000-8000-000000000004"
		helperLater   = "20000000-0000-4000-8000-000000000005"
	)
	if _, err := l.Reserve(ctx, hostA, new(helper(sessionA))); err != nil {
		t.Fatalf("the first start must be admitted: %v", err)
	}
	if _, err := l.Reserve(ctx, hostA, new(helper(helperQueued))); !errors.Is(err, ErrTotal) {
		t.Fatalf("a helper past the total limit must be refused: %v", err)
	}
	answer, err := l.Apply(ctx, hostA, []string{hostA}, Request{Operation: ReservePlaces, Reservation: helper(helperRefused)})
	if err != nil || answer.Wait != ErrTotal.Error() || answer.Limits.Total != 1 || answer.Total != 1 {
		t.Fatalf("the refusal must carry the limit and the count: %#v, %v", answer, err)
	}

	person := Reserve{Session: sessionB, Token: sessionB, At: time.Now().UTC(), Total: true, Working: true, Override: true}
	claim, err := l.Reserve(ctx, hostA, &person)
	if err != nil || claim.Total != sessionB || claim.Working != sessionB {
		t.Fatalf("a person's start must take its places with every limit full: %#v, %v", claim, err)
	}
	state, err := l.Snapshot(ctx)
	if err != nil || len(state.Sessions) != 2 || state.Working() != 2 || len(state.Starts) != 0 {
		t.Fatalf("the person's places must count, and no helper is queued: %#v, %v", state, err)
	}
	if _, ok := state.Starts[sessionB]; ok {
		t.Fatal("a person's start must not be queued")
	}
	if _, err := l.Reserve(ctx, hostA, new(helper(helperLater))); !errors.Is(err, ErrTotal) {
		t.Fatalf("a helper after the person's start must still be refused at the total: %v", err)
	}
	if _, err := l.Reserve(ctx, hostA, &Reserve{Session: helperLater, Token: helperLater, At: time.Now().UTC(),
		Total: true, Working: true, Queue: true, Override: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an override that also asks to queue must be refused as invalid: %v", err)
	}
}

// Nothing limits how many sessions work at once (#8542): with a working limit of 1, a
// second admitted session takes its working place below the total.
func TestProjectAdmissionHasNoWorkingLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	l := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := l.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := l.Enroll(ctx, hostA, []string{hostA}, Limits{Working: 1, Total: 3, Pending: 1}, nil); err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{sessionA, sessionB} {
		req := Reserve{Session: session, Token: session, At: time.Now().UTC(), Total: true, Working: true, Queue: true}
		if _, err := l.Reserve(ctx, hostA, &req); err != nil {
			t.Fatalf("a start below the total must take its working place: %v", err)
		}
	}
	if state, err := l.Snapshot(ctx); err != nil || state.Working() != 2 {
		t.Fatalf("both sessions must work: %#v, %v", state, err)
	}
}

// A start that waited from before #8542 is refused at the total when it is tried again,
// and its pending start is dropped.
func TestProjectAdmissionDropsAnOldPendingStartAtTheTotal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	l := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	if err := l.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := l.Enroll(ctx, hostA, []string{hostA}, Limits{Working: 1, Total: 1, Pending: 1}, nil); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if _, err := l.Reserve(ctx, hostA, &Reserve{Session: sessionA, Token: sessionA, At: at, Total: true, Working: true}); err != nil {
		t.Fatal(err)
	}
	err := l.update(ctx, func(r *Record) (bool, error) {
		r.Starts[sessionB] = Start{Host: hostA, Request: sessionB, At: at, Wait: ErrTotal.Error()}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	old := Reserve{Session: sessionB, Token: sessionB, At: at, Total: true, Working: true, Queue: true}
	if _, err := l.Reserve(ctx, hostA, &old); !errors.Is(err, ErrTotal) {
		t.Fatalf("the old pending start must be refused: %v", err)
	}
	if state, err := l.Snapshot(ctx); err != nil || len(state.Starts) != 0 {
		t.Fatalf("the old pending start must be dropped: %#v, %v", state, err)
	}
}

func TestZeroTotalRefusesAgentStarts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewMemory(), Key: "project.json"}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	limits := DefaultLimits()
	limits.Total = 0
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, limits, nil); err != nil {
		t.Fatal(err)
	}
	req := Reserve{Session: sessionA, Token: sessionA, Total: true, At: time.Now().UTC()}
	if _, err := ledger.Reserve(ctx, hostA, &req); !errors.Is(err, ErrTotal) {
		t.Fatalf("agent start with a zero total: %v", err)
	}
	req.Override = true
	if _, err := ledger.Reserve(ctx, hostA, &req); err != nil {
		t.Fatalf("person's start with a zero total: %v", err)
	}
}
