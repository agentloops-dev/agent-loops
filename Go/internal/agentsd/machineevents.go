package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/verified/machinestate"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine lifecycle events (#8710): a machine of the person's made, ready, failed in its
// set-up, started, stopped, deleted, or asking to join. The control plane raises no event
// (each is raised by a machine and sealed), so two sources raise them:
//
//   - the daemon that made the call (make_machine, start_machine, stop_machine,
//     delete_machine) raises its event at once, with by = agent;
//   - the lifecycle watcher, on the one machine of the person's that holds the
//     person's watch (machines/watch, #10451), compares the machine list each time it looks, and raises what changed
//     somewhere else (the window, the web page, a pool, the provider) with by = provider,
//     and every set-up's ready, failed and stuck steps (#9034).
//
// Both give the same event id (the machine, the type and a key from the change), so the bus
// keeps one copy. A start's or a stop's key is the control plane's key of the power change
// (#9032, tla/MachinePower.tla): the caller raises it only when its call made the change, and
// the watcher raises each change since its last look, which it keeps with its watch, so a
// machine that takes the watch over goes on from it. A machine that asks to join its
// person's lock raises join_requested itself.
const (
	machineCreated       = "machine.created"
	machineReady         = "machine.ready"
	machineSetupFailed   = "machine.setup_failed"
	machineStuck         = "machine.stuck"
	machineStarted       = "machine.started"
	machineStopped       = "machine.stopped"
	machineDeleted       = "machine.deleted"
	machineJoinRequested = "machine.join_requested"
)

// machineLifecycle is every lifecycle event's name.
var machineLifecycle = []string{machineCreated, machineReady, machineSetupFailed, machineStuck,
	machineStarted, machineStopped, machineDeleted, machineJoinRequested}

func isMachineLifecycle(name string) bool { return slices.Contains(machineLifecycle, name) }

// machineEventsEvery is how often the lifecycle watcher looks: the servers' poll pace.
var machineEventsEvery = mcpPollDefault

// machineWindow is the key of a start or a stop on an older control plane, whose rows have
// no power changes: the 5-minute window the watcher saw it in.
const machineWindow = 5 * time.Minute

// machineKeptMost bounds the last look the watcher keeps with its watch (the control
// plane's machineWatchMost).
const machineKeptMost = 16 << 10

// machineErrorMost is how much of a failed step's error goes in the event: its tail, as a
// log's.
const machineErrorMost = 1000


// machineWindowKey is the change key of a start or a stop seen at t.
func machineWindowKey(t time.Time) string {
	return t.UTC().Truncate(machineWindow).Format(time.RFC3339)
}

// machinePowerKey is the change key of the control plane's power change n (#9032).
func machinePowerKey(n int64) string { return "power-" + strconv.FormatInt(n, 10) }

// machineSubject is the ref of the machine an event is about.
func machineSubject(machine string) wire.Ref {
	return wire.Ref{Provider: "agents", Type: "machine", ID: refTopic(machine)}
}

// machineEventID is the id envelope gives a lifecycle event: the same on every machine.
func machineEventID(name, machine, change string) string {
	id := machineSubject(machine).String() + "@" + name
	if change != "" {
		id += "/" + change
	}
	return id
}

// lifecycleChange is one lifecycle event to raise.
type lifecycleChange struct {
	name, machine, change, sentence string
	details                         map[string]string
}

// raiseMachineChange raises c, unless this machine raised its id already (the caller, then
// its own watcher).
func (d *Daemon) raiseMachineChange(c lifecycleChange) {
	if d.machineEventRaised(c) {
		return
	}
	details := map[string]string{}
	for k, v := range c.details {
		if v != "" {
			details[k] = v
		}
	}
	details["machine"], details["change"] = c.machine, c.change
	d.raise(wire.EventDraft{Name: c.name, At: now(), Scope: macScope(), Sentence: c.sentence, Details: details})
}

