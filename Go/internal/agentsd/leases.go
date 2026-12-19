package agentsd

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/browser"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Resource leases (036), as the Swift host keeps them (LeaseBook, DaemonCore+Leases): one
// book in <root>/leases.json of who holds what and who waits, the person's declared
// resources in <root>/resources.json, and resources/changed whenever either moves.

const (
	leaseDefaultMinutes = 30
	leaseMaximumMinutes = 240
	leaseWarning        = 5 * time.Minute
	mostHolders         = 20
)

// What leases.json and resources.json hold at most: a resource's name, what is leased or waited
// for, a resource's line, and the notices of the agents, each agent's, and their age.
const (
	leaseNameMost     = 256
	leaseEntriesMost  = 1000
	leaseLineMost     = 1000
	leaseNoticesMost  = 100
	leaseNoticeAgents = 1000
	declaredMost      = 1000
	declaredMostBytes = 16 << 10
	leaseNamesTooLong = "A resource's name is at most 256 bytes, so nothing was leased."
	leaseBookFull     = "This machine holds 1,000 resources, the most it can, so nothing was leased. Release one first."
	leaseLineFull     = "1,000 agents are in line for that, the most there can be. Ask again later."
)

type leaseRules struct {
	Holders        int64  `json:"holders"`
	DefaultMinutes *int64 `json:"defaultMinutes,omitempty"`
	MaximumMinutes *int64 `json:"maximumMinutes,omitempty"`
}

var standardRules = leaseRules{Holders: 1}

func (r leaseRules) ceiling() int64 {
	if r.MaximumMinutes != nil {
		return min(*r.MaximumMinutes, leaseMaximumMinutes)
	}
	return leaseMaximumMinutes
}

// length is LeaseRules.length: what was asked, else the usual length, within the ceiling.
func (r leaseRules) length(minutes *int64) (time.Duration, bool) {
	asked := int64(leaseDefaultMinutes)
	if r.DefaultMinutes != nil {
		asked = *r.DefaultMinutes
	}
	asked = min(asked, r.ceiling())
	if minutes != nil {
		asked = *minutes
	}
	asked = max(1, asked)
	given := min(asked, r.ceiling())
	return time.Duration(given) * time.Minute, asked > given
}

// waiter is a place in line. Its wait is the agent's event wait (#2361); a book from
// before that has a waitID, which is read and dropped.
type waiter struct {
	AgentID wire.UUID `json:"agentID"`
	AskedAt wire.Date `json:"askedAt"`
	Minutes *int64    `json:"minutes,omitempty"`
	// By is when its step stops mattering (#4268): the line is in this order, none last.
	By     *wire.Date `json:"by,omitempty"`
	WaitID *wire.UUID `json:"waitID,omitempty"`
}

type leaseEntry struct {
	Kind        wire.ResourceKind `json:"kind"`
	DisplayName string            `json:"displayName"`
	Leases      []wire.Lease      `json:"leases"`
	Line        []waiter          `json:"line"`
	Rules       leaseRules        `json:"rules"`
}

func (e *leaseEntry) full() bool { return int64(len(e.Leases)) >= max(1, e.Rules.Holders) }

// leaseNotice is LeaseNotice: told to its agent at its next lease call. kind is
// {"endedByPerson":{}}, {"expired":{}} or {"endingSoon":{"expiresAt":…}}.
type leaseNotice struct {
	Resource    wire.ResourceName `json:"resource"`
	DisplayName string            `json:"displayName"`
	Kind        noticeKind        `json:"kind"`
	At          wire.Date         `json:"at"`
	// KeptUntil is when an expired lease's kept place ends; none is leaseKeptWindow after At.
	KeptUntil *wire.Date `json:"keptUntil,omitempty"`
}

type noticeKind struct {
	EndedByPerson *struct{} `json:"endedByPerson,omitempty"`
	Expired       *struct{} `json:"expired,omitempty"`
	EndingSoon    *struct {
		ExpiresAt wire.Date `json:"expiresAt"`
	} `json:"endingSoon,omitempty"`
}

type leaseBook struct {
	Entries map[wire.ResourceName]*leaseEntry `json:"entries"`
	Notices map[string][]leaseNotice          `json:"notices"`
	// Kept is each agent's kept places (#4041), by agent.
	Kept map[string][]keptPlace `json:"kept,omitempty"`
}

// leaseEvent is what the book did, for settle to say.
type leaseEvent struct {
	granted, released, extended bool
	lease                       wire.Lease
	waiter                      *waiter
	ending                      string // released: released, expired, endedByPerson, holderStopped, holderArchived, couldNotStart, refusedByAdmission
}

type leaseState struct {
	leaseMu   sync.Mutex
	book      *leaseBook
	declared  []wire.DeclaredResource
	leaseTick *time.Timer
	// unused is each grant from a line that its holder has not had a turn with yet, with
	// the place it came from (#8360). The pointer identifies that grant to its wake job.
	// This map is not kept over a restart.
	unused map[wire.UUID]map[wire.ResourceName]*waiter
	capacityState
}

