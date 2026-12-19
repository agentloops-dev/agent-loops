package agentsd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// relayTestControl is a control plane for the relay tests: it answers bus/lease (this
// machine holds each poll) and bus/want (holder, or none), and keeps what was asked.
type relayTestControl struct {
	mu       sync.Mutex
	holder   atomic.Value // string
	wants    []wire.BusWantedPoll
	released []string
	leased   []string
}

func newRelayTestControl(d *Daemon) *relayTestControl {
	c := &relayTestControl{}
	c.holder.Store("")
	d.SetControlCapabilities(func() []string {
		return []string{wire.CapEventsBus1, wire.CapEventsLeases1, wire.CapEventsRelay1}
	})
	d.SetControlAsk(askControl(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallBusLease.Name:
			p := params.(wire.BusLease)
			c.mu.Lock()
			c.leased = append(c.leased, p.Polls...)
			c.mu.Unlock()
			return json.Marshal(answerLeasesForTest(p.Polls, true))
		case wire.CallBusWant.Name:
			p := params.(wire.BusWant)
			c.mu.Lock()
			c.wants = append(c.wants, p.Wants...)
			c.released = append(c.released, p.Release...)
			c.mu.Unlock()
			out := wire.BusWantAnswer{Polls: []wire.BusWantHolder{}}
			for _, w := range p.Wants {
				h := wire.BusWantHolder{Poll: w.Poll}
				if holder := c.holder.Load().(string); holder != "" {
					h.Holder = &holder
				}
				out.Polls = append(out.Polls, h)
			}
			return json.Marshal(out)
		}
		return json.RawMessage(`{}`), nil
	}))
	return c
}

func (c *relayTestControl) wanted() []wire.BusWantedPoll {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]wire.BusWantedPoll(nil), c.wants...)
}

// startRelayTestWait starts a wait on pr.merged for PR 5 and gives its answer, and the
// subscription once its server says it needs a sign-in here.
func startRelayTestWait(t *testing.T, notConnected int) (*Daemon, *relayTestControl, *eventsServer, <-chan string) {
	t.Helper()
	d, _ := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	ci := newEventsServer(t)
	folder := makeLeaseTestFolder(t)
	a := seeded(t, d, folder, nil)
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	serverHome(t, d, ci.URL)
	quickPolls(d)
	c := newRelayTestControl(d)
	d.StartMCPEvents()
	answered := make(chan string, 1)
	go func() {
		text, _ := m.tool(2, "wait_for_event", map[string]any{"events": "pr.merged", "where": map[string]any{"repo": "alexec/Agents", "pr": 5}, "until_minutes": 10})
		answered <- text
	}()
	waitFor(t, "the first poll", func() bool { return ci.polled("c1") })
	ci.mu.Lock()
	ci.notConnected = notConnected
	ci.mu.Unlock()
	return d, c, ci, answered
}

func relayTestSubscription(d *Daemon) *mcpSubscription {
	d.mcpEvMu.Lock()
	defer d.mcpEvMu.Unlock()
	for _, s := range d.mcpSubs {
		return s
	}
	return nil
}

// #8311: a wait on a machine whose server wants a sign-in (a cloud machine with no GitHub
// sign-in) asks the person's other machines to poll for it, stands by on the poll, and
// wakes when the bus delivers the event another machine's poll made.
func TestAWaitWithoutASignInWakesFromAnotherMachinesPoll(t *testing.T) {
	t.Parallel()

	d, c, _, answered := startRelayTestWait(t, 1000)
	c.holder.Store("MAC-A")
	waitFor(t, "a want for the poll", func() bool { return len(c.wanted()) > 0 })
	sub := relayTestSubscription(d)
	poll := d.producerPoll(sub.folder, sub.key)
	w := c.wanted()[0]
	if w.Poll != poll || w.Project != "proj-4731" || w.Server != "ci" || w.Event != "pr.merged" ||
		string(w.Arguments["pr"]) != "5" {
		t.Fatalf("the want is %+v, the poll %s", w, poll)
	}
	c.mu.Lock()
	released := contains(c.released, poll)
	c.mu.Unlock()
	if released {
		t.Fatal("a want was let go while the wait holds it")
	}
	waitFor(t, "it stands by on the poll", func() bool {
		d.mcpLeases.mu.Lock()
		defer d.mcpLeases.mu.Unlock()
		return d.mcpLeases.standing[sub.id] == poll
	})

	subject := wire.Ref{Provider: "github", Type: "pr", Topic: "alexec/agents", ID: "5"}
	bus := wire.BusEvent{Specversion: "1.0", ID: subject.String() + "@pr.merged", Type: "pr.merged", Provider: "github",
		Topic: "alexec/agents", Subject: &subject, Source: "github:alexec/agents", Time: "2026-12-03T17:02:11Z",
		Producer: "agents:machine:#mac-a", Poll: &poll}
	raw, _ := json.Marshal(wire.BusDelivery{Event: bus, Subscriptions: []string{}})
	d.Told(wire.NotifyBusDeliver.Name, raw)
	awaitLeaseTestAnswer(t, answered, "the wait was never woken by the other machine's poll")
	checkBusEventLoggedOnce(t, d, &bus, sub)

	// The wait is answered: its subscription ends and the want is let go.
	waitFor(t, "the want let go", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return contains(c.released, poll)
	})
}