// machineEventRaised says whether this machine's log has c already.
func (d *Daemon) machineEventRaised(c lifecycleChange) bool {
	id := machineEventID(c.name, c.machine, c.change)
	d.eventMu.Lock()
	defer d.eventMu.Unlock()
	for i := len(d.eventList) - 1; i >= 0; i-- {
		e := d.eventList[i]
		if e.ID != nil && *e.ID == id {
			return true
		}
		if len(d.eventList)-i > eventMaximum/4 {
			break
		}
	}
	return false
}

// raiseMachineByAgent raises an event of the agent's own call.
func (d *Daemon) raiseMachineByAgent(agent wire.UUID, name, machine, change, sentence string, details map[string]string) {
	if details == nil {
		details = map[string]string{}
	}
	details["by"], details["agent"] = "agent", d.agentWho(agent)
	d.raiseMachineChange(lifecycleChange{name: name, machine: machine, change: change, sentence: sentence, details: details})
}

// raisePowerByAgent raises the started or stopped of the agent's own start or stop, keyed by
// the power change its call made (#9032). A call that made none (it joined a start or a stop
// under way, or an older control plane did not say) raises nothing: the lifecycle watcher
// raises the change once.
func (d *Daemon) raisePowerByAgent(agent wire.UUID, name, machine string, change int64, sentence string, details map[string]string) {
	if change <= 0 {
		return
	}
	d.raiseMachineByAgent(agent, name, machine, machinePowerKey(change), sentence, details)
}

// raiseMade is machine.created for make_machine: the machine made, at provider, with the
// options it asked for.
func (d *Daemon) raiseMade(agent wire.UUID, made *wire.MachineInfo, provider string, options map[string]json.RawMessage) {
	d.raiseMachineByAgent(agent, machineCreated, made.Name, made.ID,
		d.agentWho(agent)+" made the machine "+made.Name+" at "+provider+".",
		map[string]string{"id": made.ID, "provider": provider, "size": madeSize(options),
			"addresses": strings.Join(made.Addresses, ", ")})
}

// madeSize is the size a make asked for, when its options name one.
func madeSize(options map[string]json.RawMessage) string {
	for _, k := range []string{"size", "machine", "machineType", "machine_type", "type", "plan"} {
		var v string
		if json.Unmarshal(options[k], &v) == nil && v != "" {
			return v
		}
	}
	return ""
}

// raiseJoinRequested is machine.join_requested: this machine asks to join its person's lock.
func (d *Daemon) raiseJoinRequested(r *wire.LockJoinRequest) {
	machine := strings.TrimSpace(r.Name)
	if machine == "" {
		machine = d.envelopeMachine()
	}
	d.raiseMachineChange(lifecycleChange{name: machineJoinRequested, machine: machine, change: r.Request,
		sentence: machine + " asks to join your machines: approve it on one of your devices.",
		details:  map[string]string{"who": r.Name, "kind": string(r.Kind)}})
}

// machineSeen is one machine as the lifecycle watcher saw it.
type machineSeen struct {
	id, name, provider, state, host string
	addresses                       []string
	setup                           *wire.MachineSetup
	// A lease note has lifecycle row fields but no set-up history.
	restored bool
	// The control plane's power changes (#9032); nil from an older one.
	power []wire.MachinePowerChange
	// When the watcher saw this row; zero for a row it did not see itself.
	seenAt time.Time
}

// provisional identifies the row that the control plane adds while a make is in progress.
func (m *machineSeen) provisional() bool {
	return m.state == "starting" && m.id == "making-"+m.name
}

// machinesSeen is a list's machines, by provider and the provider's id for them.
func machinesSeen(listed wire.AgentMachines) map[string]machineSeen {
	out := map[string]machineSeen{}
	for _, p := range listed.Providers {
		for i := range p.Workspaces {
			w := &p.Workspaces[i]
			out[string(p.ID)+"/"+w.ID] = machineSeen{id: w.ID, name: w.Name, provider: p.Name, state: w.State,
				host: deref(w.Host), addresses: w.Addresses, setup: w.Setup, power: w.Power}
		}
	}
	return out
}