func resourceName(given string) (wire.ResourceName, bool) {
	k := strings.ToLower(strings.TrimSpace(given))
	return wire.ResourceName(k), k != ""
}

func (d *Daemon) leasesFile() string    { return filepath.Join(d.Store.Loc.Root, "leases.json") }
func (d *Daemon) resourcesFile() string { return filepath.Join(d.Store.Loc.Root, "resources.json") }

// loadLeases reads the book and the declarations once. A place in line keeps its place;
// its wait is on the agent's record (reconcileLineWaits).
func (d *Daemon) loadLeases() []leaseEvent {
	if d.book != nil {
		return nil
	}
	d.book = &leaseBook{Entries: map[wire.ResourceName]*leaseEntry{}, Notices: map[string][]leaseNotice{}}
	if b, err := os.ReadFile(d.leasesFile()); err == nil {
		var raw struct {
			Entries map[wire.ResourceName]struct {
				leaseEntry
				Lease *wire.Lease `json:"lease"`
			} `json:"entries"`
			Notices map[string][]leaseNotice `json:"notices"`
			Kept    map[string][]keptPlace   `json:"kept"`
		}
		if err := diskjson.Unmarshal(b, &raw); err == nil {
			for name, e := range raw.Entries {
				entry := e.leaseEntry
				if entry.Leases == nil && e.Lease != nil { // a book from before many holders
					entry.Leases = []wire.Lease{*e.Lease}
				}
				if entry.Rules.Holders < 1 {
					entry.Rules = standardRules
				}
				for i := range entry.Line {
					entry.Line[i].WaitID = nil
				}
				d.book.Entries[name] = &entry
			}
			if raw.Notices != nil {
				d.book.Notices = raw.Notices
			}
			d.book.Kept = raw.Kept
		} else {
			log.Printf("leases: could not read %s: %v", d.leasesFile(), err)
		}
	}
	if b, err := os.ReadFile(d.resourcesFile()); err == nil {
		if err := diskjson.Unmarshal(b, &d.declared); err != nil {
			log.Printf("leases: could not read %s: %v", d.resourcesFile(), err)
		}
	}
	d.noteCapacityLine()
	var events []leaseEvent
	for _, r := range d.declared {
		events = append(events, d.setRules(r.Name, rulesOf(r))...)
	}
	events = append(events, d.lapse(now().Time())...)
	// Whoever read the book, its holders' deadlines need the timer: after a restart with
	// a line and nothing run out, nothing else arms it (#8160).
	d.aimLeaseTimer()
	return events
}

func rulesOf(r wire.DeclaredResource) leaseRules {
	return leaseRules{Holders: max(1, r.Holders), DefaultMinutes: r.DefaultMinutes, MaximumMinutes: r.MaximumMinutes}
}

func (d *Daemon) saveLeases() {
	b, err := diskjson.Marshal(d.book)
	if err == nil {
		// store-bounds: kind=key-value; count=1000; size=1MiB a resource (20 leases and 1000 in line); age=until-deleted; applied=on write (refused), 100 notices an agent, of 1000 agents, for 90 days
		err = store.WriteAtomically(d.leasesFile(), b, 0o644)
	}
	if err != nil {
		log.Printf("leases: could not save: %v", err)
	}
}

func (d *Daemon) store(name wire.ResourceName, e *leaseEntry) {
	if len(e.Leases) == 0 && len(e.Line) == 0 {
		delete(d.book.Entries, name)
	} else {
		d.book.Entries[name] = e
	}
}

// toldWhenItEnds is a lease's Warned as lease_resource grants or extends it: one that ends
// within leaseWarning is warned by the reply that says when it ends, so no notice says it
// again in the agent's next reply (#4569). A grant from the line says no time, so it keeps
// its notice.
func toldWhenItEnds(l wire.Lease, at wire.Date) bool {
	return l.ExpiresAt.Time().Sub(at.Time()) <= leaseWarning
}

func (d *Daemon) leaveNotice(n leaseNotice, agent wire.UUID) {
	list := d.book.Notices[string(agent)]
	list = append(list, n)
	d.book.Notices[string(agent)] = list[max(0, len(list)-leaseNoticesMost):]
}

// pruneNotices forgets the notices of 90 days, and those of the agents told longest ago over the
// count. Called with leaseMu held.
func (d *Daemon) pruneNotices(at time.Time) {
	for agent, list := range d.book.Notices {
		list = slices.DeleteFunc(list, func(n leaseNotice) bool { return at.Sub(n.At.Time()) >= store.MaxAge })
		list = list[max(0, len(list)-leaseNoticesMost):]
		if len(list) == 0 {
			delete(d.book.Notices, agent)
		} else {
			d.book.Notices[agent] = list
		}
	}
	if over := len(d.book.Notices) - leaseNoticeAgents; over > 0 {
		last := func(agent string) wire.Date { l := d.book.Notices[agent]; return l[len(l)-1].At }
		agents := slices.SortedFunc(maps.Keys(d.book.Notices), func(a, b string) int {
			return cmp.Or(cmp.Compare(last(a), last(b)), cmp.Compare(a, b))
		})
		for _, agent := range agents[:over] {
			delete(d.book.Notices, agent)
		}
	}
}

