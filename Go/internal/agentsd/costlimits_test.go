package agentsd

import (
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports CostLimitTests: nothing new starts at the day's limit; what is sent to an agent at
// its limit waits, said once; raising the limit lets it go.

func TestLimitsHoldTheWork(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	dir := t.TempDir()
	a := seeded(t, d, dir, nil)
	d.bankSessionCost(a.ID, wire.Cost{Amount: 2, Currency: "USD"})
	c.call(t, 1, "cost/setLimits", map[string]any{"daily": map[string]any{"amount": 1, "currency": "USD"}})
	if e := c.callError(t, 2, "agents/start", map[string]any{"runtimeID": "claude", "cwd": "file://" + dir, "prompt": "hi"}); e.Code != wire.FailureDayLimitReached ||
		!strings.HasPrefix(e.Message, "Today has cost $2.00, which reaches the $1.00 you allowed for a day.") {
		t.Fatalf("%+v", e)
	}
	c.call(t, 3, "agents/prompt", map[string]any{"agentID": a.ID, "text": "go on", "from": "person"})
	waitFor(t, "the hold said", func() bool {
		for _, k := range kinds(d, a.ID) {
			if k == "policyStopped" {
				return true
			}
		}
		return false
	})
	// The card names the rule and your layer (#2957, FR-025).
	if stop := policyStops(d, a.ID); len(stop) != 1 || *stop[0].Rule != "budgets.daily" || stop[0].Layer.Kind != "you" ||
		stop[0].Value == nil || *stop[0].Value != "at most $1.00 a day" {
		t.Fatalf("%+v", stop)
	}
	if q := d.Store.Agent(a.ID).QueuedPrompts; len(q) != 1 {
		t.Fatalf("%+v", q)
	}
	c.call(t, 4, "cost/setLimits", map[string]any{"daily": map[string]any{"amount": 10, "currency": "USD"}})
	waitFor(t, "it went", func() bool { u := userMessages(d, a.ID); return len(u) == 1 && u[0] == "go on" })
	if n := names(d); !strings.Contains(strings.Join(n, " "), "cost.limit_reached") {
		t.Fatal(n)
	}
}

// A limit raised after the run loop decided to hold and before it returned: the kick found
// it running, so the loop looks again rather than leave the message in the queue (#6989).
func TestALimitRaisedAsTheWorkIsHeldLetsItGo(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	a := seeded(t, d, t.TempDir(), nil)
	d.bankSessionCost(a.ID, wire.Cost{Amount: 2, Currency: "USD"})
	c.call(t, 1, "cost/setLimits", map[string]any{"daily": map[string]any{"amount": 1, "currency": "USD"}})
	held, raised := make(chan struct{}), make(chan struct{})
	var once sync.Once
	l := d.live(a.ID)
	l.mu.Lock()
	l.onHeld = func() {
		once.Do(func() {
			close(held)
			<-raised
		})
	}
	l.mu.Unlock()
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": a.ID, "text": "go on", "from": "person"})
	<-held
	func() {
		defer close(raised)
		c.call(t, 3, "cost/setLimits", map[string]any{"daily": map[string]any{"amount": 10, "currency": "USD"}})
	}()
	waitFor(t, "it went", func() bool { u := userMessages(d, a.ID); return len(u) == 1 && u[0] == "go on" })
	if stop := policyStops(d, a.ID); len(stop) != 1 {
		t.Fatalf("the hold is said once: %+v", stop)
	}
}

// A limit raised in Agents ▸ Policy lets the held message go, as cost/setLimits does (#6991).
func TestAPolicyBudgetRaisedLetsHeldWorkGo(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	d.SettingsDir = t.TempDir()
	a := seeded(t, d, t.TempDir(), nil)
	d.bankSessionCost(a.ID, wire.Cost{Amount: 2, Currency: "USD"})
	low, high := wire.Cost{Amount: 1, Currency: "USD"}, wire.Cost{Amount: 10, Currency: "USD"}
	c.call(t, 1, "policy/setYours", wire.SetYourPolicyRequest{Rules: wire.PolicyRules{Budgets: &wire.PolicyRuleBudgets{Daily: &low}}, Revision: 1})
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": a.ID, "text": "go on", "from": "person"})
	waitFor(t, "the hold said", func() bool { return len(policyStops(d, a.ID)) == 1 })
	c.call(t, 3, "policy/setYours", wire.SetYourPolicyRequest{Rules: wire.PolicyRules{Budgets: &wire.PolicyRuleBudgets{Daily: &high}}, Revision: 2})
	waitFor(t, "it went", func() bool { u := userMessages(d, a.ID); return len(u) == 1 && u[0] == "go on" })
}