// machineInventory keeps the last row for each machine missing from an unconfirmed list.
// A provider that is no longer visible cannot confirm a deletion.
func machineInventory(listed wire.AgentMachines, last map[string]machineSeen) map[string]machineSeen {
	seen := machinesSeen(listed)
	confirmed := make(map[string]bool, len(listed.Providers))
	for _, p := range listed.Providers {
		confirmed[string(p.ID)] = p.InventoryConfirmed != nil && *p.InventoryConfirmed
	}
	for key, prior := range last { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		provider, _, _ := strings.Cut(key, "/")
		current, visible := confirmed[provider]
		if !visible {
			delete(last, key)
		} else if _, present := seen[key]; !present && !current {
			seen[key] = prior
		}
	}
	return seen
}

// machinePower is whether a provider's state is up (1), down (-1) or neither (0): making,
// failed, terminated (that begins deleted, not a stop: #9033), or a word the watcher does
// not know.
func machinePower(state string) int {
	return machinestate.Power(strings.ToLower(strings.TrimSpace(state)))
}

// machineTerminated is a provider state of terminated: the machine is being deleted.
// A preset that means "off" by that word maps it to stopped before the list (Compute
// Engine). A list that still says terminated has deleted the machine (#9033).
func machineTerminated(state string) bool {
	return strings.EqualFold(strings.TrimSpace(state), "terminated")
}

