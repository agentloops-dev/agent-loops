package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Power changes (#9032, model tla/MachinePower.tla, config MachinePowerFixed). The control
// plane counts each machine's starts and stops: each list and each start or stop call reads
// the provider's state, and a change of class (up or down; "failed" and words it does not
// know are neither) is one change, with a key that only grows. Rows carry a machine's last
// changes, and a start or stop answer the key of the change its call made, so the caller's
// machine.started or machine.stopped and the lifecycle watcher's have the same event id.
//
// The record is in the store, one a provider, so every copy of the control plane counts the
// same changes with the same keys, also after a restart: a copy that sees a change reads the
// record again before it writes, and a change another copy wrote first is no change.

// MachinePowerPrefix is where each provider's power changes are kept.
// store-bounds: kind=key-value; count=16 changes a machine, the machines its provider lists; size=256KiB a record; age=until-deleted; applied=on write, and when the provider is removed
const MachinePowerPrefix = "v1/machine-power/"

const (
	// powerChangesMost is how many changes a machine keeps: past what a watcher misses
	// between two looks.
	powerChangesMost = 16
	// powerRecordMost bounds a record; a write over it keeps fewer machines.
	powerRecordMost = 256 << 10
	// powerWrites is how often a write tries again when another copy wrote first.
	powerWrites = 5
)

func machinePowerKey(provider string) string { return MachinePowerPrefix + provider + ".json" }

// powerRecord is a provider's record: each machine's class and changes, and the next key.
type powerRecord struct {
	Next int64 `json:"next"`
	// Rev grows by one with each write, so a copy keeps the newest record it read or wrote
	// (#9063): an update that read before another wrote must not put the older one back.
	Rev      int64                   `json:"rev,omitempty"`
	Machines map[string]machinePower `json:"machines"`
}

// machinePower is one machine's class as the control plane saw it last, and its changes,
// the oldest first.
type machinePower struct {
	Class int `json:"class"`
	// When the class was last set: a list from before it says what was.
	At      time.Time                 `json:"at"`
	Changes []wire.MachinePowerChange `json:"changes,omitempty"`
	// A command has counted a change, but the provider might still list the old state.
	// The deadline lets lists recover the state if the control plane stops mid-command.
	PendingUntil *time.Time `json:"pendingUntil,omitempty"`
}

// powerClass is whether a provider's state is up (1), down (-1) or neither (0). The words
// are the lifecycle watcher's (agentsd's machinePower).
func powerClass(state string) int {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running", "starting", "available", "online", "active", "ready":
		return 1
	case "stopped", "stopping", "suspended", "shutdown", "off", "terminated", "hibernated", "deallocated", "shutoff":
		return -1
	}
	return 0
}

// see applies what was seen of one machine: class c. The first class seen is no change.
// It gives the change it added, if any.
func (r *powerRecord) see(workspace string, c int, at time.Time, by *string) *wire.MachinePowerChange {
	if c == 0 {
		return nil
	}
	m, known := r.Machines[workspace]
	if known && (m.Class == c || at.Before(m.At)) {
		return nil
	}
	m.Class, m.At = c, at
	m.PendingUntil = nil
	var added *wire.MachinePowerChange
	if known {
		t := "started"
		if c < 0 {
			t = "stopped"
		}
		r.Next++
		change := wire.MachinePowerChange{Key: r.Next, Type: t, By: by}
		m.Changes = append(m.Changes, change)
		if len(m.Changes) > powerChangesMost {
			m.Changes = slices.Clone(m.Changes[len(m.Changes)-powerChangesMost:])
		}
		added = &change
	}
	r.Machines[workspace] = m
	return added
}

func (r *powerRecord) observe(workspace string, c int, at time.Time) {
	m := r.Machines[workspace]
	// A provider can accept Stop before its inventory shows the machine down.
	// Keep the person's change while the list catches up, including after a restart.
	if m.PendingUntil != nil && m.Class == c && m.personStop() && !at.Before(m.At) {
		m.At, m.PendingUntil = at, nil
		r.Machines[workspace] = m
		return
	}
	if m.ignoresList(at) {
		return
	}
	r.see(workspace, c, at, nil)
}

func (m machinePower) personStop() bool {
	return len(m.Changes) > 0 && deref(m.Changes[len(m.Changes)-1].By) == "person"
}

func (m machinePower) ignoresList(at time.Time) bool {
	return at.Before(m.At) || (m.PendingUntil != nil && at.Before(*m.PendingUntil))
}

// powerUpdate reads the provider's record, applies change to it and writes it when it
// changed, again when another copy wrote first. It keeps what it read or wrote here.
func (p *Providers) powerUpdate(provider string, change func(r *powerRecord) bool) error {
	ctx := context.Background()
	key := machinePowerKey(provider)
	for range powerWrites {
		r := powerRecord{Machines: map[string]machinePower{}}
		when := store.Absent
		object, err := p.store.Get(ctx, key)
		if err != nil {
			return err
		}
		if object != nil {
			_ = json.Unmarshal(object.Data, &r)
			if r.Machines == nil {
				r.Machines = map[string]machinePower{}
			}
			when = store.Matching(object.ETag)
		}
		if !change(&r) {
			p.keepPower(provider, r)
			return nil
		}
		r.Rev++
		data, _ := json.Marshal(r)
		for len(data) > powerRecordMost && len(r.Machines) > 0 {
			delete(r.Machines, slices.Sorted(maps.Keys(r.Machines))[0])
			data, _ = json.Marshal(r)
		}
		if _, err := p.store.Put(ctx, key, data, when); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return err
		}
		p.keepPower(provider, r)
		return nil
	}
	return errors.New("another copy kept changing the record")
}

