package agentsd

import (
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Leases and project admission (#8360). A session whose turn project admission refuses
// (its CapacityWait is set) cannot use a lease. So:
//
//   - The line passes it over, and it keeps its place, until it can run.
//   - A lease that came to it but that it has not had a turn with yet goes back at once
//     when its turn is refused, and it goes back in line with the place it had.
//   - When its turn gets a working place again, the lines it is in are served.

// refusedByAdmission is whether the agent's turn waits for a working place now.
func (d *Daemon) refusedByAdmission(id wire.UUID) bool {
	a := d.Store.Agent(id)
	return a != nil && a.CapacityWait != nil
}

// nextInLine is the index of the first in e's line that can run now, or -1. Called with
// leaseMu held.
func (d *Daemon) nextInLine(e *leaseEntry) int {
	for i, w := range e.Line {
		if !d.refusedByAdmission(w.AgentID) {
			return i
		}
	}
	return -1
}

// noteUnused notes a grant its holder has not had a turn with yet, with the place it came
// from. Called with leaseMu held.
func (d *Daemon) noteUnused(name wire.ResourceName, w *waiter) {
	if d.unused == nil {
		d.unused = map[wire.UUID]map[wire.ResourceName]*waiter{}
	}
	if d.unused[w.AgentID] == nil {
		d.unused[w.AgentID] = map[wire.ResourceName]*waiter{}
	}
	d.unused[w.AgentID][name] = w
}

// forgetUnused clears the marker when a lease ends or its holder uses it.
func (d *Daemon) forgetUnused(id wire.UUID, name wire.ResourceName) {
	delete(d.unused[id], name)
	if len(d.unused[id]) == 0 {
		delete(d.unused, id)
	}
}

// leasesRefused gives back each lease that came to the agent but that it has not had a turn
// with, now that admission refuses its turn, and puts it back in line in its place.
func (d *Daemon) leasesRefused(id wire.UUID, why string) {
	d.leaseMu.Lock()
	events := d.loadLeases()
	grants := d.unused[id]
	delete(d.unused, id)
	var passed []string
	for name, w := range grants {
		e := d.book.Entries[name]
		if e == nil {
			continue
		}
		for i, l := range e.Leases {
			if l.Holder != id {
				continue
			}
			e.Leases = append(e.Leases[:i:i], e.Leases[i+1:]...)
			events = append(events, leaseEvent{released: true, lease: l, ending: "refusedByAdmission"})
			if lineIndex(e, id) < 0 {
				joinLine(e, *w, d.lineRank)
			}
			events = append(events, d.handOn(name, e)...)
			d.store(name, e)
			passed = append(passed, l.DisplayName)
			break
		}
	}
	if len(passed) > 0 {
		d.leasesChanged()
	}
	d.leaseMu.Unlock()
	if len(passed) > 0 {
		d.record(id, runtimeNote(strings.Join(passed, ", ")+" came to this agent, but its turn waits for a working place ("+
			strings.TrimSuffix(why, ".")+"), so it was passed on. The agent keeps its place in line."))
	}
	d.settle(events)
}

// leasesAdmitted is said when the agent's turn has a working place: its grants are used,
// and when it waited for the place, the lines it is in are served. A grant that comes to it
// now wakes nothing: the turn that runs now has it.
//
// The time of each grant it has not had a turn with starts now, not at the grant (#9745):
// with many sessions at work, the woken turn can start after a lease from the grant would
// have run out.
func (d *Daemon) leasesAdmitted(id wire.UUID, waited bool) {
	d.leaseMu.Lock()
	if len(d.unused[id]) == 0 && !waited {
		d.leaseMu.Unlock()
		return
	}
	events := d.loadLeases()
	restarted := d.startUnusedLocked(id, now())
	delete(d.unused, id)
	moved := len(restarted) > 0
	if !waited {
		d.leasesChanged()
		d.leaseMu.Unlock()
		d.noteRestarted(id, restarted)
		d.settle(events)
		return
	}
	for name, e := range d.book.Entries {
		if lineIndex(e, id) < 0 {
			continue
		}
		for _, ev := range d.handOn(name, e) {
			if ev.granted && ev.lease.Holder == id {
				ev.waiter = nil
				d.forgetUnused(id, name)
			}
			events = append(events, ev)
		}
		d.store(name, e)
		moved = true
	}
	if moved {
		d.leasesChanged()
	}
	d.leaseMu.Unlock()
	d.noteRestarted(id, restarted)
	d.settle(events)
}

// startUnusedLocked starts again, at at, the time of each lease that came to id from a line
// and that it has not had a turn with, so it holds each for its full length from now. It
// forgets the ending-soon notices of those leases. Called with leaseMu held.
func (d *Daemon) startUnusedLocked(id wire.UUID, at wire.Date) []wire.Lease {
	var restarted []wire.Lease
	for name := range d.unused[id] {
		e := d.book.Entries[name]
		if e == nil {
			continue
		}
		i := holderIndex(e, id)
		if i < 0 {
			continue
		}
		l := &e.Leases[i]
		length := l.ExpiresAt.Time().Sub(l.GrantedAt.Time())
		l.GrantedAt, l.ExpiresAt, l.Warned = at, wire.DateOf(at.Time().Add(length)), false
		restarted = append(restarted, *l)
		d.store(name, e)
		if list := d.book.Notices[string(id)]; len(list) > 0 {
			list = slices.DeleteFunc(list, func(n leaseNotice) bool { return n.Resource == name && n.Kind.EndingSoon != nil })
			if len(list) == 0 {
				delete(d.book.Notices, string(id))
			} else {
				d.book.Notices[string(id)] = list
			}
		}
	}
	return restarted
}

// noteRestarted says in the holder's record when each lease it now starts to use ends.
func (d *Daemon) noteRestarted(id wire.UUID, leases []wire.Lease) {
	for _, l := range leases {
		d.record(id, runtimeNote("Leased "+l.DisplayName+" until "+clock(l.ExpiresAt)+", from the start of this turn."))
	}
}

// usedInTurn forgets the unused marker of a grant that an agent's open wait took while the
// agent is in a turn: that turn uses it now, so its time is not started again at the next.
func (d *Daemon) usedInTurn(l wire.Lease, grant *waiter) { //nolint:gocritic // hugeParam: a copy of the lease, as settle has
	d.admission.mu.Lock()
	_, running := d.admission.executing[l.Holder]
	d.admission.mu.Unlock()
	if !running {
		return
	}
	d.leaseMu.Lock()
	if d.unused[l.Holder][l.Resource] == grant {
		d.forgetUnused(l.Holder, l.Resource)
	}
	d.leaseMu.Unlock()
}