// handOn gives free places to the line, in its order (lineBefore: priority, `by`, first to
// ask). A compute resource's line waits while the machine is near or full, and is served one
// a look after (#4579). One whose turn admission refuses is passed over and keeps its
// place (#8360).
func (d *Daemon) handOn(name wire.ResourceName, e *leaseEntry) []leaseEvent {
	var events []leaseEvent
	if !e.full() && len(e.Line) > 1 {
		orderLine(e, d.lineRank)
	}
	for !e.full() && d.nextInLine(e) >= 0 && !d.heldByCapacity(name, e) {
		events = append(events, d.grantNext(name, e))
	}
	return events
}

// grantNext gives the first in e's line that can run a place (nextInLine must not be -1).
func (d *Daemon) grantNext(name wire.ResourceName, e *leaseEntry) leaseEvent {
	i := d.nextInLine(e)
	next := e.Line[i]
	e.Line = append(e.Line[:i:i], e.Line[i+1:]...)
	d.noteUnused(name, &next)
	length, _ := e.Rules.length(next.Minutes)
	t := now()
	l := wire.Lease{Resource: name, DisplayName: e.DisplayName, Holder: next.AgentID, GrantedAt: t,
		ExpiresAt: wire.DateOf(t.Time().Add(length))}
	e.Leases = append(e.Leases, l)
	return leaseEvent{granted: true, lease: l, waiter: &next}
}

func (d *Daemon) setRules(name wire.ResourceName, rules leaseRules) []leaseEvent {
	e := d.book.Entries[name]
	if e == nil || e.Rules == rules {
		return nil
	}
	e.Rules = rules
	events := d.handOn(name, e)
	d.store(name, e)
	return events
}

// lapse ends what has run out and warns once of what is about to.
func (d *Daemon) lapse(at time.Time) []leaseEvent {
	var events []leaseEvent
	d.pruneKept(at)
	d.pruneNotices(at)
	for name, e := range d.book.Entries {
		var kept []wire.Lease
		for _, l := range e.Leases {
			if !l.ExpiresAt.Time().After(at) {
				// It keeps its place for a while, as of when it ran out (#4041). One that came
				// from the line and ran out before its holder had a turn keeps the place it had
				// in the line, for the lease's length (#9745).
				kept := keptPlace{Resource: name, AskedAt: l.ExpiresAt, Until: wire.DateOf(at.Add(leaseKeptWindow))}
				if w := d.unused[l.Holder][name]; w != nil {
					kept.AskedAt = w.AskedAt
					kept.Until = wire.DateOf(at.Add(max(leaseKeptWindow, l.ExpiresAt.Time().Sub(l.GrantedAt.Time()))))
				}
				d.forgetUnused(l.Holder, name)
				d.keepPlace(l.Holder, kept)
				d.leaveNotice(leaseNotice{Resource: name, DisplayName: l.DisplayName, Kind: noticeKind{Expired: &struct{}{}},
					At: wire.DateOf(at), KeptUntil: &kept.Until}, l.Holder)
				events = append(events, leaseEvent{released: true, lease: l, ending: "expired"})
				continue
			}
			if !l.Warned && l.ExpiresAt.Time().Sub(at) <= leaseWarning {
				l.Warned = true
				k := noticeKind{EndingSoon: &struct {
					ExpiresAt wire.Date `json:"expiresAt"`
				}{l.ExpiresAt}}
				d.leaveNotice(leaseNotice{Resource: name, DisplayName: l.DisplayName, Kind: k, At: wire.DateOf(at)}, l.Holder)
			}
			kept = append(kept, l)
		}
		e.Leases = kept
		events = append(events, d.handOn(name, e)...)
		d.store(name, e)
	}
	return events
}

func (d *Daemon) nextDeadline() (time.Time, bool) {
	var next time.Time
	for _, e := range d.book.Entries {
		for _, l := range e.Leases {
			ts := []time.Time{l.ExpiresAt.Time()}
			if !l.Warned {
				ts = append(ts, l.ExpiresAt.Time().Add(-leaseWarning))
			}
			for _, t := range ts {
				if next.IsZero() || t.Before(next) {
					next = t
				}
			}
		}
	}
	return next, !next.IsZero()
}

// lapseLeasesNow ends the leases that have run out by now and hands them on, as the
// leases timer does.
func (d *Daemon) lapseLeasesNow() {
	d.leaseMu.Lock()
	events := d.loadLeases()
	events = append(events, d.lapse(now().Time())...)
	d.leasesChanged()
	d.leaseMu.Unlock()
	d.settle(events)
}

