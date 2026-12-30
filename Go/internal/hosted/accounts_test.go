package hosted

import (
	"context"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// An account record from before #10729, with its Stripe customer and subscription, still
// reads, on its plan.
func TestAnAccountWithStripeIDsStillReads(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	old := `{"id":"abcdefghij","signIn":{"provider":"github","subject":"42","login":"sam"},` +
		`"created":"2026-11-01T00:00:00Z","plan":"pro","lastUsed":"2026-12-01",` +
		`"stripe_customer":"cus_1","stripe_subscription":"sub_1"}`
	if _, err := st.Put(ctx, accountKey("abcdefghij"), []byte(old), store.Always); err != nil {
		t.Fatal(err)
	}
	acc, err := (&accounts{store: st, now: time.Now}).get(ctx, "abcdefghij")
	if err != nil || acc == nil {
		t.Fatal(acc, err)
	}
	if PlanOf(acc).ID != PlanPro || acc.SignIn.Login != "sam" || acc.LastUsed != "2026-12-01" {
		t.Fatalf("%+v", acc)
	}
}
