package agentsd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func lifecycleNames(cs []lifecycleChange) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.name+" "+c.machine+" "+c.change)
	}
	return out
}

func sameLifecycle(t *testing.T, got []lifecycleChange, want ...string) {
	t.Helper()
	names := lifecycleNames(got)
	if len(names) != len(want) {
		t.Fatalf("changes %q, want %q", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("changes %q, want %q", names, want)
		}
	}
}

func TestLifecycleChangesMadeStartedStoppedDeleted(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 6, 10, 7, 30, 0, time.UTC)
	window := "2026-12-06T10:05:00Z"
	was := map[string]machineSeen{
		"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", host: "box-1"},
		"p/2": {id: "2", name: "box-2", provider: "DO", state: "stopped"},
		"p/3": {id: "3", name: "box-3", provider: "DO", state: "running"},
		"p/4": {id: "4", name: "bad", provider: "DO", state: "failed"},
	}
	seen := map[string]machineSeen{
		"p/1": {id: "1", name: "box-1", provider: "DO", state: "stopped", host: "box-1"},
		"p/2": {id: "2", name: "box-2", provider: "DO", state: "starting"},
		"p/5": {id: "5", name: "box-5", provider: "DO", state: "running", addresses: []string{"203.0.113.5"}},
		"p/6": {id: "6", name: "worse", provider: "DO", state: "failed"},
	}
	got := lifecycleChanges(was, seen, at)
	sameLifecycle(t, got,
		"machine.stopped box-1 "+window,
		"machine.started box-2 "+window,
		"machine.created box-5 5",
		"machine.deleted box-3 3")
	if got[2].details["by"] != "provider" || got[2].details["addresses"] != "203.0.113.5" || got[2].details["provider"] != "DO" {
		t.Fatalf("created details %v", got[2].details)
	}
	// The same list again is no change.
	if again := lifecycleChanges(seen, seen, at); len(again) != 0 {
		t.Fatalf("no change gave %q", lifecycleNames(again))
	}
}

func TestLifecycleChangesSetUp(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	date := func(d time.Duration) *wire.Date { v := wire.DateOf(start.Add(d)); return &v }
	running := &wire.MachineSetup{StartedAt: wire.DateOf(start), Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone},
		{ID: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateRunning, StartedAt: date(time.Minute)},
	}}
	failed := &wire.MachineSetup{StartedAt: wire.DateOf(start), Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone},
		{ID: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateFailed, StartedAt: date(time.Minute),
			Error: new("curl: (6) Could not resolve host")},
	}}
	ready := &wire.MachineSetup{StartedAt: wire.DateOf(start), ReadyAt: date(4 * time.Minute), Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone},
		{ID: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateDone, StartedAt: date(2 * time.Minute)},
	}}
	at := start.Add(5 * time.Minute)
	look := func(s *wire.MachineSetup) map[string]machineSeen {
		return map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", setup: s}}
	}

	got := lifecycleChanges(look(running), look(failed), at)
	sameLifecycle(t, got, "machine.setup_failed box-1 install/2026-12-06T10:01:00Z")
	if got[0].details["error"] != "curl: (6) Could not resolve host" || got[0].details["step"] != "install" {
		t.Fatalf("failed details %v", got[0].details)
	}
	// Still failed at the next look: nothing new.
	if again := lifecycleChanges(look(failed), look(failed), at); len(again) != 0 {
		t.Fatalf("a failure seen again gave %q", lifecycleNames(again))
	}
	// Tried again and done.
	got = lifecycleChanges(look(failed), look(ready), at)
	sameLifecycle(t, got, "machine.ready box-1 2026-12-06T10:00:00Z")
	if got[0].details["seconds"] != "240" {
		t.Fatalf("ready details %v", got[0].details)
	}
	// A machine made between two looks that failed at once has both.
	got = lifecycleChanges(map[string]machineSeen{}, look(failed), at)
	sameLifecycle(t, got, "machine.created box-1 1", "machine.setup_failed box-1 install/2026-12-06T10:01:00Z")
}

func TestMachinePower(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]int{"running": 1, "Starting": 1, "stopped": -1, "stopping": -1, "failed": 0, "": 0} {
		if got := machinePower(state); got != want {
			t.Errorf("machinePower(%q) = %d, want %d", state, got, want)
		}
	}
}