// leasesChanged saves the book, says resources/changed and aims the timer at what is next.
// Called with leaseMu held.
func (d *Daemon) leasesChanged() {
	d.saveLeases()
	snap := d.leaseSnapshot()
	d.goJob("resources/changed", func() { Broadcast(d, wire.NotifyResourcesChanged, snap) })
	// The Agent Browser panes say which session holds the browser (#3916).
	d.goJob("browser holder", d.tellBrowserHolder)
	d.aimLeaseTimer()
}

// aimLeaseTimer aims the leases timer at the next deadline in the book, or stops it when
// there is none. Called with leaseMu held.
func (d *Daemon) aimLeaseTimer() {
	if d.leaseTick != nil {
		d.leaseTick.Stop()
		d.leaseTick = nil
	}
	if at, ok := d.nextDeadline(); ok {
		d.leaseTick = time.AfterFunc(max(0, time.Until(at))+50*time.Millisecond, d.jobFunc("leases timer", func() {
			d.leaseMu.Lock()
			events := d.lapse(now().Time())
			d.leasesChanged()
			d.leaseMu.Unlock()
			d.settle(events)
		}))
	}
}

func clock(d wire.Date) string { return d.Time().Local().Format("15:04") }

func leaseMinutes(from, to wire.Date) int {
	return max(1, int(math.Round(to.Time().Sub(from.Time()).Minutes())))
}

// settle is DaemonCore.settle: notes in the holders' records, and lease.granted for each
// grant, which wakes the agent's wait for it (#2361). One whose turn came while nothing
// waited for it (its wait replaced, or open over a restart without it) is started again
// with the event all the same, so a lease never sits unused until it runs out.
func (d *Daemon) settle(events []leaseEvent) {
	for _, e := range events {
		l := e.lease
		waited := e.granted && e.waiter != nil && d.waitsForGrant(l.Holder, l.Resource)
		raised := d.raiseLeaseEvent(&e)
		if e.granted {
			d.watchSimulator(l)
		}
		if waited {
			d.usedInTurn(l, e.waiter)
		}
		switch {
		case e.granted && e.waiter != nil && !waited && raised != nil:
			d.record(l.Holder, runtimeNote("Leased "+l.DisplayName+" until "+clock(l.ExpiresAt)+"."))
			ev := *raised
			d.goJob("lease wake", func() { d.wake(l, e.waiter, ev) })
		case e.extended:
			d.record(l.Holder, runtimeNote("Extended the lease on "+l.DisplayName+" to "+clock(l.ExpiresAt)+"."))
		case e.granted:
			d.record(l.Holder, runtimeNote("Leased "+l.DisplayName+" until "+clock(l.ExpiresAt)+"."))
		case e.released:
			// A lease's Approve lasts until it is let go (#4264).
			d.forgetDriveLease(l.Holder, l.Resource)
			var note string
			switch e.ending {
			case "released":
				note = "Released " + l.DisplayName + "."
			case "expired":
				note = "The lease on " + l.DisplayName + " ran out at " + clock(now()) + "."
			case "endedByPerson":
				note = "You ended this agent's lease on " + l.DisplayName + "."
			case "holderStopped":
				note = "Let go of " + l.DisplayName + " when it was stopped."
			case "holderArchived":
				note = "Let go of " + l.DisplayName + " when it was archived."
			}
			// refusedByAdmission: leasesRefused says it, with why.
			if note != "" {
				d.record(l.Holder, runtimeNote(note))
			}
		}
	}
}

// heldNowWords is what a woken holder is told after the event: how long it is its. Its time
// starts when the woken turn starts (#9745), not when the words were written.
func heldNowWords(l wire.Lease) string {
	return fmt.Sprintf("You hold %s for %d minutes from the start of this turn. Carry on with what you needed it for, and release it with "+
		"release_resource when you are done.", l.DisplayName, leaseMinutes(l.GrantedAt, l.ExpiresAt))
}

// wake starts an agent whose turn came while nothing waited for it, with the event as a
// wait's wake says it. One that cannot be started passes the lease on.
func (d *Daemon) wake(l wire.Lease, grant *waiter, e wire.Event) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	err := d.promptFromApp(l.Holder, wakeWords(&e, 0)+"\n\n"+heldNowWords(l))
	if err == nil {
		return
	}
	reason := err.Error()
	if e, ok := err.(*Error); ok {
		reason = e.Message
	}
	d.passOnFailedWake(l, grant, reason)
}