// #8311: when no machine of the person polls it either, the wait ends and says how to fix
// it, not sit out its until_minutes.
func TestAWaitWithoutASignInEndsWhenNoMachinePollsIt(t *testing.T) {
	t.Parallel()

	_, _, _, answered := startRelayTestWait(t, 1000)
	select {
	case text := <-answered:
		if !strings.Contains(text, "ended at") || !strings.Contains(text, "no other machine of yours polls it") {
			t.Fatal(text)
		}
	case <-afterLimit(t):
		waitFailed(t, "the wait was never told that no machine polls it")
	}
}

// #8311: a poll that another machine wants, of a folder here of the same project with the
// same server, is polled here; it ends when the want goes.
func TestAPollAnotherMachineWantsIsPolledHere(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	ci := newEventsServer(t)
	folder := makeLeaseTestFolder(t)
	seeded(t, d, folder, nil)
	serverHome(t, d, ci.URL)
	quickPolls(d)
	c := newRelayTestControl(d)
	d.StartMCPEvents()

	args := map[string]json.RawMessage{"repo": json.RawMessage(`"alexec/Agents"`), "pr": json.RawMessage(`5`)}
	key := mcpTrigger{event: "pr.merged", arguments: args}.subscriptionKey("ci")
	poll := d.producerPoll(folder, key)
	if poll == "" {
		t.Fatal("no poll key")
	}
	tell := func(wants []wire.BusWantedPoll) {
		raw, _ := json.Marshal(wire.BusWanted{Wants: wants})
		d.Told(wire.NotifyBusWanted.Name, raw)
	}
	// A want of another project, or with another poll key, makes nothing here.
	tell([]wire.BusWantedPoll{
		{Poll: poll, Project: "another", Server: "ci", Event: "pr.merged", Arguments: args},
		{Poll: "not-the-key", Project: "proj-4731", Server: "ci", Event: "pr.merged", Arguments: args},
	})
	tell([]wire.BusWantedPoll{
		{Poll: poll, Project: "another", Server: "ci", Event: "pr.merged", Arguments: args},
		{Poll: "not-the-key", Project: "proj-4731", Server: "ci", Event: "pr.merged", Arguments: args},
		{Poll: poll, Project: "proj-4731", Server: "ci", Event: "pr.merged", Arguments: args},
	})
	waitFor(t, "the wanted poll is made here", func() bool { return ci.polled("") })
	d.mcpEvMu.Lock()
	n := len(d.mcpSubs)
	var s *mcpSubscription
	for _, one := range d.mcpSubs {
		s = one
	}
	d.mcpEvMu.Unlock()
	if n != 1 || s.key != key || len(s.wants) != 1 || s.wants[0] != poll || len(s.waits) != 0 {
		t.Fatalf("%d subscriptions, %+v", n, s)
	}
	waitFor(t, "its lease asked", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return contains(c.leased, poll)
	})

	tell([]wire.BusWantedPoll{})
	waitFor(t, "the subscription ends with the want", func() bool {
		d.mcpEvMu.Lock()
		defer d.mcpEvMu.Unlock()
		return len(d.mcpSubs) == 0
	})
}