// lifecycleChanges is what changed between two looks, each a provider's change unless the
// caller raised it already. Nothing was there before the first look (was is nil): it raises
// only the power changes since the keys kept with the lease. keys is each machine's last
// power change raised: it is brought up to date, and a machine no longer listed goes.
// A state of terminated raises deleted, with the machine's id (the same id delete_machine
// uses), and no later look raises anything else for it: deleted is the last event (#9033).
func lifecycleChanges(was, seen map[string]machineSeen, keys map[string]int64, at time.Time) []lifecycleChange {
	var out []lifecycleChange
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{"by": "provider"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	deleted := func(m machineSeen) lifecycleChange {
		return lifecycleChange{name: machineDeleted, machine: m.name, change: m.id,
			sentence: "The machine " + m.name + " was deleted at " + m.provider + ".",
			details:  with(map[string]string{"id": m.id, "host": m.host})}
	}
	for key := range keys {
		if _, still := seen[key]; !still {
			delete(keys, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(seen)) {
		n := seen[key]
		w, before := was[key]
		// terminated begins deleted. A later state of the same machine raises nothing.
		if raise, done := terminatedLook(was, n, w, before, keys, key); done {
			if raise {
				out = append(out, deleted(n))
			}
			continue
		}
		// A pending or failed make has no provider inventory ID.
		if was != nil && !before && n.state != "failed" && !n.provisional() {
			out = append(out, lifecycleChange{name: machineCreated, machine: n.name, change: n.id,
				sentence: n.provider + " made the machine " + n.name + ".",
				details:  with(map[string]string{"id": n.id, "provider": n.provider, "addresses": strings.Join(n.addresses, ", ")})})
		}
		if n.power != nil {
			out = append(out, powerChanges(&n, keys, key, was != nil && !before)...)
		} else if before {
			out = append(out, windowChanges(&w, &n, at, with)...)
		}
		if was != nil && !w.restored {
			var prior *machineSeen
			if before {
				prior = &w
			}
			out = append(out, setupChanges(prior, &n, at)...)
		}
		// The next look reads this one's stalls at the time it was seen.
		n.seenAt = at
		seen[key] = n
	}
	for _, key := range slices.Sorted(maps.Keys(was)) {
		w := was[key]
		if _, still := seen[key]; w.provisional() || !machinestate.DeletedOnLook(true, true, w.state == "failed", false, !still) {
			continue
		}
		out = append(out, deleted(w))
	}
	return out
}

// terminatedLook is a row whose state is terminated, or one that was. It keeps the power
// keys, so a change during the delete is not raised after, and it raises nothing once
// deleted has begun. raise is deleted for a terminated row that is not a failed make.
// done is false for an ordinary look (#9033).
func terminatedLook(was map[string]machineSeen, n, w machineSeen, before bool, keys map[string]int64, key string) (raise, done bool) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	terminated := machineTerminated(n.state)
	priorTerminated := was != nil && before && machineTerminated(w.state)
	if !machinestate.IgnoreAfterDelete(terminated, priorTerminated) {
		return false, false
	}
	if n.power != nil {
		rememberPower(&n, keys, key)
	}
	return machinestate.DeletedOnLook(was != nil, before, w.state == "failed", terminated, false), true
}

// rememberPower keeps the newest power key of n, and raises nothing.
func rememberPower(n *machineSeen, keys map[string]int64, key string) {
	newest := keys[key]
	for _, c := range n.power {
		newest = max(newest, c.Key)
	}
	keys[key] = newest
}

// powerChanges is a machine's started and stopped for each power change after keys[key]
// (#9032). With no key kept, a new machine raises all of them; one seen before (the first
// look with nothing kept, or a row from an older control plane before) starts from now.
// A machine being deleted raises none: its deleted covers them (#9033).
func powerChanges(n *machineSeen, keys map[string]int64, key string, isNew bool) []lifecycleChange {
	last, known := keys[key]
	rememberPower(n, keys, key)
	terminated := machineTerminated(n.state)
	if !known && !isNew || terminated {
		return nil
	}
	var out []lifecycleChange
	for _, c := range n.power {
		if !machinestate.PowerAfterLook(last, c.Key, known, isNew, terminated) {
			continue
		}
		name, sentence := machineStarted, "The machine "+n.name+" started."
		if c.Type == "stopped" {
			name, sentence = machineStopped, "The machine "+n.name+" stopped."
		}
		by := "provider"
		if name == machineStopped && deref(c.By) == "person" {
			by = "person"
		}
		out = append(out, lifecycleChange{name: name, machine: n.name, change: machinePowerKey(c.Key),
			sentence: sentence, details: map[string]string{"by": by, "host": n.host}})
	}
	return out
}

// windowChanges is a start or a stop between two looks at a row from an older control plane,
// which has no power changes: keyed by the window it was seen in.
func windowChanges(w, n *machineSeen, at time.Time, with func(map[string]string) map[string]string) []lifecycleChange {
	switch machinestate.WindowChange(machinePower(w.state), machinePower(n.state)) {
	case 1:
		return []lifecycleChange{{name: machineStarted, machine: n.name, change: machineWindowKey(at),
			sentence: "The machine " + n.name + " started.", details: with(map[string]string{"host": n.host})}}
	case -1:
		return []lifecycleChange{{name: machineStopped, machine: n.name, change: machineWindowKey(at),
			sentence: "The machine " + n.name + " stopped.", details: with(map[string]string{"host": n.host})}}
	}
	return nil
}

// setupChanges is a set-up's newly failed and newly stuck steps, and its ready when it just got
// there. A stuck step is raised once for each stall: its key says which (setupStall).
func setupChanges(was *machineSeen, n *machineSeen, at time.Time) []lifecycleChange {
	s := n.setup
	if s == nil {
		return nil
	}
	var wasSetup *wire.MachineSetup
	var wasAt time.Time
	if was != nil {
		wasSetup, wasAt = was.setup, was.seenAt
	}
	var out []lifecycleChange
	started := s.StartedAt.Time().UTC().Format(time.RFC3339)
	for i := range s.Steps {
		step := &s.Steps[i]
		if stall := setupStall(s, i, at); stall != nil {
			prior := (*setupStuckLook)(nil)
			if wasSetup != nil {
				if j := setupStepIndex(wasSetup, step.ID); j >= 0 {
					prior = setupStall(wasSetup, j, wasAt)
				}
			}
			if machinestate.SetupStuck(true, prior != nil && prior.key == stall.key) {
				out = append(out, stuckChange(n, step, stall, started))
			}
		}
		if step.State != wire.MachineSetupStateFailed {
			continue
		}
		stepAt := started
		if step.StartedAt != nil {
			stepAt = step.StartedAt.Time().UTC().Format(time.RFC3339)
		}
		prior := setupStep(wasSetup, step.ID)
		if !machinestate.SetupFailed(true, prior != nil && prior.State == wire.MachineSetupStateFailed, prior != nil && sameDate(prior.StartedAt, step.StartedAt)) {
			continue
		}
		errText := deref(step.Error)
		if len(errText) > machineErrorMost {
			errText = "…" + errText[len(errText)-machineErrorMost:]
		}
		out = append(out, lifecycleChange{name: machineSetupFailed, machine: n.name, change: string(step.ID) + "/" + stepAt,
			sentence: "The set-up of " + n.name + " failed at its " + string(step.ID) + " step.",
			details: map[string]string{"host": n.host, "step": string(step.ID), "error": errText,
				"started_at": stepAt}})
	}
	if machinestate.SetupReady(s.ReadyAt != nil, wasSetup != nil && wasSetup.ReadyAt != nil) {
		seconds := s.ReadyAt.Time().Sub(s.StartedAt.Time()).Seconds()
		out = append(out, lifecycleChange{name: machineReady, machine: n.name, change: started,
			sentence: fmt.Sprintf("The machine %s is ready: its set-up took %s.", n.name, (time.Duration(seconds) * time.Second).String()),
			details:  map[string]string{"host": n.host, "seconds": strconv.FormatInt(int64(seconds), 10)}})
	}
	return out
}

// Why a set-up step is stuck (#9034, #9026): the reason detail of machine.stuck.
const (
	stuckSilent   = "silent"    // a running step said nothing for 30 minutes (the control plane's stuckSince)
	stuckSlower   = "slower"    // a running step is past 3 times its median (the control plane's slower)
	stuckNeedsYou = "needs-you" // a step waits for the person for setupStallPatience
	stuckWaiting  = "waiting"   // a step did not start setupStallPatience after the steps before it were done
)

// setupStallPatience is how long a step may wait for the person, or wait to start after the
// steps before it are done, before it is stuck (#9026).
const setupStallPatience = 30 * time.Minute

// setupStuckLook is why one step of a set-up is stuck at a look, and since when. key is the
// event's change key: one stall gives one event.
type setupStuckLook struct {
	reason, since, key string
}

// setupStall is why step i of s is stuck at now, or nil. A set-up that is ready has no stuck
// step. A silent step keeps the key of #9034 (step/since); the others are step/since/state, so a
// new attempt or a new state is a new event.
func setupStall(s *wire.MachineSetup, i int, now time.Time) *setupStuckLook {
	if s == nil || i < 0 || i >= len(s.Steps) || s.ReadyAt != nil {
		return nil
	}
	step := &s.Steps[i]
	stamp := func(d *wire.Date) string { return d.Time().UTC().Format(time.RFC3339) }
	look := func(reason string, since *wire.Date) *setupStuckLook {
		at := stamp(since)
		return &setupStuckLook{reason: reason, since: at, key: string(step.ID) + "/" + at + "/" + string(step.State)}
	}
	switch {
	case step.StuckSince != nil:
		at := stamp(step.StuckSince)
		return &setupStuckLook{reason: stuckSilent, since: at, key: string(step.ID) + "/" + at}
	case step.State == wire.MachineSetupStateRunning && step.StartedAt != nil && step.Slower != nil && *step.Slower:
		return look(stuckSlower, step.StartedAt)
	case step.State == wire.MachineSetupStateNeedsYou && step.StartedAt != nil &&
		now.Sub(step.StartedAt.Time()) > setupStallPatience:
		return look(stuckNeedsYou, step.StartedAt)
	case step.State == wire.MachineSetupStateWaiting && step.NextAttemptAt == nil && (step.RetryQueued == nil || !*step.RetryQueued):
		if before := stepsBeforeDone(s, i); before != nil && now.Sub(before.Time()) > setupStallPatience {
			return look(stuckWaiting, before)
		}
	}
	return nil
}

// stepsBeforeDone is when the last of the steps before step i ended, when every one of them is
// done; nil while one is not, or when i is the first step.
func stepsBeforeDone(s *wire.MachineSetup, i int) *wire.Date {
	var last *wire.Date
	for j := range i {
		p := &s.Steps[j]
		if p.State != wire.MachineSetupStateDone || p.EndedAt == nil {
			return nil
		}
		if last == nil || p.EndedAt.Time().After(last.Time()) {
			last = p.EndedAt
		}
	}
	return last
}

// stuckChange is the machine.stuck event of step, stuck for stall.
func stuckChange(n *machineSeen, step *wire.MachineSetupStep, stall *setupStuckLook, started string) lifecycleChange {
	at := started
	if step.StartedAt != nil {
		at = step.StartedAt.Time().UTC().Format(time.RFC3339)
	}
	id := string(step.ID)
	var sentence string
	switch stall.reason {
	case stuckSlower:
		sentence = "The set-up of " + n.name + " is slower than usual at its " + id + " step: it has run since " + stall.since + "."
	case stuckNeedsYou:
		sentence = "The set-up of " + n.name + " has waited for you at its " + id + " step since " + stall.since + "."
		if d := deref(step.Detail); d != "" {
			sentence += " " + d
		}
	case stuckWaiting:
		sentence = "The set-up of " + n.name + " did not start its " + id + " step: the steps before it were done at " + stall.since + "."
	default:
		sentence = "The set-up of " + n.name + " is stuck at its " + id + " step: it said nothing since " + stall.since + "."
	}
	return lifecycleChange{name: machineStuck, machine: n.name, change: stall.key, sentence: sentence,
		details: map[string]string{"host": n.host, "step": id, "state": string(step.State), "reason": stall.reason,
			"since": stall.since, "started_at": at, "detail": deref(step.Detail)}}
}

func setupStepIndex(s *wire.MachineSetup, id wire.MachineSetupStepID) int {
	for i := range s.Steps {
		if s.Steps[i].ID == id {
			return i
		}
	}
	return -1
}

func setupStep(s *wire.MachineSetup, id wire.MachineSetupStepID) *wire.MachineSetupStep {
	if s == nil {
		return nil
	}
	for i := range s.Steps {
		if s.Steps[i].ID == id {
			return &s.Steps[i]
		}
	}
	return nil
}

func sameDate(a, b *wire.Date) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// machineWatch is the lifecycle watcher's last list and last power keys.
type machineWatch struct {
	last map[string]machineSeen
	keys map[string]int64
	held bool
}

// machineLeaseNote keeps the fields a new holder needs to report a deletion.
// Set-up records and power histories stay out of the lease.
type machineLeaseNote struct {
	Keys map[string]int64           `json:"keys"`
	Rows map[string]machineLeaseRow `json:"rows"`
}

type machineLeaseRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	State    string `json:"state"`
	Host     string `json:"host,omitempty"`
}

// keep returns the last look. If the rows do not fit, keep the power keys alone.
func (w *machineWatch) keep() string {
	rows := make(map[string]machineLeaseRow, len(w.last))
	for key := range w.last {
		m := w.last[key]
		rows[key] = machineLeaseRow{ID: m.id, Name: m.name, Provider: m.provider, State: m.state, Host: m.host}
	}
	data, _ := json.Marshal(machineLeaseNote{Keys: w.keys, Rows: rows})
	if len(data) <= machineKeptMost {
		return string(data)
	}
	data, _ = json.Marshal(w.keys)
	if len(data) <= machineKeptMost {
		return string(data)
	}
	return "{}"
}

func (w *machineWatch) restore(kept string) {
	w.keys = map[string]int64{}
	if kept == "" {
		return
	}
	var note machineLeaseNote
	if json.Unmarshal([]byte(kept), &note) == nil && note.Rows != nil {
		maps.Copy(w.keys, note.Keys)
		w.last = make(map[string]machineSeen, len(note.Rows))
		for key, m := range note.Rows {
			w.last[key] = machineSeen{id: m.ID, name: m.Name, provider: m.Provider, state: m.State, host: m.Host, restored: true}
		}
		return
	}
	// Older watchers kept a map of power keys.
	var keys map[string]int64
	if json.Unmarshal([]byte(kept), &keys) == nil {
		maps.Copy(w.keys, keys)
	}
}

// forget is the watcher's memory when it does not hold the lease: the holder's goes on.
func (w *machineWatch) forget() { w.last, w.keys, w.held = nil, nil, false }

// watchMachines starts the lifecycle watcher: a look every machineEventsEvery.
func (d *Daemon) watchMachines() {
	d.goLoop("machine events", func(ctx context.Context) {
		var w machineWatch
		defer d.letGoMachineLease(&w)
		t := time.NewTicker(machineEventsEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.lookAtMachines(ctx, &w)
			}
		}
	})
}