// passOnFailedWake releases the original grant only if it is still unused.
func (d *Daemon) passOnFailedWake(l wire.Lease, grant *waiter, reason string) {
	d.leaseMu.Lock()
	if grant == nil || d.unused[l.Holder][l.Resource] != grant {
		d.leaseMu.Unlock()
		return
	}
	e := d.book.Entries[l.Resource]
	i := holderIndex(e, l.Holder)
	held := e.Leases[i]
	d.forgetUnused(l.Holder, l.Resource)
	e.Leases = append(e.Leases[:i], e.Leases[i+1:]...)
	events := append([]leaseEvent{{released: true, lease: held, ending: "couldNotStart"}}, d.handOn(l.Resource, e)...)
	d.store(l.Resource, e)
	d.leasesChanged()
	d.leaseMu.Unlock()
	d.record(l.Holder, runtimeNote(l.DisplayName+" came to this agent but it could not be started ("+reason+"), so it was passed on."))
	d.settle(events)
}

// promptFromApp queues the app's own words for an agent.
func (d *Daemon) promptFromApp(id wire.UUID, text string) error {
	a := d.Store.Agent(id)
	if a == nil {
		return noSuchAgent()
	}
	return d.enqueue(id, wire.QueuedPrompt{ID: store.NewUUID(), Text: text, QueuedAt: now(), From: wire.PromptOriginApp}, false)
}

// dropLeases lets go of everything an agent holds or waits for, as it stops or is archived.
func (d *Daemon) dropLeases(agent wire.UUID, ending string) {
	d.leaseMu.Lock()
	events := d.loadLeases()
	moved := false
	for name, e := range d.book.Entries {
		for i, w := range e.Line {
			if w.AgentID == agent {
				e.Line = append(e.Line[:i], e.Line[i+1:]...)
				moved = true
				break
			}
		}
		for i, l := range e.Leases {
			if l.Holder == agent {
				d.forgetUnused(agent, name)
				e.Leases = append(e.Leases[:i], e.Leases[i+1:]...)
				events = append(events, leaseEvent{released: true, lease: l, ending: ending})
				events = append(events, d.handOn(name, e)...)
				moved = true
				break
			}
		}
		d.store(name, e)
	}
	delete(d.book.Notices, string(agent))
	delete(d.unused, agent)
	if _, ok := d.book.Kept[string(agent)]; ok {
		delete(d.book.Kept, string(agent))
		moved = true
	}
	if moved {
		d.leasesChanged()
	}
	d.leaseMu.Unlock()
	d.settle(events)
}

// leaseSnapshot is buildLeaseSnapshot: declared resources first, then what this host
// finds (its screen), then any other the book names. Called with leaseMu held.
func (d *Daemon) leaseSnapshot() wire.LeaseSnapshot {
	at := now()
	var rows []wire.ResourceState
	drawn := map[wire.ResourceName]bool{}
	row := func(name wire.ResourceName, kind wire.ResourceKind, display string, gone bool, declared *wire.DeclaredResource) wire.ResourceState {
		return d.leaseSnapshotRowLocked(name, kind, display, gone, declared, at)
	}
	for i := range d.declared {
		dr := d.declared[i]
		rows = append(rows, row(dr.Name, "named", dr.DisplayName, false, &dr))
		drawn[dr.Name] = true
	}
	if !drawn["screen"] {
		rows = append(rows, row("screen", "screen", "Screen, mouse and keyboard", false, nil))
		drawn["screen"] = true
	}
	// The machine's browser (#3533), which one agent at a time drives.
	if b := wire.ResourceName(browser.Resource); !drawn[b] {
		rows = append(rows, row(b, "browser", browser.DisplayName, false, nil))
		drawn[b] = true
	}
	// The machine's capacity (#4579): named, so a client from before it reads it as any other.
	if !drawn[capacityResource] {
		rows = append(rows, row(capacityResource, "named", capacityDisplay(), false, nil))
		drawn[capacityResource] = true
	}
	for name, e := range d.book.Entries {
		if !drawn[name] {
			rows = append(rows, row(name, e.Kind, e.DisplayName, e.Kind != "named", nil))
		}
	}
	sortLeaseRows(rows)
	if rows == nil {
		rows = []wire.ResourceState{}
	}
	return wire.LeaseSnapshot{Resources: rows, At: at}
}

// leaseSnapshotRowLocked is one resource's row in the lease snapshot at the time at.
// Call it with leaseMu held.
func (d *Daemon) leaseSnapshotRowLocked(name wire.ResourceName, kind wire.ResourceKind, display string, gone bool, declared *wire.DeclaredResource, at wire.Date) wire.ResourceState {
	e := d.book.Entries[name]
	r := wire.ResourceState{Name: name, Kind: kind, DisplayName: display, IsGone: gone, Declared: declared, Line: []wire.LineMember{}}
	places := int64(1)
	if e != nil {
		r.DisplayName = e.DisplayName
		// A copy: the snapshot is sent off this lock while the book moves on.
		r.Holds = append([]wire.Lease{}, e.Leases...)
		places = max(1, e.Rules.Holders)
		r.Line = append(r.Line, d.leaseLineMembersLocked(name, e)...)
		if leaseEndingSoon(e, at) {
			r.EndingSoon = true
		}
	}
	if declared != nil {
		r.DisplayName = declared.DisplayName
		places = declared.Holders
	}
	if why := d.capacityWait(name, e); why != "" {
		r.CapacityWait = &why
	}
	if why := d.ciWait(name, e); why != "" {
		r.CapacityWait = &why
	}
	if len(r.Holds) > 0 {
		first := r.Holds[0]
		r.Lease = &first
	}
	p := float64(places)
	r.Places = &p
	return r
}

