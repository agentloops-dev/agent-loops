package agentsd

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A wait_for_event call answers inside its hold (#6310). On 2026-11-18, 46 calls in 14
// sessions ended in the client's "The operation timed out" or "sent no response or
// progress": each was open while the Mac slept. The hold's timer does not count a sleep,
// and the client does, so it gave up at once on waking, before the hold ended. So a sleep
// answers every held call before the Mac sleeps, and a wake answers any still held. A
// server that is slow to say what events it offers cannot hold a call past its hold either.

// answerHeldWaits answers every wait_for_event call held open now with "still waiting".
// Each wait stays, and its event starts the agent again, as after a hold that ran out.
func (d *Daemon) answerHeldWaits() {
	d.waitMu.Lock()
	held := make(map[wire.UUID]wire.UUID, len(d.openWaits))
	for agent, c := range d.openWaits {
		held[agent] = c.waitID
		// A call parked a moment before its record says it waits is not answered below:
		// it answers itself once the record is written (#6495).
		c.answerNow = true
	}
	d.waitMu.Unlock()
	for agent, waitID := range held {
		d.eventHoldReached(agent, waitID)
	}
}

// checkEventWaitServersWithin is checkEventWaitServers with a limit. When the servers have
// not answered within it, the wait is refused, so the call ends inside its hold; the check
// goes on alone, and fills the listing cache for the next call.
func (d *Daemon) checkEventWaitServersWithin(limit time.Duration, serverNames []string, req eventWaitRequest, folder string, appTaken map[string]bool) (mcpWaitCheck, string, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if len(serverNames) == 0 {
		return d.checkEventWaitServers(serverNames, &req, folder, appTaken)
	}
	type checked struct {
		servers mcpWaitCheck
		warning string
		err     error
	}
	done := make(chan checked, 1)
	// Counted, so Shutdown waits for it: stopping ends the connections it may wait on.
	d.goJob("wait's servers", func() {
		servers, warning, err := d.checkEventWaitServers(serverNames, &req, folder, appTaken)
		done <- checked{servers, warning, err}
	})
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case c := <-done:
		return c.servers, c.warning, c.err
	case <-timer.C:
		return mcpWaitCheck{}, "", eventRefused(slowServersWords(serverNames, limit))
	case <-d.ctx.Done():
		return mcpWaitCheck{}, "", eventRefused("This machine's host is stopping. Nothing is waiting.")
	}
}

// slowServersWords says a wait's servers did not answer in time.
func slowServersWords(serverNames []string, limit time.Duration) string {
	return fmt.Sprintf("This folder's servers did not say in %s whether they offer %s. Nothing is waiting yet: "+
		"call wait_for_event again.", limit.Round(time.Second), strings.Join(serverNames, ", "))
}

// A turn held in wait_for_event gives back its working place, and takes one again before
// the call answers (#8081). When the project has no place free (it is full, it refuses
// every turn, or its link is not back after a restart), that took as long as the project
// stayed full, and the client gave up first, with "The operation timed out" (#8355). So
// the call answers inside its hold all the same, and the place is taken in the background
// for as long as the turn lasts; until then the session says it waits for a working place.

// noPlaceYetWords is added to a wait's answer when the turn has no working place yet.
const noPlaceYetWords = "This project has no working place free yet: this session takes one as soon as one is free."

// placeRetake is a working place being taken again in the background.
type placeRetake struct {
	cancel chan struct{}
	done   chan struct{}
	got    bool // written before done closes
}

// retakeMinimum is how long a call whose hold has run out still waits for its place: a
// place that is free is taken in far less.
var retakeMinimum = 2 * time.Second

// retakeWorkingPlace takes the turn's working place again, waiting for it until by, or
// retakeMinimum when that is later. It is true when the place is back or the turn no longer needs one; false
// when the place is still being taken, in the background.
func (d *Daemon) retakeWorkingPlace(agent wire.UUID, done <-chan struct{}, by time.Time) bool {
	r := &placeRetake{cancel: make(chan struct{}), done: make(chan struct{})}
	d.waitMu.Lock()
	if d.retakes == nil {
		d.retakes = map[wire.UUID]*placeRetake{}
	}
	d.retakes[agent] = r
	d.waitMu.Unlock()
	started := d.goJobAt("retake working place", callerSite(1), func() {
		defer close(r.done)
		r.got = d.resumeAdmittedTurn(agent, done, r.cancel)
		d.waitMu.Lock()
		if d.retakes[agent] == r {
			delete(d.retakes, agent)
		}
		d.waitMu.Unlock()
	})
	if !started {
		d.waitMu.Lock()
		delete(d.retakes, agent)
		d.waitMu.Unlock()
		return true
	}
	timer := time.NewTimer(max(retakeMinimum, time.Until(by)))
	defer timer.Stop()
	select {
	case <-r.done:
		return true
	case <-d.ctx.Done():
		return true
	case <-timer.C:
	}
	select { // a place taken in the same instant counts
	case <-r.done:
		return true
	default:
		return false
	}
}

// stopRetaking stops taking agent's working place in the background, for a new call that
// takes it itself. It is true when the turn has no working place now.
func (d *Daemon) stopRetaking(agent wire.UUID) bool {
	d.waitMu.Lock()
	r := d.retakes[agent]
	delete(d.retakes, agent)
	d.waitMu.Unlock()
	if r == nil {
		return false
	}
	close(r.cancel)
	<-r.done
	return !r.got
}
