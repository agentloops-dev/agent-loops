package agentsd

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestLeaseQueueTrace runs the lease book through two resources, a line of two, a lease
// that runs out while the daemon is down and two restarts. It logs one row per step for
// specs/036-resource-leases/model/validate-trace.sh, which replays them against LeaseQueue.
// Time passing while the daemon is down is the saved deadline moved into the past.
func TestLeaseQueueTrace(t *testing.T) {
	flaky.UnderLoad(t, "#8858")
	fakeRuntimes(t)
	root := t.TempDir()
	d, _ := start(t, root)
	dir := t.TempDir()
	trace := leaseQueueTrace{t: t, root: root, roles: map[wire.UUID]string{}}
	agents := map[string]wire.UUID{}
	for _, role := range []string{"a1", "a2", "a3"} {
		id := seeded(t, d, dir, nil).ID
		agents[role] = id
		trace.roles[id] = role
	}
	_, err := d.leaseChangeByPerson(func() ([]leaseEvent, error) {
		return d.declareResourceLocked(wire.DeclareResourceRequest{Resource: wire.DeclaredResource{
			Name: "y", DisplayName: "Y", Description: "A resource with two places, for the trace.", Holders: 2}})
	})
	must(t, err)
	trace.record(d, "Init", "", "", false)

	ask := func(role, resource string) {
		t.Helper()
		_, err := d.leaseResource(agents[role], map[string]json.RawMessage{"name": json.RawMessage(mustJSON(resource))})
		must(t, err)
		trace.record(d, "Ask", role, resource, false)
	}
	release := func(role, resource string) {
		t.Helper()
		_, err := d.releaseResource(agents[role], map[string]json.RawMessage{"name": json.RawMessage(mustJSON(resource))})
		must(t, err)
		trace.record(d, "Release", role, resource, false)
	}
	crash := func() {
		t.Helper()
		d.leaseMu.Lock()
		if d.leaseTick != nil {
			d.leaseTick.Stop()
		}
		d.leaseMu.Unlock()
		d.Shutdown()
		trace.record(d, "Crash", "", "", true)
	}
	restart := func() {
		t.Helper()
		d, _ = start(t, root)
		trace.record(d, "Start", "", "", false)
	}

	ask("a1", "x")
	ask("a2", "x")
	ask("a3", "x")
	ask("a1", "y")
	ask("a2", "y")

	// a1's lease on x runs out while the daemon is down.
	crash()
	trace.moveDeadline("x", agents["a1"])
	trace.record(nil, "TickDue", "a1", "x", true)
	// Startup reads the book: x goes to a2, the first in its line, and a3 stays next.
	restart()
	release("a2", "x")
	release("a1", "y")

	// A line waits and nothing has run out when the daemon stops: the restart reads the
	// book for a1's line wait, and reading it arms the lease timer for a3's lease (#8160).
	ask("a1", "x")
	crash()
	restart()
	d.leaseMu.Lock()
	armed := d.leaseTick != nil
	d.leaseMu.Unlock()
	if !armed {
		t.Fatal("after a restart with a line and a holder, no lease timer is armed (#8160)")
	}
}

type leaseQueueTrace struct {
	t     *testing.T
	root  string
	roles map[wire.UUID]string
}

func (r *leaseQueueTrace) book() leaseBook {
	r.t.Helper()
	var book leaseBook
	data, err := os.ReadFile(filepath.Join(r.root, "leases.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return book
	}
	must(r.t, err)
	must(r.t, diskjson.Unmarshal(data, &book))
	return book
}

// moveDeadline is time passing while the daemon is down: the holder's saved deadline is
// a second ago.
func (r *leaseQueueTrace) moveDeadline(resource wire.ResourceName, holder wire.UUID) {
	r.t.Helper()
	book := r.book()
	e := book.Entries[resource]
	i := holderIndex(e, holder)
	if i < 0 {
		r.t.Fatalf("%s does not hold %s", holder, resource)
	}
	e.Leases[i].ExpiresAt = wire.DateOf(time.Now().Add(-time.Second))
	b, err := diskjson.Marshal(book)
	must(r.t, err)
	must(r.t, store.WriteAtomically(filepath.Join(r.root, "leases.json"), b, 0o644))
}

// record logs the saved book and whether the running daemon's lease timer is armed. down
// is a step with no daemon running, whose timer is off.
func (r *leaseQueueTrace) record(d *Daemon, action, agent, resource string, down bool) {
	r.t.Helper()
	book := r.book()
	var held, lines []string
	for _, name := range []wire.ResourceName{"x", "y"} {
		var holders, line []string
		if e := book.Entries[name]; e != nil {
			for _, l := range e.Leases {
				holders = append(holders, strconv.Quote(r.role(l.Holder)))
			}
			for _, w := range e.Line {
				line = append(line, strconv.Quote(r.role(w.AgentID)))
			}
		}
		sort.Strings(holders)
		held = append(held, string(name)+" |-> {"+strings.Join(holders, ", ")+"}")
		lines = append(lines, string(name)+" |-> <<"+strings.Join(line, ", ")+">>")
	}
	armed := false
	if !down {
		d.leaseMu.Lock()
		armed = d.leaseTick != nil
		d.leaseMu.Unlock()
	}
	r.t.Log("TLC row [action |-> " + strconv.Quote(action) + ", agent |-> " + strconv.Quote(agent) +
		", res |-> " + strconv.Quote(resource) + ", held |-> [" + strings.Join(held, ", ") +
		"], line |-> [" + strings.Join(lines, ", ") + "], timer |-> " + strings.ToUpper(strconv.FormatBool(armed)) + "]")
}

func (r *leaseQueueTrace) role(id wire.UUID) string {
	if role, ok := r.roles[id]; ok {
		return role
	}
	r.t.Fatalf("unknown agent %s in the book", id)
	return ""
}