// leaseLineMembersLocked is e's line for the snapshot: each place, and whether its wait
// for lease.granted is open. Call it with leaseMu held.
func (d *Daemon) leaseLineMembersLocked(name wire.ResourceName, e *leaseEntry) []wire.LineMember {
	line := make([]wire.LineMember, 0, len(e.Line))
	for _, w := range e.Line {
		// Open: its wait for lease.granted is open, so the event starts it (#2361).
		open := false
		if a := d.Store.Agent(w.AgentID); a != nil && a.EventWait != nil && a.EventWait.Ending == nil {
			res, ok := lineWaitResource(a.EventWait, w.AgentID)
			open = ok && res == name
		}
		line = append(line, wire.LineMember{AgentID: w.AgentID, AskedAt: w.AskedAt, IsCallOpen: open})
	}
	return line
}

// leaseEndingSoon is whether a lease of e ends within leaseWarning after at.
func leaseEndingSoon(e *leaseEntry, at wire.Date) bool {
	for _, l := range e.Leases {
		if l.ExpiresAt > at && l.ExpiresAt.Time().Sub(at.Time()) <= leaseWarning {
			return true
		}
	}
	return false
}

// sortLeaseRows puts the declared rows first, then by kind, then by name.
func sortLeaseRows(rows []wire.ResourceState) {
	order := map[wire.ResourceKind]int{"screen": 0, "simulator": 1, "browser": 2, "named": 3}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.Declared == nil) != (b.Declared == nil) {
			return a.Declared != nil
		}
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		if !strings.EqualFold(a.DisplayName, b.DisplayName) {
			return strings.ToLower(a.DisplayName) < strings.ToLower(b.DisplayName)
		}
		return a.Name < b.Name
	})
}

func leaseRefused(msg string) error { return &Error{Code: wire.FailureLeaseRefused, Message: msg} }

// declaredProblem is DeclaredResource.problem.
func declaredProblem(r wire.DeclaredResource) string {
	switch {
	case strings.TrimSpace(r.DisplayName) == "":
		return "Give it a name."
	case r.Name == "screen" || strings.HasPrefix(string(r.Name), "simulator:") || strings.HasPrefix(string(r.Name), "browser:") ||
		r.Name == capacityResource || isCI(r.Name):
		return r.DisplayName + " is found on the Mac by itself; choose another name."
	case strings.TrimSpace(r.Description) == "":
		return "Say what it is for, so agents know when to take it."
	case r.Holders < 1 || r.Holders > mostHolders:
		return fmt.Sprintf("Between 1 and %d agents may hold it at once.", mostHolders)
	}
	ceiling := int64(leaseMaximumMinutes)
	if r.MaximumMinutes != nil {
		ceiling = *r.MaximumMinutes
	}
	if ceiling < 1 || ceiling > leaseMaximumMinutes {
		return fmt.Sprintf("The longest a lease can run is between 1 and %d minutes.", leaseMaximumMinutes)
	}
	if r.DefaultMinutes != nil && (*r.DefaultMinutes < 1 || *r.DefaultMinutes > ceiling) {
		return fmt.Sprintf("The usual length is between 1 minute and the longest, %d.", ceiling)
	}
	return ""
}

func (d *Daemon) registerLeases() {
	// What an agent calls through the app's tools: a token this host never gave out is
	// not a conversation it has open (the app's tools come later).
	noConversation := func() error {
		return &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was leased."}
	}
	On(d, wire.CallResourcesLease, func(ctx context.Context, c *Client, _ wire.LeaseRequest) (wire.LeaseNote, error) {
		return wire.LeaseNote{}, noConversation()
	})
	On(d, wire.CallResourcesRelease, func(ctx context.Context, c *Client, _ wire.LeaseNameRequest) (wire.LeaseNote, error) {
		return wire.LeaseNote{}, noConversation()
	})
	On(d, wire.CallResourcesList, func(ctx context.Context, c *Client, _ wire.LeaseTokenRequest) (wire.LeaseNote, error) {
		return wire.LeaseNote{}, noConversation()
	})
	On(d, wire.CallResourcesSnapshot, func(ctx context.Context, c *Client, _ wire.Empty) (wire.LeaseSnapshot, error) {
		return d.resourcesSnapshotNow(), nil
	})
	On(d, wire.CallResourcesEnd, func(ctx context.Context, c *Client, r wire.PersonEndRequest) (wire.LeaseSnapshot, error) {
		return d.leaseChangeByPerson(func() ([]leaseEvent, error) { return d.endLeasesByPersonLocked(r) })
	})
	On(d, wire.CallResourcesRemoveWaiter, func(ctx context.Context, c *Client, r wire.PersonRemoveRequest) (wire.LeaseSnapshot, error) {
		// Out of the line, its wait for its turn ends too, as Stop Waiting's does (#2361).
		defer d.endRemovedWaiterWait(r)
		return d.leaseChangeByPerson(func() ([]leaseEvent, error) { return d.removeWaiterByPersonLocked(r) })
	})
	On(d, wire.CallResourcesDeclare, func(ctx context.Context, c *Client, r wire.DeclareResourceRequest) (wire.LeaseSnapshot, error) {
		return d.leaseChangeByPerson(func() ([]leaseEvent, error) { return d.declareResourceLocked(&r) })
	})
	On(d, wire.CallResourcesRemove, func(ctx context.Context, c *Client, r wire.RemoveResourceRequest) (wire.LeaseSnapshot, error) {
		return d.leaseChangeByPerson(func() ([]leaseEvent, error) { return d.removeDeclaredResourceLocked(r) })
	})
	// While anything is held, the person's view is kept current every minute.
	d.goLoop("lease ticker", d.runLeaseTicker)
	d.goLoop("stall check", d.runStallTicker)
}

