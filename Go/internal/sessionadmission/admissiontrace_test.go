package sessionadmission

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// admissionTrace logs the ledger after each call as a row for
// specs/9306-project-admission/model/AdmissionTrace.tla. Tokens are the model's 1..5: odd
// tokens belong to host A, even ones to host B, and 3 is a person's start.
type admissionTrace struct {
	t      *testing.T
	ledger func() Ledger
	tokens []string
}

func (tr *admissionTrace) index(token string) int { return slices.Index(tr.tokens, token) + 1 }

func (tr *admissionTrace) host(n int) string {
	if n%2 == 1 {
		return hostA
	}
	return hostB
}

// reserve asks for a start's places with Apply, as the host's admissionCall does.
func (tr *admissionTrace) reserve(n int, req *Reserve) string {
	tr.t.Helper()
	answer, err := tr.ledger().Apply(tr.t.Context(), tr.host(n), nil, Request{Operation: ReservePlaces, Reservation: *req})
	switch {
	case errors.Is(err, ErrStale):
		return "stale"
	case errors.Is(err, ErrReceipts):
		return "receipts"
	case err != nil:
		tr.t.Fatalf("reserve %d: %v", n, err)
	case answer.Wait == ErrTotal.Error():
		return "refused"
	case answer.Wait == ErrMachine.Error() || answer.Wait == ErrWorkflow.Error():
		return "wait"
	case answer.Wait != "":
		tr.t.Fatalf("reserve %d: unexpected wait %q", n, answer.Wait)
	}
	return "admitted"
}

func (tr *admissionTrace) cancel(n int) string {
	tr.t.Helper()
	token := tr.tokens[n-1]
	if _, err := tr.ledger().Apply(tr.t.Context(), tr.host(n), nil, Request{Operation: Cancel,
		Reservation: Reserve{Session: token, Token: token}}); err != nil {
		tr.t.Fatalf("cancel %d: %v", n, err)
	}
	return "ok"
}

func (tr *admissionTrace) start(n int, at time.Time, hold string) *Reserve {
	token := tr.tokens[n-1]
	if n == 3 {
		return &Reserve{Session: token, Token: token, At: at, Total: true, Working: true, Override: true}
	}
	return &Reserve{Session: token, Token: token, At: at, Total: true, Working: true, Queue: true, Hold: hold}
}

// record logs one row: the ledger step and the record after it.
func (tr *admissionTrace) record(op string, n int, res string) {
	tr.t.Helper()
	r, err := tr.ledger().Snapshot(tr.t.Context())
	if err != nil {
		tr.t.Fatal(err)
	}
	set := func(keys []string) string {
		var ns []string
		for _, k := range keys {
			if i := tr.index(k); i > 0 {
				ns = append(ns, strconv.Itoa(i))
			}
		}
		slices.Sort(ns)
		return "{" + strings.Join(ns, ", ") + "}"
	}
	kinds := make([]string, len(tr.tokens))
	for i := range kinds {
		kinds[i] = `"none"`
	}
	for token, receipt := range r.Receipts {
		i := tr.index(token)
		switch {
		case receipt.Working:
			continue
		case i == 0:
			tr.t.Fatalf("a start receipt for a token the trace did not make: %s", token)
		case receipt.Cancelled:
			kinds[i-1] = `"cancelled"`
		default:
			kinds[i-1] = `"start"`
		}
	}
	tr.t.Logf("TLC row admission [op |-> %q, tok |-> %d, res |-> %q, claims |-> %s, pend |-> %s, rcpt |-> <<%s>>, window |-> %d]",
		op, n, res, set(slices.Collect(maps.Keys(r.Sessions))), set(slices.Collect(maps.Keys(r.Starts))),
		strings.Join(kinds, ", "), r.startsInWindow())
}

// TestProjectAdmissionTrace drives the ledger through what two hosts do with one project
// (#9306): a start that waits for a hold and is cancelled, a retry of it after the host
// restarts, a commit whose answer is lost and its retry, a wake, a person's start and an
// agent's start at the total, a release, and a cancel after a commit whose answer was lost.
// specs/9306-project-admission/model/validate-trace.sh replays the rows.
func TestProjectAdmissionTrace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	tr := &admissionTrace{t: t, ledger: func() Ledger { return Ledger{Store: store.NewFolder(root), Key: "project.json"} }}
	for i := range 5 {
		tr.tokens = append(tr.tokens, fmt.Sprintf("40000000-0000-4000-8000-00000000000%d", i+1))
	}
	ledger := tr.ledger()
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	owners := []string{hostA, hostB}
	for _, host := range owners {
		if err := ledger.Enroll(ctx, host, owners, Limits{Working: 1, Total: 2, Pending: 5}, nil); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()

	// Host B's start waits for machine capacity, and a person cancels it.
	two := tr.start(2, now, ErrMachine.Error())
	tr.record("reserve", 2, tr.reserve(2, two))
	tr.record("cancel", 2, tr.cancel(2))
	// Host B stopped before it removed the intent: after its restart it asks again, and the
	// cancelled receipt answers.
	tr.ledger = func() Ledger { return Ledger{Store: store.NewFolder(root), Key: "project.json"} }
	two.Hold = ""
	tr.record("reserve", 2, tr.reserve(2, two))

	// Host A's start is committed and its answer is lost; the retry with the same token
	// gets the same claim.
	one := tr.start(1, now, "")
	if res := tr.reserve(1, one); res != "admitted" {
		t.Fatalf("first start: %s", res)
	}
	tr.record("reserve", 1, "admitted")
	tr.record("reserve", 1, tr.reserve(1, one))

	// The session's wait wakes: a working place with a new token, which is not a start.
	wake := "50000000-0000-4000-8000-000000000001"
	if err := ledger.Release(ctx, hostA, one.Session, one.Token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, hostA, &Reserve{Session: one.Session, Token: wake, Working: true, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	tr.record("wake", 1, "admitted")

	// A person's start takes the second place; an agent's start at the total is refused.
	tr.record("reserve", 3, tr.reserve(3, tr.start(3, now, "")))
	tr.record("reserve", 4, tr.reserve(4, tr.start(4, now, "")))

	// The first session ends and gives its places back.
	if err := ledger.Release(ctx, hostA, one.Session, wake, false); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Release(ctx, hostA, one.Session, one.Token, true); err != nil {
		t.Fatal(err)
	}
	tr.record("release", 1, "ok")

	// A commit whose answer is lost, then a cancel of it: CancelStart finds no pending start,
	// answers nil and keeps the claim (#9306).
	tr.record("reserve", 5, tr.reserve(5, tr.start(5, now, "")))
	tr.record("cancel", 5, tr.cancel(5))
}
