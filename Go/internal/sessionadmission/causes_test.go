package sessionadmission

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Each cause says why capacity is unavailable, and is still ErrUnavailable to callers (#8225).
func TestCausesSayWhyAndStayUnavailable(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, c := range causes {
		if !errors.Is(c, ErrUnavailable) {
			t.Errorf("%q is not ErrUnavailable", c.Words)
		}
		if c.Words == "" || c.Words == ErrUnavailable.Error() || seen[c.Words] {
			t.Errorf("%q does not say its own cause", c.Words)
		}
		seen[c.Words] = true
		// A control plane's answer carries the words in an RPC error's message.
		if got := CauseOf(fmt.Errorf("-32094 %s", c.Words)); got != c {
			t.Errorf("CauseOf(%q) = %v", c.Words, got)
		}
	}
	if got := Why(errors.New("internal error")); got != ErrUnavailable.Error() {
		t.Errorf("an unknown cause says %q", got)
	}
}

func TestLedgerSaysWhyItCannotReserve(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ledger := Ledger{Store: store.NewFolder(t.TempDir()), Key: "project.json"}
	req := Reserve{Session: sessionA, Token: turnC, At: time.Now().UTC(), Total: true, Working: true}
	if _, err := ledger.Reserve(ctx, hostA, &req); err != ErrNotActive {
		t.Fatalf("before cutover: %v, want %v", err, ErrNotActive)
	}
	if err := ledger.Configure(ctx, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Enroll(ctx, hostA, []string{hostA}, DefaultLimits(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reserve(ctx, hostB, &req); err != ErrNotEnrolled {
		t.Fatalf("a machine that has not enrolled: %v, want %v", err, ErrNotEnrolled)
	}
	if _, err := ledger.Reserve(ctx, hostA, &Reserve{Session: "x"}); err != ErrInvalid {
		t.Fatalf("a bad request: %v, want %v", err, ErrInvalid)
	}
}