// leaseChangeByPerson runs a person's change f to the book with leaseMu held, and gives
// the snapshot after it.
func (d *Daemon) leaseChangeByPerson(f func() ([]leaseEvent, error)) (wire.LeaseSnapshot, error) {
	snap, events, err := d.saveLeaseChangeByPerson(f)
	d.settle(events)
	return snap, err
}

// saveLeaseChangeByPerson saves the book before the caller publishes its events.
func (d *Daemon) saveLeaseChangeByPerson(f func() ([]leaseEvent, error)) (wire.LeaseSnapshot, []leaseEvent, error) {
	d.leaseMu.Lock()
	loaded := d.loadLeases()
	events, err := f()
	if err == nil || len(loaded) > 0 {
		d.leasesChanged()
	}
	snap := d.leaseSnapshot()
	d.leaseMu.Unlock()
	return snap, append(loaded, events...), err
}

// resourcesSnapshotNow is resources/snapshot.
func (d *Daemon) resourcesSnapshotNow() wire.LeaseSnapshot {
	d.leaseMu.Lock()
	loaded := d.loadLeases()
	if len(loaded) > 0 {
		d.leasesChanged()
	}
	snap := d.leaseSnapshot()
	d.leaseMu.Unlock()
	d.settle(loaded)
	return snap
}

// endLeasesByPersonLocked is resources/end: the person ends a resource's leases, or one
// agent's lease of it. Call it with leaseMu held.
func (d *Daemon) endLeasesByPersonLocked(r wire.PersonEndRequest) ([]leaseEvent, error) {
	name, ok := resourceName(r.Name)
	if !ok {
		return nil, leaseRefused("Say which resource to end.")
	}
	var holder wire.UUID
	if r.AgentID != nil && strings.TrimSpace(*r.AgentID) != "" {
		given := strings.ToUpper(strings.TrimSpace(*r.AgentID))
		if !isUUID(given) {
			return nil, leaseRefused("Say which agent's lease to end.")
		}
		holder = wire.UUID(given)
	}
	var events []leaseEvent
	if e := d.book.Entries[name]; e != nil {
		events = d.endHeldLeasesLocked(name, e, holder)
	}
	if len(events) == 0 {
		if holder == "" {
			return nil, leaseRefused("Nobody holds " + r.Name + ".")
		}
		return nil, leaseRefused("That agent does not hold " + r.Name + ".")
	}
	return events, nil
}

// endHeldLeasesLocked ends e's leases that holder has, or all of them when holder is
// empty, tells each holder, and hands the resource on. Call it with leaseMu held.
func (d *Daemon) endHeldLeasesLocked(name wire.ResourceName, e *leaseEntry, holder wire.UUID) []leaseEvent {
	var events []leaseEvent
	var kept []wire.Lease
	for _, l := range e.Leases {
		if holder == "" || l.Holder == holder {
			d.forgetUnused(l.Holder, name)
			d.leaveNotice(leaseNotice{Resource: name, DisplayName: l.DisplayName, Kind: noticeKind{EndedByPerson: &struct{}{}}, At: now()}, l.Holder)
			events = append(events, leaseEvent{released: true, lease: l, ending: "endedByPerson"})
		} else {
			kept = append(kept, l)
		}
	}
	if len(events) > 0 {
		e.Leases = kept
		events = append(events, d.handOn(name, e)...)
		d.store(name, e)
	}
	return events
}

// endRemovedWaiterWait ends the wait for its turn of an agent the person took out of the
// line.
func (d *Daemon) endRemovedWaiterWait(r wire.PersonRemoveRequest) {
	name, _ := resourceName(r.Name)
	agent := wire.UUID(strings.ToUpper(strings.TrimSpace(r.AgentID)))
	if a := d.Store.Agent(agent); a != nil {
		if res, ok := lineWaitResource(a.EventWait, agent); ok && res == name && a.EventWait.Ending == nil {
			d.endWait(agent, "person", true)
		}
	}
}