// lookAtMachines is one look: with the watch, the list now against the last look's.
// Without machines/watch no machine watches, for each would wake its own waits for the
// same change; the callers' events still come. A look that loses the watch forgets what it
// saw. The next holder reads the last look from the watch.
func (d *Daemon) lookAtMachines(ctx context.Context, w *machineWatch) {
	if !d.watchOn() {
		w.forget()
		return
	}
	got := d.askWatch(ctx, wire.MachineWatch{})
	if got == nil {
		return
	}
	if !got.Mine {
		w.forget()
		return
	}
	kept := got.Kept
	w.held = true
	if w.keys == nil {
		w.restore(deref(kept))
	}
	out, err := d.askWorkspacesPatient("", machinesForAgent, map[string]any{}, cardCheckPatience)
	if err != nil {
		return
	}
	var listed wire.AgentMachines
	if err := json.Unmarshal(out, &listed); err != nil {
		log.Printf("machine events: %v", err)
		return
	}
	seen := machineInventory(listed, w.last)
	for _, c := range lifecycleChanges(w.last, seen, w.keys, nowFunc()) {
		d.raiseMachineChange(c)
	}
	w.last = seen
	// Save the look before the watch can pass to another watcher. Only write a
	// changed note. If the write fails, the next look can try again.
	if note := w.keep(); note != deref(kept) {
		d.askWatch(ctx, wire.MachineWatch{Keep: &note})
	}
}

// letGoMachineLease gives the watch back as the daemon stops, so another machine
// takes it at its next look rather than in 5 minutes.
func (d *Daemon) letGoMachineLease(w *machineWatch) {
	if !w.held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reportPatience)
	defer cancel()
	release := true
	d.askWatch(ctx, wire.MachineWatch{Release: &release})
}

func (d *Daemon) watchOn() bool {
	return d.askControl.Load() != nil && d.controlHas(wire.CapMachinesWatch1)
}

// askWatch is one machines/watch (#10451); nil when it could not be asked.
func (d *Daemon) askWatch(ctx context.Context, p wire.MachineWatch) *wire.MachineWatching {
	ask := d.askControl.Load()
	if ask == nil {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	raw, err := (*ask)(c, wire.CallMachinesWatch.Name, p)
	if err != nil {
		log.Printf("machines/watch: %v", err)
		return nil
	}
	var got wire.MachineWatching
	if json.Unmarshal(raw, &got) != nil {
		return nil
	}
	return &got
}