func TestLifecycleEventIDIsTheSameFromCallerAndWatcher(t *testing.T) {
	t.Parallel()
	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)

	d.raiseMachineByAgent("", machineCreated, "Box-7", "ws-7", "An agent made Box-7.", map[string]string{"id": "ws-7"})
	events := d.eventsNamed(machineCreated)
	if len(events) != 1 {
		t.Fatalf("created events: %d", len(events))
	}
	e := events[0]
	if e.ID == nil || *e.ID != "agents:machine:#box-7@machine.created/ws-7" || *e.ID != machineEventID(machineCreated, "Box-7", "ws-7") {
		t.Fatalf("id %v", e.ID)
	}
	if e.Subject == nil || e.Subject.String() != "agents:machine:#box-7" || e.Topic == nil || *e.Topic != "box-7" {
		t.Fatalf("subject %v topic %v", e.Subject, e.Topic)
	}
	if e.Details["by"] != "agent" || e.Details["machine"] != "Box-7" || e.Details["change"] != "ws-7" {
		t.Fatalf("details %v", e.Details)
	}

	// The watcher, on the same machine, sees the same make: one event only.
	d.raiseMachineChange(lifecycleChange{name: machineCreated, machine: "Box-7", change: "ws-7",
		details: map[string]string{"by": "provider"}})
	if n := len(d.eventsNamed(machineCreated)); n != 1 {
		t.Fatalf("created events after the watcher: %d", n)
	}

	// A stop the caller raised, then the watcher saw in another window: still one here.
	d.raiseMachineByAgent("", machineStopped, "Box-7", "2026-12-06T10:00:00Z", "stopped", nil)
	d.raiseMachineChange(lifecycleChange{name: machineStopped, machine: "box-7", change: "2026-12-06T10:05:00Z",
		details: map[string]string{"by": "provider"}})
	if n := len(d.eventsNamed(machineStopped)); n != 1 {
		t.Fatalf("stopped events: %d", n)
	}
}

func TestJoinRequestedOncePerRequest(t *testing.T) {
	t.Parallel()
	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)
	r := wire.LockJoinRequest{Request: "req-1", Name: "linux-box", Kind: wire.ClientKindUnknown}
	d.raiseJoinRequested(r)
	d.raiseJoinRequested(r)
	events := d.eventsNamed(machineJoinRequested)
	if len(events) != 1 || events[0].Details["who"] != "linux-box" || *events[0].ID != "agents:machine:#linux-box@machine.join_requested/req-1" {
		t.Fatalf("join events %+v", events)
	}
}

// eventsNamed is this machine's log's events called name.
func (d *Daemon) eventsNamed(name string) []wire.Event {
	d.eventMu.Lock()
	defer d.eventMu.Unlock()
	var out []wire.Event
	for _, e := range d.eventList {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

// A trigger or a wait can narrow a start, a stop, a make or a delete by who made it (#8712):
// the Recover a stopped machine workflow runs on machine.stopped with by: provider only.
func TestMachineStoppedFiltersByWhoStoppedIt(t *testing.T) {
	t.Parallel()
	for _, name := range []string{machineCreated, machineStarted, machineStopped, machineDeleted} {
		if p := patternSchemaProblem(map[string][]string{"by": {"provider"}, "machine": {"box-1"}}, name); p != "" {
			t.Fatalf("%s refused by: provider: %s", name, p)
		}
		if p := patternSchemaProblem(map[string][]string{"by": {"person"}}, name); p == "" {
			t.Fatalf("%s took by: person", name)
		}
	}
	if p := patternSchemaProblem(map[string][]string{"by": {"provider"}}, machineReady); p == "" {
		t.Fatal("machine.ready took by, which it does not carry")
	}
	pattern := waitPattern{name: machineStopped, filters: map[string][]string{"by": {"provider"}}}
	stopped := func(by string) wire.Event {
		return wire.Event{Name: machineStopped, Details: map[string]string{"machine": "box-1", "by": by}}
	}
	if !pattern.matches(stopped("provider")) {
		t.Fatal("by: provider did not hear the provider's stop")
	}
	if pattern.matches(stopped("agent")) {
		t.Fatal("by: provider heard an agent's stop")
	}
}

// The repo's Recover a stopped machine workflow reads with no problem, and runs on a provider's
// stop only (#8712).
func TestRecoverAStoppedMachineWorkflowReads(t *testing.T) {
	t.Parallel()
	folder, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(folder, ".agents", "workflows", "recover-stopped-machine.md"))
	if err != nil {
		t.Fatal(err)
	}
	wf := parseWorkflow(string(text), "recover-stopped-machine", folder)
	if wf.Problem != nil {
		t.Fatalf("problem: %+v", *wf.Problem)
	}
	triggers, _ := json.Marshal(wf.Triggers)
	if len(wf.Triggers) != 1 || !strings.Contains(string(triggers), `"machine.stopped"`) || !strings.Contains(string(triggers), `"provider"`) {
		t.Fatalf("triggers %s", triggers)
	}
}