// removeWaiterByPersonLocked is resources/removeWaiter: the person takes an agent out of
// a resource's line. Call it with leaseMu held.
func (d *Daemon) removeWaiterByPersonLocked(r wire.PersonRemoveRequest) ([]leaseEvent, error) {
	name, ok := resourceName(r.Name)
	agent := strings.ToUpper(strings.TrimSpace(r.AgentID))
	if !ok || !isUUID(agent) {
		return nil, leaseRefused("Say which resource and which agent.")
	}
	display := r.Name
	if e := d.book.Entries[name]; e != nil {
		display = e.DisplayName
		for i, w := range e.Line {
			if w.AgentID == wire.UUID(agent) {
				e.Line = append(e.Line[:i], e.Line[i+1:]...)
				d.store(name, e)
				return nil, nil
			}
		}
	}
	return nil, leaseRefused("That agent is not in line for " + display + ".")
}

// declareResourceLocked is resources/declare: the person declares a resource, or changes
// one. Call it with leaseMu held.
func (d *Daemon) declareResourceLocked(r *wire.DeclareResourceRequest) ([]leaseEvent, error) {
	res := r.Resource
	res.DisplayName = strings.TrimSpace(res.DisplayName)
	res.Description = strings.TrimSpace(res.Description)
	if n, ok := resourceName(string(res.Name)); ok {
		res.Name = n
	}
	if why := declaredProblem(res); why != "" {
		return nil, leaseRefused(why)
	}
	var replacing wire.ResourceName
	if r.Replacing != nil {
		replacing, _ = resourceName(*r.Replacing)
	}
	if len(res.DisplayName) > leaseNameMost || len(res.Name) > leaseNameMost {
		return nil, leaseRefused(fmt.Sprintf("A resource's name is at most %d bytes.", leaseNameMost))
	}
	if b, err := diskjson.Marshal(res); err != nil || len(b) > declaredMostBytes {
		return nil, leaseRefused(fmt.Sprintf("A declared resource is at most %d KiB: shorten its description.", declaredMostBytes>>10))
	}
	var list []wire.DeclaredResource
	for _, x := range d.declared {
		if x.Name == res.Name && res.Name != replacing {
			return nil, leaseRefused(res.DisplayName + " is declared already.")
		}
		if x.Name != res.Name && x.Name != replacing {
			list = append(list, x)
		}
	}
	if list = append(list, res); len(list) > declaredMost && len(list) > len(d.declared) {
		return nil, leaseRefused(fmt.Sprintf("This machine declares %d resources, the most it can. Remove one first.", declaredMost))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	if err := d.saveDeclared(list); err != nil {
		return nil, leaseRefused("Could not save it: " + err.Error())
	}
	return d.setRules(res.Name, rulesOf(res)), nil
}

// removeDeclaredResourceLocked is resources/remove: the person removes a declared
// resource. Call it with leaseMu held.
func (d *Daemon) removeDeclaredResourceLocked(r wire.RemoveResourceRequest) ([]leaseEvent, error) {
	name, _ := resourceName(r.Name)
	var list []wire.DeclaredResource
	found := false
	for _, x := range d.declared {
		if x.Name == name {
			found = true
		} else {
			list = append(list, x)
		}
	}
	if !found {
		return nil, leaseRefused(r.Name + " is not declared.")
	}
	if err := d.saveDeclared(list); err != nil {
		return nil, leaseRefused("Could not save it: " + err.Error())
	}
	return nil, nil
}

// runLeaseTicker sends the snapshot every minute while anything is held, until ctx ends.
func (d *Daemon) runLeaseTicker(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.broadcastHeldLeases()
		}
	}
}

// broadcastHeldLeases sends the snapshot when anything is held.
func (d *Daemon) broadcastHeldLeases() {
	d.leaseMu.Lock()
	held := false
	if d.book != nil {
		for _, e := range d.book.Entries {
			held = held || len(e.Leases) > 0
		}
	}
	var snap wire.LeaseSnapshot
	if held {
		snap = d.leaseSnapshot()
	}
	d.leaseMu.Unlock()
	if held {
		Broadcast(d, wire.NotifyResourcesChanged, snap)
	}
}

func (d *Daemon) saveDeclared(list []wire.DeclaredResource) error {
	if list == nil {
		list = []wire.DeclaredResource{}
	}
	b, err := diskjson.Marshal(list)
	if err == nil {
		// store-bounds: kind=key-value; count=1000; size=16KiB a resource; age=until-deleted; applied=on write (refused)
		err = store.WriteAtomically(d.resourcesFile(), b, 0o644)
	}
	if err == nil {
		d.declared = list
	}
	return err
}

func isUUID(s string) bool {
	return len(s) == 36 && strings.Count(s, "-") == 4
}
