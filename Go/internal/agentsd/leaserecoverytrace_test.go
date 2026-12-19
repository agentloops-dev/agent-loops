package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestLeaseRecoveryTrace stops between the two halves of resources/end. The
// saved change is real. Dropping its in-memory events models the interruption
// without a signal, sleep, or change to the files the next daemon opens.
func TestLeaseRecoveryTrace(t *testing.T) {
	fakeRuntimes(t)
	root := t.TempDir()
	const resource = "trace-resource"
	trace := leaseRecoveryTrace{t: t, root: root, resource: resource}
	testHooksOf(t).change(func(h *testHooks) {
		h.opts.attach = func(l acp.Launch) (acp.Attached, error) {
			return attachObservedFakeRuntime(&l, trace.observePrompt)
		}
	})
	d, _ := start(t, root)
	dir := t.TempDir()
	holder := seeded(t, d, dir, nil).ID
	waiter := seeded(t, d, dir, nil).ID
	trace.holder, trace.waiter = holder, waiter
	args := map[string]json.RawMessage{"name": json.RawMessage(mustJSON(resource))}
	_, err := d.leaseResource(holder, args)
	must(t, err)
	_, err = d.leaseResource(waiter, args)
	must(t, err)

	wait := d.Store.Agent(waiter).EventWait
	if name, ok := lineWaitResource(wait, waiter); !ok || name != resource || wait.Ending != nil {
		t.Fatalf("expected an open line wait for %s, got %+v", resource, wait)
	}
	trace.wait = wait.ID
	trace.record(d, "Init")

	holderID := string(holder)
	_, events, err := d.saveLeaseChangeByPerson(func() ([]leaseEvent, error) {
		return d.endLeasesByPersonLocked(wire.PersonEndRequest{Name: resource, AgentID: &holderID})
	})
	must(t, err)
	if len(events) != 2 || !events[1].granted || events[1].lease.Holder != waiter {
		t.Fatalf("expected the handoff to %s, got %+v", waiter, events)
	}
	saved := trace.record(d, "Handoff")
	if saved == nil || len(saved.Leases) != 1 || saved.Leases[0].Holder != waiter {
		t.Fatalf("expected the saved grant to %s, got %+v", waiter, saved)
	}
	grant := saved.Leases[0]
	d.leaseMu.Lock()
	d.leaseTick.Stop()
	d.leaseMu.Unlock()
	d.Shutdown()
	trace.record(d, "Crash")

	restarted, _ := start(t, root)
	// Startup loads and reconciles in one call. Observe the state after both.
	trace.record(restarted, "Reconcile")

	// The saved grant is woken once: exactly one turn reaches the runtime.
	waitFor(t, "the grant's turn sent", func() bool {
		trace.mu.Lock()
		defer trace.mu.Unlock()
		return len(trace.deliveries) >= 1
	})
	waitFor(t, "the turn over", func() bool { return restarted.Store.Agent(waiter).State == wire.AgentStateFinished })
	trace.record(restarted, "SendPrompt")

	// Run the timer's expiry work at the saved deadline.
	restarted.leaseMu.Lock()
	expired := restarted.lapse(grant.ExpiresAt.Time())
	restarted.leasesChanged()
	restarted.leaseMu.Unlock()
	if len(expired) != 1 || expired[0].ending != "expired" || expired[0].lease != grant {
		t.Fatalf("expected expiry of %+v, got %+v", grant, expired)
	}
	restarted.settle(expired)
	restarted.Shutdown()
	trace.record(restarted, "Expire")
	if n := len(trace.deliveries); n != 1 || !strings.Contains(trace.deliveries[0], "lease.granted") {
		t.Fatalf("expected one turn for the saved grant, got %q", trace.deliveries)
	}
}

type leaseRecoveryTrace struct {
	t              *testing.T
	root           string
	resource       wire.ResourceName
	holder, waiter wire.UUID
	wait           wire.UUID
	mu             sync.Mutex
	deliveries     []string
}

func (r *leaseRecoveryTrace) observePrompt(p sdk.PromptRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	text, _ := fakePromptWords(p.Prompt)
	r.deliveries = append(r.deliveries, string(p.SessionId)+" "+text)
}

func (r *leaseRecoveryTrace) record(d *Daemon, action string) *leaseEntry {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.root, "leases.json"))
	must(r.t, err)
	var book leaseBook
	must(r.t, diskjson.Unmarshal(data, &book))
	entry := book.Entries[r.resource]
	var holders, grants []string
	inLine := false
	if entry != nil {
		for _, lease := range entry.Leases {
			role := string(lease.Holder)
			switch lease.Holder {
			case r.holder:
				role = "holder"
			case r.waiter:
				role = "waiter"
			}
			holders = append(holders, strconv.Quote(role))
			grants = append(grants, lease.GrantedAt.Time().Format(time.RFC3339Nano))
		}
		inLine = lineIndex(entry, r.waiter) >= 0
	}
	a := d.Store.Agent(r.waiter)
	waitState := "cleared"
	if w := a.EventWait; w != nil {
		if w.ID != r.wait {
			r.t.Fatalf("wait changed identity: %s -> %s", r.wait, w.ID)
		}
		switch {
		case w.Ending == nil:
			waitState = "open"
		case w.Ending.Matched != nil:
			waitState = "matched"
		default:
			r.t.Fatalf("unexpected ending: %+v", w.Ending)
		}
	}
	var positions []string
	d.eventMu.Lock()
	for i := range d.eventList {
		e := &d.eventList[i]
		if e.Name == "lease.granted" && e.Details["resource"] == string(r.resource) && e.Details["agent"] == string(r.waiter) {
			positions = append(positions, strconv.FormatInt(e.Position, 10))
		}
	}
	d.eventMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.Logf("%s resource=%s holder=%s waiter=%s wait=%s grantTimes=%v owners=%v inLine=%t waitState=%s grantPositions=%v queued=%v ACP deliveries=%q",
		action, r.resource, r.holder, r.waiter, r.wait, grants, holders, inLine, waitState, positions, a.QueuedPrompts, r.deliveries)
	r.t.Log("TLC row [action |-> " + strconv.Quote(action) +
		", owners |-> {" + strings.Join(holders, ", ") + "}, queued |-> " + strings.ToUpper(strconv.FormatBool(inLine)) +
		", waitState |-> " + strconv.Quote(waitState) + ", grantCount |-> " + strconv.Itoa(len(positions)) +
		", promptCount |-> " + strconv.Itoa(len(a.QueuedPrompts)) + ", sent |-> " + strconv.Itoa(len(r.deliveries)) + "]")
	return entry
}
