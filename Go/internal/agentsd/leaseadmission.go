package agentsd

import (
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
func (d *Daemon) leasesAdmitted(id wire.UUID, waited bool) {
	d.leaseMu.Lock()
	delete(d.unused, id)
	if !waited {
		d.leaseMu.Unlock()
		return
	}
	events := d.loadLeases()
	moved := false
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
	d.settle(events)
}