// keepPower keeps r as this copy's record unless it already keeps a newer one: updates run
// at once, and one that read before another wrote can return after it (#9063).
func (p *Providers) keepPower(provider string, r powerRecord) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if kept, ok := p.power[provider]; ok && kept.Rev > r.Rev {
		return
	}
	p.power[provider] = r
}

// seePower applies a list of the provider's machines: each one's state, and the machines it
// no longer lists go. It reads the record each time, as another copy may have written it,
// and writes only when the list changed it.
func (p *Providers) seePower(provider string, listed []MachineInfo, at time.Time) {
	err := p.powerUpdate(provider, func(r *powerRecord) bool {
		before, _ := json.Marshal(r)
		seen := map[string]bool{}
		for i := range listed {
			w := &listed[i]
			seen[w.ID] = true
			r.observe(w.ID, powerClass(w.State), at)
		}
		for id, m := range r.Machines {
			if !seen[id] && !m.ignoresList(at) {
				delete(r.Machines, id)
			}
		}
		after, _ := json.Marshal(r)
		return !bytes.Equal(before, after)
	})
	if err != nil {
		p.log("workspace: could not keep the power changes of " + provider + ": " + errorWords(err))
	}
}

// callPower is a start or stop call's change: the machine's state as the provider's last list
// said it, then the call's class. It gives the key of the change the call made, or 0 for none.
func (p *Providers) callPower(provider, workspace string, c int, by *string) int64 {
	var made int64
	before, listedAt := p.listedStateAt(provider, workspace)
	now := time.Now()
	err := p.powerUpdate(provider, func(r *powerRecord) bool {
		made = 0
		prior, known := r.Machines[workspace]
		if before != "" {
			r.observe(workspace, powerClass(before), listedAt)
		}
		if added := r.see(workspace, c, now, by); added != nil {
			made = added.Key
			m := r.Machines[workspace]
			deadline := now.Add(p.timing.Calls.Long)
			m.PendingUntil = &deadline
			r.Machines[workspace] = m
		}
		current := r.Machines[workspace]
		return !known || prior.Class != current.Class || !prior.At.Equal(current.At)
	})
	if err != nil {
		p.log("workspace: could not keep the power change of " + workspace + " at " + provider + ": " + errorWords(err))
		return 0
	}
	return made
}

// finishPower ends a call's transition. A list asked for during the call can still say
// what was. When the provider refused the call, take back its change and keep its key used.
func (p *Providers) finishPower(provider, workspace string, key int64, refused bool) {
	if key == 0 {
		return
	}
	at := time.Now()
	err := p.powerUpdate(provider, func(r *powerRecord) bool {
		m, ok := r.Machines[workspace]
		if !ok || len(m.Changes) == 0 || m.Changes[len(m.Changes)-1].Key != key {
			return false
		}
		if refused && m.personStop() {
			select {
			case <-p.done:
				// The provider might still finish the stop. Keep its source and let
				// the next control plane check the state.
				return false
			default:
			}
		}
		if refused {
			m.Changes = m.Changes[:len(m.Changes)-1]
			m.Class = -m.Class
		}
		if refused || !m.personStop() {
			m.PendingUntil = nil
		}
		m.At = at
		r.Machines[workspace] = m
		return true
	})
	if err != nil {
		p.log("workspace: could not finish the power change of " + workspace + " at " + provider + ": " + errorWords(err))
	}
}

// listedStateAt is the workspace's state in the provider's last list and when it was asked for,
// or "".
func (p *Providers) listedStateAt(provider, workspace string) (string, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if l := p.listed[provider]; l != nil && l.listedAt != nil {
		for i := range l.workspaces {
			w := &l.workspaces[i]
			if w.ID == workspace {
				return w.State, l.observedAt
			}
		}
	}
	return "", time.Time{}
}

// powerOf is a machine's last changes as this copy knows them; nil when it knows none.
// It reads the record when this copy has not yet.
func (p *Providers) powerOf(provider, workspace string) []wire.MachinePowerChange {
	p.mu.Lock()
	r, ok := p.power[provider]
	p.mu.Unlock()
	if !ok {
		if p.powerUpdate(provider, func(*powerRecord) bool { return false }) != nil {
			return nil
		}
		p.mu.Lock()
		r = p.power[provider]
		p.mu.Unlock()
	}
	return append([]wire.MachinePowerChange{}, r.Machines[workspace].Changes...)
}

// forgetPower deletes a provider's power changes, when the provider goes.
func (p *Providers) forgetPower(provider string) {
	p.mu.Lock()
	delete(p.power, provider)
	p.mu.Unlock()
	if err := p.store.Delete(context.Background(), machinePowerKey(provider)); err != nil {
		p.log("workspace: could not forget the power changes of " + provider + ": " + errorWords(err))
	}
}

// withPowerChange is a start or stop answer's row with the key of the change its call made.
func withPowerChange(row any, key int64) any {
	if key == 0 {
		return row
	}
	switch r := row.(type) {
	case wire.ControlMachine:
		r.PowerChange = &key
		return r
	case interface{ WithPowerChange(int64) any }:
		return r.WithPowerChange(key)
	}
	return row
}
