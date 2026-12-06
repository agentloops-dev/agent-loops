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

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine lifecycle events (#8710): a machine of the person's made, ready, failed in its
// set-up, started, stopped, deleted, or asking to join. The control plane raises no event
// (each is raised by a machine and sealed), so two sources raise them:
//
//   - the daemon that made the call (make_machine, start_machine, stop_machine,
//     delete_machine) raises its event at once, with by = agent;
//   - the lifecycle watcher, on the one machine of the person's that holds its producer
//     lease (#4731), compares the machine list each time it looks, and raises what changed
//     somewhere else (the window, the web page, a pool, the provider) with by = provider,
//     and every set-up's ready and failed steps.
//
// Both give the same event id (the machine, the type and a key from the change), so the bus
// keeps one copy. A machine that asks to join its person's lock raises join_requested itself.
const (
	machineCreated       = "machine.created"
	machineReady         = "machine.ready"
	machineSetupFailed   = "machine.setup_failed"
	machineStarted       = "machine.started"
	machineStopped       = "machine.stopped"
	machineDeleted       = "machine.deleted"
	machineJoinRequested = "machine.join_requested"
)

// machineLifecycle is every lifecycle event's name.
var machineLifecycle = []string{machineCreated, machineReady, machineSetupFailed, machineStarted,
	machineStopped, machineDeleted, machineJoinRequested}

func isMachineLifecycle(name string) bool { return slices.Contains(machineLifecycle, name) }

// machineEventsEvery is how often the lifecycle watcher looks: the servers' poll pace.
var machineEventsEvery = mcpPollDefault

// machineWindow is the key of a start or a stop: the provider gives no time for the change,
// so the caller keys it by the 5-minute window it asked in, and the watcher by the one it saw
// it in. When both fall in the same window the bus keeps one copy; across a window's edge it
// may keep two, which the bus's best effort allows ("rarely twice").
const machineWindow = 5 * time.Minute

// machineAlreadyRaised is how far back the watcher looks in this machine's own log for a
// start or a stop its caller raised, so that this machine's waits do not wake twice.
const machineAlreadyRaised = 10 * time.Minute

// machineErrorMost is how much of a failed step's error goes in the event: its tail, as a
// log's.
const machineErrorMost = 1000

// machineLeasePoll is the lifecycle watcher's producer lease: one per person.
const machineLeasePoll = "machines-lifecycle"

// machineWindowKey is the change key of a start or a stop seen at t.
func machineWindowKey(t time.Time) string {
	return t.UTC().Truncate(machineWindow).Format(time.RFC3339)
}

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
// its own watcher), or, for a start or a stop, the same of the same machine lately.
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
	since := nowFunc().Add(-machineAlreadyRaised)
	window := c.name == machineStarted || c.name == machineStopped
	d.eventMu.Lock()
	defer d.eventMu.Unlock()
	for i := len(d.eventList) - 1; i >= 0; i-- {
		e := d.eventList[i]
		if e.ID != nil && *e.ID == id {
			return true
		}
		if window && e.Name == c.name && refTopic(e.Details["machine"]) == refTopic(c.machine) && !e.At.Time().Before(since) {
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

// raiseMade is machine.created for make_machine: the machine made, at provider, with the
// options it asked for.
func (d *Daemon) raiseMade(agent wire.UUID, made wire.MachineInfo, provider string, options map[string]json.RawMessage) {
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
func (d *Daemon) raiseJoinRequested(r wire.LockJoinRequest) {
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
}

// machinesSeen is a list's machines, by provider and the provider's id for them.
func machinesSeen(listed wire.AgentMachines) map[string]machineSeen {
	out := map[string]machineSeen{}
	for _, p := range listed.Providers {
		for _, w := range p.Workspaces {
			out[string(p.ID)+"/"+w.ID] = machineSeen{id: w.ID, name: w.Name, provider: p.Name, state: w.State,
				host: deref(w.Host), addresses: w.Addresses, setup: w.Setup}
		}
	}
	return out
}

// machinePower is whether a provider's state is up (1), down (-1) or neither (0): making,
// failed, or a word the watcher does not know.
func machinePower(state string) int {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running", "starting", "available", "online", "active", "ready":
		return 1
	case "stopped", "stopping", "suspended", "shutdown", "off", "terminated", "hibernated", "deallocated", "shutoff":
		return -1
	}
	return 0
}

// machineChanges is what changed between two looks, each a provider's change unless the
// caller raised it already. Nothing was there before the first look.
func lifecycleChanges(was, seen map[string]machineSeen, at time.Time) []lifecycleChange {
	var out []lifecycleChange
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{"by": "provider"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, key := range slices.Sorted(maps.Keys(seen)) {
		n := seen[key]
		w, before := was[key]
		switch {
		// A make that failed never made a machine: its row is no machine.
		case !before && n.state != "failed":
			out = append(out, lifecycleChange{name: machineCreated, machine: n.name, change: n.id,
				sentence: n.provider + " made the machine " + n.name + ".",
				details:  with(map[string]string{"id": n.id, "provider": n.provider, "addresses": strings.Join(n.addresses, ", ")})})
		case before && machinePower(w.state) == -1 && machinePower(n.state) == 1:
			out = append(out, lifecycleChange{name: machineStarted, machine: n.name, change: machineWindowKey(at),
				sentence: "The machine " + n.name + " started.", details: with(map[string]string{"host": n.host})})
		case before && machinePower(w.state) == 1 && machinePower(n.state) == -1:
			out = append(out, lifecycleChange{name: machineStopped, machine: n.name, change: machineWindowKey(at),
				sentence: "The machine " + n.name + " stopped.", details: with(map[string]string{"host": n.host})})
		}
		out = append(out, setupChanges(w.setup, n)...)
	}
	for _, key := range slices.Sorted(maps.Keys(was)) {
		w := was[key]
		if _, still := seen[key]; still || w.state == "failed" {
			continue
		}
		out = append(out, lifecycleChange{name: machineDeleted, machine: w.name, change: w.id,
			sentence: "The machine " + w.name + " was deleted at " + w.provider + ".",
			details:  with(map[string]string{"id": w.id, "host": w.host})})
	}
	return out
}

// setupChanges is a set-up's newly failed steps, and its ready when it just got there.
func setupChanges(was *wire.MachineSetup, n machineSeen) []lifecycleChange {
	s := n.setup
	if s == nil {
		return nil
	}
	var out []lifecycleChange
	started := s.StartedAt.Time().UTC().Format(time.RFC3339)
	for _, step := range s.Steps {
		if step.State != wire.MachineSetupStateFailed {
			continue
		}
		at := started
		if step.StartedAt != nil {
			at = step.StartedAt.Time().UTC().Format(time.RFC3339)
		}
		if prior := setupStep(was, step.ID); prior != nil && prior.State == wire.MachineSetupStateFailed && sameDate(prior.StartedAt, step.StartedAt) {
			continue
		}
		errText := deref(step.Error)
		if len(errText) > machineErrorMost {
			errText = "…" + errText[len(errText)-machineErrorMost:]
		}
		out = append(out, lifecycleChange{name: machineSetupFailed, machine: n.name, change: string(step.ID) + "/" + at,
			sentence: "The set-up of " + n.name + " failed at its " + string(step.ID) + " step.",
			details: map[string]string{"host": n.host, "step": string(step.ID), "error": errText,
				"started_at": at}})
	}
	if s.ReadyAt != nil && (was == nil || was.ReadyAt == nil) {
		seconds := s.ReadyAt.Time().Sub(s.StartedAt.Time()).Seconds()
		out = append(out, lifecycleChange{name: machineReady, machine: n.name, change: started,
			sentence: fmt.Sprintf("The machine %s is ready: its set-up took %s.", n.name, (time.Duration(seconds) * time.Second).String()),
			details:  map[string]string{"host": n.host, "seconds": strconv.FormatInt(int64(seconds), 10)}})
	}
	return out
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

// machineWatch is the lifecycle watcher's memory: the last look, while it holds the lease.
type machineWatch struct {
	last map[string]machineSeen
	held bool
}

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

// lookAtMachines is one look: with the lease, the list now against the last look's.
// Without producer leases no machine watches, for each would wake its own waits for the
// same change; the callers' events still come. A look that loses the lease forgets what it
// saw, so a machine that takes it over starts from what is there then.
func (d *Daemon) lookAtMachines(ctx context.Context, w *machineWatch) {
	if !d.leasesOn() {
		w.last, w.held = nil, false
		return
	}
	leased := d.askLease(ctx, []string{machineLeasePoll}, nil)
	if leased == nil {
		return
	}
	mine := false
	for _, l := range leased.Leases {
		if l.Poll == machineLeasePoll && l.Mine {
			mine = true
		}
	}
	if !mine {
		w.last, w.held = nil, false
		return
	}
	w.held = true
	out, err := d.askWorkspacesPatient("", machinesForAgent, wire.AgentMachinesRequest{WithoutOptions: new(true)}, cardCheckPatience)
	if err != nil {
		return
	}
	var listed wire.AgentMachines
	if err := json.Unmarshal(out, &listed); err != nil {
		log.Printf("machine events: %v", err)
		return
	}
	seen := machinesSeen(listed)
	if w.last != nil {
		for _, c := range lifecycleChanges(w.last, seen, nowFunc()) {
			d.raiseMachineChange(c)
		}
	}
	w.last = seen
}

// letGoMachineLease gives the watcher's lease back as the daemon stops, so another machine
// takes it at its next look rather than in 5 minutes.
func (d *Daemon) letGoMachineLease(w *machineWatch) {
	if !w.held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reportPatience)
	defer cancel()
	d.askLease(ctx, nil, []string{machineLeasePoll})
}
