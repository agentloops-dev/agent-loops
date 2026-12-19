package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Wanted polls (#8311, spec 8311-forge-events-on-every-machine). A machine whose server
// cannot poll here, as it wants a sign-in (a cloud machine with no GitHub sign-in), does not
// stop its waits while another machine of the person can poll for it:
//
//   - Relay mode. When a poll of a subscription that only waits hold says needsSignIn, it
//     lets its lease go and asks the control plane (bus/want) for another machine to make
//     the poll, each mcpStandbyPace. It stands by on the poll, so the bus delivers it the
//     holder's events (takeStandbyDelivery) and its waits wake. Every mcpRelaySelfTry turns
//     it tries a poll of its own again, as the sign-in may be back. When no machine holds
//     the poll for mcpSignInPatience turns in a row, it stops and its waits end, as before.
//   - Polls for others. The control plane tells each machine what the person's other
//     machines want (bus/wanted). A want of a folder here of the same project, with a
//     server of the same name that offers the event, is a subscription here, as a wait
//     would make: the same id and key, so a wait here on the same thing shares it. It
//     takes the lease and polls; its events go on the bus with the poll.
//
// Without a control plane that has events.relay/1, nothing changes.

const (
	// mcpRelaySelfTry is how many relay turns go before a poll of its own is tried again.
	mcpRelaySelfTry = 10
	// mcpWantedFor is how long a list from bus/wanted holds with no new one: the control
	// plane says it again each minute while a machine asks.
	mcpWantedFor = 15 * time.Minute
)

// mcpRelay is a subscription in relay mode: its poll, its turns, the turns in a row with no
// holder, and the holder it was last told.
type mcpRelay struct {
	poll            string
	turns, noHolder int
	holder          string
	// selfTry is a turn that tries a poll of its own: the want stays until it is known.
	selfTry bool
}

// mcpWantedBook is what the control plane last said the person's other machines want.
type mcpWantedBook struct {
	mu    sync.Mutex
	wants []wire.BusWantedPoll
	sum   string
	at    time.Time
}

func (d *Daemon) relayOn() bool {
	return d.leasesOn() && d.controlHas(wire.CapEventsRelay1)
}

// mayRelay is whether s can leave its polls to another machine when it cannot poll: only
// waits hold it, as only they may stand by.
func (s *mcpSubscription) mayRelay() bool {
	return len(s.workflows) == 0 && !s.archives && len(s.waits) > 0
}

// askWant is one bus/want; nil when it could not be asked.
func (d *Daemon) askWant(ctx context.Context, wants []wire.BusWantedPoll, release []string) *wire.BusWantAnswer {
	ask := d.askControl.Load()
	if ask == nil {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	if wants == nil {
		wants = []wire.BusWantedPoll{}
	}
	raw, err := (*ask)(c, wire.CallBusWant.Name, wire.BusWant{Wants: wants, Release: release})
	if err != nil {
		log.Printf("bus/want: %v", err)
		return nil
	}
	var got wire.BusWantAnswer
	if json.Unmarshal(raw, &got) != nil {
		return nil
	}
	return &got
}

// mcpEnterRelay puts s in relay mode after a poll said it needs a sign-in: false when it
// cannot be, and the failure goes on as before.
func (d *Daemon) mcpEnterRelay(s *mcpSubscription) bool {
	if !d.relayOn() || !s.mayRelay() {
		return false
	}
	key := d.producerPoll(s.folder, s.key)
	if key == "" {
		return false
	}
	b := &d.mcpLeases
	b.mu.Lock()
	if b.relay == nil {
		b.relay = map[string]*mcpRelay{}
	}
	if r := b.relay[s.id]; r != nil {
		r.selfTry = false
		b.mu.Unlock()
		return true
	}
	b.relay[s.id] = &mcpRelay{poll: key}
	held := b.held[s.id]
	delete(b.held, s.id)
	b.mu.Unlock()
	if held != "" && d.ctx.Err() == nil {
		d.goJob("askLease", func() { d.askLease(d.ctx, nil, []string{held}) })
	}
	log.Printf("mcp events: %s %s needs a sign-in here: asks the person's other machines to poll it", s.server, s.event)
	return true
}

// mcpInRelay is whether the subscription id is in relay mode.
func (d *Daemon) mcpInRelay(id string) bool {
	d.mcpLeases.mu.Lock()
	defer d.mcpLeases.mu.Unlock()
	r := d.mcpLeases.relay[id]
	return r != nil && !r.selfTry
}

// mcpRelayTurn is one turn of s in relay mode: it asks for another machine to poll, stands
// by, and waits. gone is true when the subscription stopped or ctx ended. A turn that
// leaves relay mode, to try a poll of its own, returns at once.
func (d *Daemon) mcpRelayTurn(ctx context.Context, s *mcpSubscription) (gone bool) {
	b := &d.mcpLeases
	b.mu.Lock()
	r := b.relay[s.id]
	if r == nil {
		b.mu.Unlock()
		return false
	}
	r.turns++
	if r.turns > mcpRelaySelfTry {
		// A poll of its own again: the sign-in may be back. One that works ends relay mode.
		r.turns, r.selfTry = 0, true
		delete(b.standing, s.id)
		b.mu.Unlock()
		return false
	}
	poll := r.poll
	b.mu.Unlock()
	want := wire.BusWantedPoll{Poll: poll, Project: d.envelopeProject(s.folder), Server: s.server, Event: s.event, Arguments: s.arguments}
	got := d.askWant(ctx, []wire.BusWantedPoll{want}, nil)
	holder := ""
	if got != nil && len(got.Polls) == 1 && got.Polls[0].Poll == poll && got.Polls[0].Holder != nil {
		holder = *got.Polls[0].Holder
	}
	b.mu.Lock()
	if ctx.Err() != nil || b.relay[s.id] != r {
		b.mu.Unlock()
		return true
	}
	if b.standing == nil {
		b.standing = map[string]string{}
	}
	b.standing[s.id] = poll
	told := r.holder
	r.holder = holder
	if holder != "" {
		r.noHolder = 0
	} else {
		r.noHolder++
	}
	noHolder := r.noHolder
	b.mu.Unlock()
	// As for a stand-by: a poll of its own, later, starts from now (#4726).
	d.mcpEvMu.Lock()
	if rec := d.mcpRecordsLocked().Subscriptions[s.id]; rec != nil && rec.Cursor != nil && ctx.Err() == nil {
		rec.Cursor, rec.PreviousCursor = nil, nil
		d.mcpUnsaved = true
	}
	d.mcpEvMu.Unlock()
	if holder != "" {
		if told != holder {
			log.Printf("mcp events: %s %s is polled by %s for this machine", s.server, s.event, holder)
		}
		d.setMCPLive(s.id, mcpLive{state: wire.MCPTriggerStatusStateActive})
	} else {
		if noHolder >= mcpSignInPatience {
			d.stopMCP(s.id, s, wire.MCPTriggerFailureCodeNeedsSignIn, noMachinePollsWords(s.server))
			return true
		}
		retry := wire.DateOf(time.Now().Add(mcpStandbyPace))
		d.setMCPLive(s.id, mcpLive{state: wire.MCPTriggerStatusStateRetrying, retryAt: &retry,
			failure: &wire.MCPTriggerFailure{Code: wire.MCPTriggerFailureCodeNeedsSignIn, Since: now(),
				Message: s.server + " wants a sign-in here: the person's other machines are asked to poll it."}})
	}
	return !d.mcpSleep(ctx, mcpStandbyPace)
}

// noMachinePollsWords is what a wait is told when its server needs a sign-in here and no
// other machine of the person polls it either.
func noMachinePollsWords(server string) string {
	return server + " wants a sign-in first, and no other machine of yours polls it: sign in to " + server +
		" on this machine, or keep a machine that is signed in online, then wait again."
}

// mcpLetRelayGo ends relay mode for id, and tells the control plane it no longer wants the poll.
func (d *Daemon) mcpLetRelayGo(id string) {
	d.mcpLeases.mu.Lock()
	r := d.mcpLeases.relay[id]
	delete(d.mcpLeases.relay, id)
	d.mcpLeases.mu.Unlock()
	if r != nil && d.relayOn() && d.ctx.Err() == nil {
		d.goJob("askWant", func() { d.askWant(d.ctx, nil, []string{r.poll}) })
	}
}

// toldBusWanted is bus/wanted: what the person's other machines want polled. A change
// reconciles the subscriptions.
func (d *Daemon) toldBusWanted(params json.RawMessage) {
	var w wire.BusWanted
	if err := json.Unmarshal(params, &w); err != nil {
		log.Printf("bus/wanted: %v", err)
		return
	}
	sort.Slice(w.Wants, func(i, j int) bool { return w.Wants[i].Poll < w.Wants[j].Poll })
	raw, _ := json.Marshal(w.Wants)
	sum := sha256.Sum256(raw)
	text := hex.EncodeToString(sum[:8])
	b := &d.mcpWanted
	b.mu.Lock()
	changed := text != b.sum || time.Since(b.at) > mcpWantedFor
	b.wants, b.sum, b.at = w.Wants, text, time.Now()
	b.mu.Unlock()
	if changed {
		d.kickMCPEvents()
	}
}

// wantedPolls is what the person's other machines want polled, while the list holds.
func (d *Daemon) wantedPolls() []wire.BusWantedPoll {
	b := &d.mcpWanted
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.at) > mcpWantedFor {
		return nil
	}
	return append([]wire.BusWantedPoll(nil), b.wants...)
}

// addMCPWanted adds a subscription for each poll another machine wants that a folder here
// can make: a folder of the same project, with a server of the same name that offers the
// event, whose poll has the same key.
func (d *Daemon) addMCPWanted(wanted map[string]*mcpSubscription, servers func(folder string) map[string]found) {
	wants := d.wantedPolls()
	if len(wants) == 0 || !d.relayOn() {
		return
	}
	folders := d.folderPaths()
	sort.Strings(folders)
	for _, want := range wants {
		for _, folder := range folders {
			if d.envelopeProject(folder) != want.Project {
				continue
			}
			f, ok := servers(folder)[want.Server]
			if !ok || f.problem != "" {
				continue
			}
			if d.addMCPWantedSubscription(wanted, folder, want, &f.server) {
				break
			}
		}
	}
}

// addMCPWantedSubscription adds want's subscription in folder through src: false when the
// server does not offer it here, or the poll here is not the one wanted.
func (d *Daemon) addMCPWantedSubscription(wanted map[string]*mcpSubscription, folder string, want wire.BusWantedPoll, src *eventServer) bool {
	listing := d.mcpEventListing(src)
	for _, def := range listing.events {
		if def.Name != want.Event || !isServerEventName(def.Name) || !def.offersPoll() {
			continue
		}
		t := mcpTrigger{event: want.Event, arguments: want.Arguments}
		if t.arguments == nil {
			t.arguments = map[string]json.RawMessage{}
		}
		if len(def.InputSchema) > 0 && jsonSchemaProblem(mustRaw(t.arguments), def.InputSchema, want.Server) != "" {
			return false
		}
		key := t.subscriptionKey(want.Server)
		if d.producerPoll(folder, key) != want.Poll {
			return false
		}
		id := mcpRecordKey(folder, key)
		s := wanted[id]
		if s == nil {
			s = &mcpSubscription{id: id, key: key, folder: folder, server: want.Server, event: def.Name,
				arguments: t.arguments, pool: src.pool(), source: *src, fingerprint: def.wireText() + "\n" + src.entry}
			wanted[id] = s
		}
		if !contains(s.wants, want.Poll) {
			s.wants = append(s.wants, want.Poll)
		}
		return true
	}
	return false
}
