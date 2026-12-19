package agentsd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func lifecycleNames(cs []lifecycleChange) []string {
	out := make([]string, 0, len(cs))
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
	got := lifecycleChanges(was, seen, map[string]int64{}, at)
	sameLifecycle(t, got,
		"machine.stopped box-1 "+window,
		"machine.started box-2 "+window,
		"machine.created box-5 5",
		"machine.deleted box-3 3")
	if got[2].details["by"] != "provider" || got[2].details["addresses"] != "203.0.113.5" || got[2].details["provider"] != "DO" {
		t.Fatalf("created details %v", got[2].details)
	}
	// The same list again is no change.
	if again := lifecycleChanges(seen, seen, map[string]int64{}, at); len(again) != 0 {
		t.Fatalf("no change gave %q", lifecycleNames(again))
	}
}

func TestLifecycleChangesDigitalOceanMake(t *testing.T) {
	t.Parallel()
	// The recorded DigitalOcean create in #9557 appeared under these two IDs.
	const name = "lifecycle-8778-opencode"
	listed := wire.AgentMachines{Providers: []wire.AgentMachinesProvider{{
		ID: "p", Name: "DigitalOcean", InventoryConfirmed: new(true),
	}}}
	w := machineWatch{last: machineInventory(listed, nil), keys: map[string]int64{}}
	at := time.Date(2026, 12, 12, 0, 35, 36, 744_000_000, time.UTC)

	listed.Providers[0].Workspaces = []wire.AgentMachinesMachine{{
		ID: "making-" + name, Name: name, State: "starting",
	}}
	making := machineInventory(listed, w.last)
	sameLifecycle(t, lifecycleChanges(w.last, making, w.keys, at))

	// The next watcher can get the pending row from the previous holder's lease.
	w.last = making
	var next machineWatch
	next.restore(w.keep())
	at = time.Date(2026, 12, 12, 0, 36, 6, 147_000_000, time.UTC)
	listed.Providers[0].Workspaces = []wire.AgentMachinesMachine{{
		ID: "629042297", Name: name, State: "running",
	}}
	final := machineInventory(listed, next.last)
	sameLifecycle(t, lifecycleChanges(next.last, final, next.keys, at), "machine.created "+name+" 629042297")
	sameLifecycle(t, lifecycleChanges(final, final, next.keys, at))

	listed.Providers[0].Workspaces = nil
	sameLifecycle(t, lifecycleChanges(final, machineInventory(listed, final), next.keys, at),
		"machine.deleted "+name+" 629042297")
}

// A provider state of terminated is deleted, with the machine's id, and nothing follows
// it (#9033). The caller's deleted and the watcher's deleted are the same id.
func TestTerminatedRaisesDeletedAndNothingAfter(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 6, 10, 7, 30, 0, time.UTC)
	window := "2026-12-06T10:05:00Z"
	machine := func(state string) map[string]machineSeen {
		return map[string]machineSeen{
			"p/1": {id: "1", name: "box-1", provider: "DO", state: state, host: "box-1"},
		}
	}
	withSetup := machine("terminated")
	row := withSetup["p/1"]
	row.setup = &wire.MachineSetup{StartedAt: wire.DateOf(at), Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDInstall, State: wire.MachineSetupStateFailed, Error: new("gone")},
	}}
	withSetup["p/1"] = row

	keys := map[string]int64{}
	// running, then terminated: deleted, not stopped, and not the set-up that failed with it.
	got := lifecycleChanges(machine("running"), withSetup, keys, at)
	sameLifecycle(t, got, "machine.deleted box-1 1")
	if got[0].details["by"] != "provider" || got[0].details["id"] != "1" || got[0].details["host"] != "box-1" {
		t.Fatalf("deleted details %v", got[0].details)
	}
	// Still terminated: the same deleted, so the log keeps one.
	sameLifecycle(t, lifecycleChanges(machine("terminated"), machine("Terminated"), keys, at), "machine.deleted box-1 1")
	// A later state raises nothing. deleted is the last event.
	if later := lifecycleChanges(machine("terminated"), machine("stopped"), keys, at); len(later) != 0 {
		t.Fatalf("stopped after terminated gave %q", lifecycleNames(later))
	}
	if later := lifecycleChanges(machine("terminated"), machine("running"), keys, at); len(later) != 0 {
		t.Fatalf("started after terminated gave %q", lifecycleNames(later))
	}
	// It leaves the list: deleted again, the same id.
	sameLifecycle(t, lifecycleChanges(machine("terminated"), map[string]machineSeen{}, keys, at), "machine.deleted box-1 1")
	// Stopped, then terminated, is deleted. A real stop is still a stop.
	sameLifecycle(t, lifecycleChanges(machine("stopped"), machine("terminated"), keys, at), "machine.deleted box-1 1")
	sameLifecycle(t, lifecycleChanges(map[string]machineSeen{}, machine("terminated"), keys, at), "machine.deleted box-1 1")
	sameLifecycle(t, lifecycleChanges(machine("running"), machine("stopped"), keys, at), "machine.stopped box-1 "+window)

	// A power change while it is terminated is not a stop, and one after that is not raised.
	powered := machine("terminated")
	row = powered["p/1"]
	row.power = []wire.MachinePowerChange{{Key: 4, Type: "stopped"}, {Key: 5, Type: "started"}}
	powered["p/1"] = row
	keys = map[string]int64{"p/1": 3}
	sameLifecycle(t, lifecycleChanges(machine("running"), powered, keys, at), "machine.deleted box-1 1")
	if keys["p/1"] != 5 {
		t.Fatalf("power key %d, want 5", keys["p/1"])
	}
	again := machine("running")
	row = again["p/1"]
	row.power = []wire.MachinePowerChange{{Key: 4, Type: "stopped"}, {Key: 5, Type: "started"}, {Key: 6, Type: "stopped"}}
	again["p/1"] = row
	if later := lifecycleChanges(powered, again, keys, at); len(later) != 0 {
		t.Fatalf("a change after terminated gave %q", lifecycleNames(later))
	}
	if keys["p/1"] != 6 {
		t.Fatalf("power key %d, want 6", keys["p/1"])
	}
}

// The caller raises deleted, then the watcher sees terminated: one deleted, and no stopped.
func TestWatcherSeesTerminatedAfterTheCallerDeleted(t *testing.T) {
	t.Parallel()
	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)
	at := time.Date(2026, 12, 6, 10, 7, 30, 0, time.UTC)
	d.raiseMachineByAgent("", machineDeleted, "box-1", "1", "An agent deleted box-1.", map[string]string{"id": "1"})
	was := map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", host: "box-1"}}
	seen := map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "terminated", host: "box-1"}}
	for _, c := range lifecycleChanges(was, seen, map[string]int64{}, at) {
		d.raiseMachineChange(c)
	}
	if n := len(d.eventsNamed(machineStopped)); n != 0 {
		t.Fatalf("stopped events: %d", n)
	}
	events := d.eventsNamed(machineDeleted)
	if len(events) != 1 || events[0].ID == nil || *events[0].ID != machineEventID(machineDeleted, "box-1", "1") {
		t.Fatalf("deleted %+v", events)
	}
	for _, c := range lifecycleChanges(seen, map[string]machineSeen{}, map[string]int64{}, at) {
		d.raiseMachineChange(c)
	}
	if n := len(d.eventsNamed(machineDeleted)); n != 1 {
		t.Fatalf("deleted events after it left the list: %d", n)
	}
	if n := len(d.eventsNamed(machineStopped)); n != 0 {
		t.Fatalf("stopped events after it left the list: %d", n)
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

	got := lifecycleChanges(look(running), look(failed), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.setup_failed box-1 install/2026-12-06T10:01:00Z")
	if got[0].details["error"] != "curl: (6) Could not resolve host" || got[0].details["step"] != "install" {
		t.Fatalf("failed details %v", got[0].details)
	}
	// Still failed at the next look: nothing new.
	if again := lifecycleChanges(look(failed), look(failed), map[string]int64{}, at); len(again) != 0 {
		t.Fatalf("a failure seen again gave %q", lifecycleNames(again))
	}
	// Tried again and done.
	got = lifecycleChanges(look(failed), look(ready), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.ready box-1 2026-12-06T10:00:00Z")
	if got[0].details["seconds"] != "240" {
		t.Fatalf("ready details %v", got[0].details)
	}
	// A machine made between two looks that failed at once has both.
	got = lifecycleChanges(map[string]machineSeen{}, look(failed), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.created box-1 1", "machine.setup_failed box-1 install/2026-12-06T10:01:00Z")
}

func TestMachinePower(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]int{
		"running": 1, "Starting": 1, "stopped": -1, "stopping": -1, "failed": 0, "": 0, "terminated": 0, "Terminated": 0,
	} {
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

	// A stop the caller raised with its call's power change, then the watcher saw it in
	// another window: one here, keyed by the change (#9032).
	d.raisePowerByAgent("", machineStopped, "Box-7", 3, "stopped", nil)
	d.raiseMachineChange(lifecycleChange{name: machineStopped, machine: "box-7", change: machinePowerKey(3),
		details: map[string]string{"by": "provider"}})
	if n := len(d.eventsNamed(machineStopped)); n != 1 {
		t.Fatalf("stopped events: %d", n)
	}
	// A call that made no change (it joined a stop under way) raises nothing.
	d.raisePowerByAgent("", machineStopped, "Box-7", 0, "stopped", nil)
	if n := len(d.eventsNamed(machineStopped)); n != 1 {
		t.Fatalf("stopped events after a joined stop: %d", n)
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
	d.raiseJoinRequested(&r)
	d.raiseJoinRequested(&r)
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
	for i := range d.eventList {
		e := &d.eventList[i]
		if e.Name == name {
			out = append(out, *e)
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
		if p := patternSchemaProblem(map[string][]string{"by": {"person"}}, name); (p == "") != (name == machineStopped) {
			t.Fatalf("%s by: person schema result: %q", name, p)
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
	byPerson := "person"
	changes := powerChanges(&machineSeen{name: "box-1", power: []wire.MachinePowerChange{
		{Key: 1, Type: "stopped", By: &byPerson},
		{Key: 2, Type: "started"},
		{Key: 3, Type: "stopped"},
	}}, map[string]int64{}, "box", true)
	if len(changes) != 3 || changes[0].details["by"] != "person" ||
		pattern.matches(stopped(changes[0].details["by"])) ||
		!pattern.matches(stopped(changes[2].details["by"])) {
		t.Fatalf("recovery filter did not distinguish the stops: %+v", changes)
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

func startScratchCopilotWorkflow(t *testing.T, workflowID string, draft *wire.EventDraft, want []string) (*Daemon, *conn, wire.UUID, func()) {
	t.Helper()
	fakeRuntimes(t)
	type turn struct {
		args   []string
		prompt sdk.PromptRequest
	}
	turns := make(chan turn, 1)
	finish := make(chan struct{})
	testHooksOf(t).change(func(h *testHooks) {
		h.opts.attach = func(l acp.Launch) (acp.Attached, error) {
			return attachObservedFakeRuntime(&l, func(p sdk.PromptRequest) {
				turns <- turn{l.Args, p}
				<-finish
			})
		}
	})
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	finishTurn := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(finishTurn)
	dir := folder(t, c, 1)
	repoRoot := filepath.Join("..", "..", "..")
	workflow, err := os.ReadFile(filepath.Join(repoRoot, ".agents", "workflows", workflowID+".md"))
	must(t, err)
	skillPath := skillChangePath(workflowID)
	skill, err := os.ReadFile(filepath.Join(repoRoot, skillPath))
	must(t, err)
	scratchRoot, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { must(t, scratchRoot.Close()) })
	must(t, scratchRoot.MkdirAll(filepath.Dir(skillPath), 0o700))
	must(t, scratchRoot.WriteFile(skillPath, skill, 0o600))
	// Select Copilot as the recorded scratch run did. Keep the shipped trigger and mode.
	scratch := strings.Replace(string(workflow), "agent: new\n", "agent: new\nruntime: copilot\n", 1)
	must(t, scratchRoot.MkdirAll(workflowsRel, 0o700))
	must(t, scratchRoot.WriteFile(filepath.Join(workflowsRel, workflowID+".md"), []byte(scratch), 0o600))
	approveAll(t, c, store.FolderURL(dir))

	event := d.raise(*draft)
	select {
	case got := <-turns:
		var allowed []string
		for _, arg := range got.args {
			if rule, ok := strings.CutPrefix(arg, "--allow-tool="); ok {
				allowed = append(allowed, rule)
			}
		}
		if !slices.Equal(allowed, want) || slices.Contains(got.args, "--allow-all-paths") || slices.Contains(got.args, "--allow-all") {
			t.Fatalf("unexpected Copilot arguments: %q", got.args)
		}
		task, before := fakePromptWords(got.prompt.Prompt)
		if !strings.Contains(task, "scratch-box") || strings.Contains(strings.Join(before, "\n"), "MEMORY.md") {
			t.Fatal("the recovery turn needs the scratch event and must leave personal memory alone")
		}
	case <-afterLimit(t):
		got, err := d.oneWorkflow(dir, workflowID)
		t.Fatalf("the machine event did not start Copilot: problem %s, outcome %s, error %v",
			mustJSON(got.Workflow.Problem), mustJSON(got.LastOutcome), err)
	}
	var id wire.UUID
	waitFor(t, "the recovery run", func() bool {
		got := d.event(event.Position)
		if got == nil || len(got.Consequences) == 0 || got.Consequences[0].Fired == nil || got.Consequences[0].Fired.AgentID == nil {
			return false
		}
		id = *got.Consequences[0].Fired.AgentID
		return true
	})
	return d, c, id, finishTurn
}

func TestCopilotRecoveryOnProviderStop(t *testing.T) {
	t.Parallel()

	d, _, id, _ := startScratchCopilotWorkflow(t, recoveryWorkflow, &wire.EventDraft{Name: machineStopped, At: now(), Scope: macScope(),
		Sentence: "The provider stopped scratch-box.",
		Details:  map[string]string{"machine": "scratch-box", "by": "provider"}}, []string{
		"agents(list_machines)", "agents(list_sessions)", "agents(read_session)", "agents(start_machine)",
		"agents(wait_for_event)", "agents(message_session)", "agents(need_user_help)",
	})

	setRecoveryControl(d)
	m := appClient(t, d, id)
	m.post("initialize", map[string]any{}, 1)
	if out, failed := m.tool(2, "list_sessions", map[string]any{}); failed {
		t.Fatal(out)
	}
	if out, failed := m.tool(3, "list_machines", map[string]any{}); failed || !strings.Contains(out, "scratch-box: stopped") {
		t.Fatal(out)
	}
	if out, failed := m.tool(4, "start_machine", map[string]any{"host": "scratch-box"}); failed || !strings.HasPrefix(out, "Starting scratch-host.") {
		t.Fatal(out)
	}
	if out, failed := m.tool(5, "list_machines", map[string]any{}); failed || !strings.Contains(out, "scratch-box: running") {
		t.Fatal(out)
	}
	if out, failed := m.tool(6, "start_machine", map[string]any{"host": "other-host"}); !failed || out != "Outside scratch scope." {
		t.Fatal(out)
	}

	assertScratchCopilotProtections(t, d, id)
}

func assertScratchCopilotProtections(t *testing.T, d *Daemon, id wire.UUID) {
	t.Helper()
	file := wire.PermissionRequest{ToolCall: wire.ToolCall{Title: "Read personal MEMORY.md"},
		Options: []wire.PermissionOption{{OptionID: "allow", Kind: wire.PermissionOptionKindAllowOnce}}}
	if _, answered := d.live(id).permissionAnswerWithoutCard(&file); answered {
		t.Fatal("personal file permission was answered without a card")
	}
	a := d.Store.Agent(id)
	a.Levels = &wire.Levels{Permission: new(wire.PermissionLevelAsk)}
	if rules := machineWorkflowToolRules(a); len(rules) != 0 {
		t.Fatalf("Ask received recovery rules: %q", rules)
	}
	a.Levels.Permission = new(wire.PermissionLevelApproveForMe)
	a.StartedByWorkflow = nil
	if rules := machineWorkflowToolRules(a); len(rules) != 0 {
		t.Fatalf("a regular session received recovery rules: %q", rules)
	}
}

func TestCopilotRecoveryOnSetupFailure(t *testing.T) {
	for _, action := range []string{"answer", "dismiss"} {
		t.Run(action, func(t *testing.T) {
			checkCopilotRecoveryOnSetupFailure(t, action)
		})
	}
}

func checkCopilotRecoveryOnSetupFailure(t *testing.T, action string) {
	t.Helper()
	_, left := formHolds(t)
	left()

	const machine, host = "scratch-box", "scratch-host"
	started := now()
	setup := &wire.MachineSetup{StartedAt: started, Steps: []wire.MachineSetupStep{{
		ID: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateFailed,
		StartedAt: &started, Error: new("temporary failure"),
	}}}
	d, c, id, finishTurn := startScratchCopilotWorkflow(t, setupWorkflow, &wire.EventDraft{
		Name: machineSetupFailed, At: started, Scope: macScope(),
		Sentence: "Set-up failed on scratch-box.",
		Details:  map[string]string{"machine": machine, "host": host, "step": "user", "error": "temporary failure"},
	}, []string{
		"agents(list_machines)", "agents(list_sessions)", "agents(read_session)", "agents(retry_machine_setup)",
		"agents(wait_for_event)", "agents(need_user_help)",
	})

	var retries atomic.Int32
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, ok := params.(wire.MachineWorkspaceCall)
		if !ok {
			return json.RawMessage(`{}`), nil
		}
		switch call.Method {
		case machinesForAgent:
			current := *setup
			current.Steps = slices.Clone(setup.Steps)
			if retries.Load() > 0 {
				current.Steps[0].StartedAt = new(now())
				current.Steps[0].Error = new("temporary failure after retry")
			}
			return json.Marshal(wire.AgentMachines{Providers: []wire.AgentMachinesProvider{{
				ID: "scratch", Workspaces: []wire.AgentMachinesMachine{{Name: machine, Host: new(host), Setup: &current}},
			}}})
		case hostsRetrySetup:
			args := objectOf(call.Params)
			if argString(args, "host") == host && argString(args, "step") == "user" {
				retries.Add(1)
				return json.RawMessage(`{}`), nil
			}
		}
		return nil, &controllink.AskError{Code: wire.FailureNoSuchHost, Message: "Outside scratch scope."}
	})

	m := appClient(t, d, id)
	m.post("initialize", map[string]any{}, 1)
	if out, failed := m.tool(2, "list_sessions", map[string]any{}); failed {
		t.Fatal(out)
	}
	if out, failed := m.tool(3, "list_machines", map[string]any{}); failed || !strings.Contains(out, "set-up failed at user: temporary failure") {
		t.Fatal(out)
	}
	if out, failed := m.tool(4, "retry_machine_setup", map[string]any{"host": "other-host", "step": "user"}); !failed || out != "Outside scratch scope." {
		t.Fatal(out)
	}
	if out, failed := m.tool(5, "retry_machine_setup", map[string]any{"host": machine, "step": "user"}); failed {
		t.Fatal(out)
	}
	out, failed := m.tool(6, "wait_for_event", map[string]any{
		"events": []string{machineReady, machineSetupFailed}, "where": map[string]string{"machine": machine},
		"check_machine_setup": true, "until_minutes": 60,
	})
	if failed || !strings.Contains(out, machineSetupFailed) || !strings.Contains(out, "temporary failure after retry") {
		t.Fatal(out)
	}
	if out, failed := m.tool(7, "need_user_help", map[string]any{
		"blocker": "scratch-box user set-up failed again: temporary failure", "help_needed": "Check the setup script.",
	}); failed || out != formStillOpen {
		t.Fatal(out)
	}
	assertScratchCopilotProtections(t, d, id)
	checkArchivedSetupHelp(t, d, c, id, finishTurn, action)
	if got := retries.Load(); got != 1 {
		t.Fatalf("got %d scratch retries, want one", got)
	}
}

func checkArchivedSetupHelp(t *testing.T, d *Daemon, c *conn, id wire.UUID, finishTurn func(), action string) {
	t.Helper()
	requests := listedRequests(t, c, 10, "open")
	if len(requests) != 1 || requests[0].AskedBy == nil || *requests[0].AskedBy != id {
		t.Fatalf("expected one help request from the workflow: %+v", requests)
	}
	request := requests[0].ID
	// The fake runtime normally ends with a question. Use a completion report
	// to exercise the shipped workflow's when-done archive path.
	d.change(id, func(a *wire.Agent) {
		a.Report = &wire.WorkReport{Outcome: wire.WorkOutcomeDone, Message: "Asked for help with set-up.", At: now()}
	})
	l := d.live(id)
	l.mu.Lock()
	l.reported = true
	l.mu.Unlock()
	finishTurn()
	waitFor(t, "workflow archives", func() bool { return lastEvent(d, "agent.archived") != nil })
	if e := lastEvent(d, "workflow.completed"); e == nil || e.Details["agent"] != string(id) {
		t.Fatalf("workflow completion: %+v", e)
	}
	d.dropGoneAskers()
	requests = listedRequests(t, c, 11, "open")
	if len(requests) != 1 || requests[0].ID != request {
		t.Fatalf("the workflow's help request must stay open: %+v", requests)
	}
	var snapshot wire.CatchUpSnapshot
	mustUnmarshal(t, c.call(t, 12, "client/catchUp", nil), &snapshot)
	if len(snapshot.Elicitations) != 1 || snapshot.Elicitations[0].ID != request {
		t.Fatalf("the help card must be available to clients: %+v", snapshot.Elicitations)
	}
	if !slices.ContainsFunc(snapshot.Agents, func(a wire.Agent) bool {
		return a.ID == id && a.State == wire.AgentStateArchived
	}) {
		t.Fatal("a reconnecting client must be able to open the archived session's chat")
	}
	if action == "answer" {
		c.call(t, 13, "elicitations/answer", map[string]any{"requestID": request, "action": "accept",
			"content": map[string]string{"reply": "The set-up script needs a new path."}})
		if got := d.request(request); got.State != wire.RequestStateAnswered || got.Answer == nil ||
			!strings.Contains(*got.Answer, "The set-up script needs a new path.") {
			t.Fatalf("expected the saved answer: %+v", got)
		}
	} else {
		c.call(t, 13, "elicitations/answer", map[string]any{"requestID": request, "action": "cancel"})
		if got := d.request(request); got.State != wire.RequestStateAnswered {
			t.Fatalf("expected the dismissal to close the request: %+v", got)
		}
	}
	if open := listedRequests(t, c, 14, "open"); len(open) != 0 {
		t.Fatalf("help request still open: %+v", open)
	}
	if a := d.Store.Agent(id); a.State != wire.AgentStateArchived || len(a.QueuedPrompts) != 0 {
		t.Fatalf("the session should stay archived with an empty queue: %+v", a)
	}
}

func setRecoveryControl(d *Daemon) {
	// The control plane lists a stopped fixture and permits a start only for its host.
	var running atomic.Bool
	d.SetControlAsk(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		call, ok := params.(wire.MachineWorkspaceCall)
		if !ok {
			return json.RawMessage(`{}`), nil
		}
		switch call.Method {
		case machinesForAgent:
			state := "stopped"
			if running.Load() {
				state = "running"
			}
			return json.Marshal(wire.AgentMachines{Providers: []wire.AgentMachinesProvider{{
				ID: "scratch", Name: "Scratch provider", Workspaces: []wire.AgentMachinesMachine{{
					ID: "box", Name: "scratch-box", State: state, Host: new("scratch-host"),
				}},
			}}})
		case hostsStart:
			if argString(objectOf(call.Params), "host") == "scratch-host" {
				running.Store(true)
				return json.RawMessage(`{"state":"starting"}`), nil
			}
		}
		return nil, &controllink.AskError{Code: wire.FailureNotPermitted, Message: "Outside scratch scope."}
	})
}

// #9032 (tla/MachinePower.tla, MachinePowerFixed): the watcher raises one event for each of
// the control plane's power changes, keyed by the change, so a start or a stop gives exactly
// one machine.started or machine.stopped, also across a move of the lease.
func TestPowerChangesGiveOneEventEachAcrossLooksAndHolders(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 6, 10, 7, 30, 0, time.UTC)
	look := func(state string, power ...wire.MachinePowerChange) map[string]machineSeen {
		if power == nil {
			power = []wire.MachinePowerChange{}
		}
		return map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: state, power: power}}
	}
	started := func(k int64) wire.MachinePowerChange {
		return wire.MachinePowerChange{Key: k, Type: "started"}
	}
	stopped := func(k int64) wire.MachinePowerChange {
		return wire.MachinePowerChange{Key: k, Type: "stopped"}
	}

	// The first look with nothing kept starts from now.
	keys := map[string]int64{}
	sameLifecycle(t, lifecycleChanges(nil, look("running", started(1)), keys, at))
	// Two looks that both say running, with a stop and a start between them (BugBetweenLooks):
	// both are raised.
	was := look("running", started(1))
	now := look("running", started(1), stopped(2), started(3))
	sameLifecycle(t, lifecycleChanges(was, now, keys, at),
		"machine.stopped box-1 power-2", "machine.started box-1 power-3")
	// A stop the caller raised, a person's start, a person's stop in the same 10 minutes
	// (BugLately): each is its own change and its own event.
	was, now = now, look("stopped", started(1), stopped(2), started(3), stopped(4), started(5), stopped(6))
	sameLifecycle(t, lifecycleChanges(was, now, keys, at),
		"machine.stopped box-1 power-4", "machine.started box-1 power-5", "machine.stopped box-1 power-6")
	// A start that ends "failed" (BugFailedStart) is a start.
	was, now = now, look("failed", started(1), stopped(2), started(3), stopped(4), started(5), stopped(6), started(7))
	sameLifecycle(t, lifecycleChanges(was, now, keys, at), "machine.started box-1 power-7")
	// The same look again is no change.
	sameLifecycle(t, lifecycleChanges(now, now, keys, at))

	// The lease moves (BugHandover): the holder kept its keys with it; a person stops the
	// machine; the new holder's first look raises that stop, and not the ones before.
	var watcher machineWatch
	watcher.restore((&machineWatch{last: was, keys: keys}).keep())
	next := watcher.keys
	if next["p/1"] != 7 {
		t.Fatalf("restored power keys: %v", next)
	}
	now = look("stopped", started(1), stopped(2), started(3), stopped(4), started(5), stopped(6), started(7), stopped(8))
	sameLifecycle(t, lifecycleChanges(watcher.last, now, next, at), "machine.stopped box-1 power-8")

	// A new machine raises its changes since it was made.
	fresh := map[string]machineSeen{"p/1": now["p/1"], "p/2": {id: "2", name: "box-2", provider: "DO", state: "stopped",
		power: []wire.MachinePowerChange{stopped(9)}}}
	sameLifecycle(t, lifecycleChanges(now, fresh, next, at), "machine.created box-2 2", "machine.stopped box-2 power-9")
	// A machine being deleted raises deleted, not the stops and starts while it terminates (#9033).
	going := map[string]machineSeen{"p/1": now["p/1"], "p/2": {id: "2", name: "box-2", provider: "DO", state: "terminated",
		power: []wire.MachinePowerChange{stopped(9), started(10), stopped(11)}}}
	sameLifecycle(t, lifecycleChanges(fresh, going, next, at), "machine.deleted box-2 2")
	// A machine no longer listed goes from the keys.
	if lifecycleChanges(going, look("stopped", stopped(8)), next, at); len(next) != 1 {
		t.Fatalf("keys %v", next)
	}
}

func TestMachineWatcherWaitsForInventoryAfterControlPlaneRestart(t *testing.T) {
	first, _ := start(t, t.TempDir())
	second, _ := start(t, t.TempDir())

	var holder *Daemon
	var kept string
	listed := wire.AgentMachines{Providers: []wire.AgentMachinesProvider{{
		ID: "p", Name: "DigitalOcean", InventoryConfirmed: new(true),
		Workspaces: []wire.AgentMachinesMachine{
			{ID: "1", Name: "box-1", State: "running", Power: []wire.MachinePowerChange{{Key: 2, Type: "started"}}},
			{ID: "2", Name: "box-2", State: "failed"},
		},
	}}}
	for _, d := range []*Daemon{first, second} {
		d.SetControlCapabilities(func() []string { return []string{wire.CapEventsLeases1} })
		d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
			switch method {
			case wire.CallBusLease.Name:
				p := params.(wire.BusLease)
				if len(p.Release) != 0 && holder == d {
					holder = nil
				}
				if len(p.Polls) == 0 {
					return json.Marshal(wire.BusLeased{})
				}
				if holder == nil {
					holder = d
				}
				if note, ok := p.Keep[machineLeasePoll]; ok && holder == d {
					kept = note
				}
				return json.Marshal(wire.BusLeased{Leases: []wire.BusProducerLease{{
					Poll: machineLeasePoll, Mine: holder == d, Kept: &kept,
				}}})
			case "machine/machines":
				return json.Marshal(listed)
			default:
				return json.RawMessage(`{}`), nil
			}
		})
	}
	ctx := context.Background()
	var a, b machineWatch
	first.lookAtMachines(ctx, &a)
	stopped := listed.Providers[0].Workspaces
	stopped[0].State = "stopped"
	stopped[0].Power = append(stopped[0].Power, wire.MachinePowerChange{Key: 3, Type: "stopped"})
	first.letGoMachineLease(&a)

	// The control plane serves an empty list before it can reach the provider.
	listed.Providers[0].InventoryConfirmed = new(false)
	listed.Providers[0].Workspaces = nil
	second.lookAtMachines(ctx, &b)
	if len(second.eventsNamed(machineDeleted)) != 0 || b.last["p/1"].id != "1" || b.keys["p/1"] != 2 {
		t.Fatalf("unconfirmed inventory dropped the machine or its power history: %+v", b)
	}

	// The same droplet is still present and off once the provider answers.
	listed.Providers[0].InventoryConfirmed = new(true)
	listed.Providers[0].Workspaces = stopped
	second.lookAtMachines(ctx, &b)
	if len(second.eventsNamed(machineDeleted)) != 0 || len(second.eventsNamed(machineCreated)) != 0 ||
		len(second.eventsNamed(machineStopped)) != 1 || b.last["p/1"].state != "stopped" {
		t.Fatalf("watcher did not keep the same stopped machine: %+v", b)
	}

	listed.Providers[0].Workspaces = nil
	second.lookAtMachines(ctx, &b)
	second.lookAtMachines(ctx, &b)

	events := second.eventsNamed(machineDeleted)
	want := machineEventID(machineDeleted, "box-1", "1")
	if len(events) != 1 || deref(events[0].ID) != want {
		t.Fatalf("deletion events = %+v, want one with ID %s", events, want)
	}
}

func TestMachineWatcherRestoresLegacyPowerKeys(t *testing.T) {
	var w machineWatch
	w.restore(`{"p/1":2}`)
	if w.last != nil || w.keys["p/1"] != 2 {
		t.Fatalf("legacy note restored as rows %v and keys %v", w.last, w.keys)
	}
}

// The caller's event and the watcher's for one stop are one event on this machine: the caller
// raises the key its call made, and the watcher the same key (BugTwice).
func TestAStopByAnAgentAndTheWatchersLookGiveOneEvent(t *testing.T) {
	t.Parallel()
	d, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Shutdown)
	d.raisePowerByAgent("", machineStopped, "box-1", 2, "An agent stopped box-1.", nil)
	keys := map[string]int64{"p/1": 1}
	was := map[string]machineSeen{"p/1": {id: "1", name: "box-1", state: "running",
		power: []wire.MachinePowerChange{{Key: 1, Type: "started"}}}}
	seen := map[string]machineSeen{"p/1": {id: "1", name: "box-1", state: "stopped",
		power: []wire.MachinePowerChange{{Key: 1, Type: "started"}, {Key: 2, Type: "stopped"}}}}
	for _, c := range lifecycleChanges(was, seen, keys, time.Now().Add(10*time.Minute)) {
		d.raiseMachineChange(c)
	}
	if got := d.eventsNamed(machineStopped); len(got) != 1 || got[0].Details["by"] != "agent" {
		t.Fatalf("stopped events %+v", got)
	}
}

// #9034: a step that says nothing for its patience raises machine.stuck once for each silence.
// It is not an end: a later report moves the set-up on to ready, and a new silence is raised again.
func TestLifecycleChangesStuck(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	date := func(d time.Duration) *wire.Date { v := wire.DateOf(start.Add(d)); return &v }
	step := func(stuck *wire.Date) *wire.MachineSetup {
		return &wire.MachineSetup{StartedAt: wire.DateOf(start), Steps: []wire.MachineSetupStep{
			{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone},
			{ID: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateRunning, StartedAt: date(time.Minute), StuckSince: stuck},
		}}
	}
	ready := &wire.MachineSetup{StartedAt: wire.DateOf(start), ReadyAt: date(time.Hour), Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone},
		{ID: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateDone, StartedAt: date(time.Minute)},
	}}
	at := start.Add(time.Hour)
	look := func(s *wire.MachineSetup) map[string]machineSeen {
		return map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", host: "box-1", setup: s}}
	}

	got := lifecycleChanges(look(step(nil)), look(step(date(2*time.Minute))), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.stuck box-1 runtimes/2026-12-06T10:02:00Z")
	if d := got[0].details; d["step"] != "runtimes" || d["since"] != "2026-12-06T10:02:00Z" || d["host"] != "box-1" {
		t.Fatalf("stuck details %v", d)
	}
	// Still stuck at the next look: nothing new.
	if again := lifecycleChanges(look(step(date(2*time.Minute))), look(step(date(2*time.Minute))), map[string]int64{}, at); len(again) != 0 {
		t.Fatalf("a stuck step seen again gave %q", lifecycleNames(again))
	}
	// A watcher that took the lease over sees it for the first time: the same key, so one event.
	got = lifecycleChanges(map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", host: "box-1"}},
		look(step(date(2*time.Minute))), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.stuck box-1 runtimes/2026-12-06T10:02:00Z")
	// The host said something, then went quiet again: a new silence, a new event.
	got = lifecycleChanges(look(step(date(2*time.Minute))), look(step(date(40*time.Minute))), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.stuck box-1 runtimes/2026-12-06T10:40:00Z")
	// A late report ends it well: ready, after stuck.
	got = lifecycleChanges(look(step(date(2*time.Minute))), look(ready), map[string]int64{}, at)
	sameLifecycle(t, got, "machine.ready box-1 2026-12-06T10:00:00Z")
}

// #9026: a step that is slower than usual, that waits for the person for 30 minutes, or that
// does not start 30 minutes after the steps before it are done raises machine.stuck once for
// each stall, with its reason.
func TestLifecycleChangesStalls(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	date := func(d time.Duration) *wire.Date { v := wire.DateOf(start.Add(d)); return &v }
	done := wire.MachineSetupStep{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone, EndedAt: date(time.Minute)}
	setup := func(step wire.MachineSetupStep) *wire.MachineSetup {
		return &wire.MachineSetup{StartedAt: wire.DateOf(start), Steps: []wire.MachineSetupStep{done, step}}
	}
	look := func(s *wire.MachineSetup, at time.Time) map[string]machineSeen {
		return map[string]machineSeen{"p/1": {id: "1", name: "box-1", provider: "DO", state: "running", host: "box-1", setup: s, seenAt: at}}
	}
	early, late := start.Add(20*time.Minute), start.Add(40*time.Minute)

	// Slower than usual: raised when the control plane first says slower, once.
	running := wire.MachineSetupStep{ID: wire.MachineSetupStepIDRuntimes, State: wire.MachineSetupStateRunning, StartedAt: date(time.Minute)}
	slower := running
	slower.Slower = new(true)
	got := lifecycleChanges(look(setup(running), early), look(setup(slower), late), map[string]int64{}, late)
	sameLifecycle(t, got, "machine.stuck box-1 runtimes/2026-12-06T10:01:00Z/running")
	if d := got[0].details; d["reason"] != "slower" || d["state"] != "running" || d["step"] != "runtimes" {
		t.Fatalf("slower details %v", d)
	}
	sameLifecycle(t, lifecycleChanges(look(setup(slower), early), look(setup(slower), late), map[string]int64{}, late))

	// Waiting for the person: nothing before 30 minutes, one event after, none at the next look.
	needs := wire.MachineSetupStep{ID: wire.MachineSetupStepIDSignIn, State: wire.MachineSetupStateNeedsYou, StartedAt: date(time.Minute),
		Detail: new("Waiting for you: Claude, Codex, Grok")}
	sameLifecycle(t, lifecycleChanges(look(setup(needs), start), look(setup(needs), early), map[string]int64{}, early))
	got = lifecycleChanges(look(setup(needs), early), look(setup(needs), late), map[string]int64{}, late)
	sameLifecycle(t, got, "machine.stuck box-1 signIn/2026-12-06T10:01:00Z/needs-you")
	if d := got[0].details; d["reason"] != "needs-you" || d["detail"] != "Waiting for you: Claude, Codex, Grok" {
		t.Fatalf("needs-you details %v", d)
	}
	sameLifecycle(t, lifecycleChanges(look(setup(needs), late), look(setup(needs), late.Add(time.Minute)), map[string]int64{}, late.Add(time.Minute)))

	// A step that did not start after the steps before it ended.
	waiting := wire.MachineSetupStep{ID: wire.MachineSetupStepIDProjects, State: wire.MachineSetupStateWaiting}
	got = lifecycleChanges(look(setup(waiting), early), look(setup(waiting), late), map[string]int64{}, late)
	sameLifecycle(t, got, "machine.stuck box-1 projects/2026-12-06T10:01:00Z/waiting")
	// One that waits for a retry, or behind a step that is not done, is not stuck.
	retry := waiting
	retry.NextAttemptAt = date(time.Hour)
	queued := waiting
	queued.RetryQueued = new(true)
	for _, s := range []*wire.MachineSetup{setup(retry), setup(queued),
		{StartedAt: wire.DateOf(start), Steps: []wire.MachineSetupStep{running, waiting}}} {
		sameLifecycle(t, lifecycleChanges(look(s, early), look(s, late), map[string]int64{}, late))
	}

	// A ready set-up has no stuck step.
	ready := setup(needs)
	ready.ReadyAt = date(time.Hour)
	sameLifecycle(t, lifecycleChanges(look(setup(needs), late), look(ready, late), map[string]int64{}, late),
		"machine.ready box-1 2026-12-06T10:00:00Z")
}

// #9026: list_machines says which step is stuck, so the Fix machine set-up workflow finds every
// stuck machine, not only the one its note names.
func TestSetupNoteStuck(t *testing.T) {
	t.Parallel()
	began := wire.DateOf(time.Now().Add(-time.Hour).Truncate(time.Second))
	setup := &wire.MachineSetup{StartedAt: began, Steps: []wire.MachineSetupStep{
		{ID: wire.MachineSetupStepIDCreate, State: wire.MachineSetupStateDone, EndedAt: &began},
		{ID: wire.MachineSetupStepIDSignIn, State: wire.MachineSetupStateNeedsYou, StartedAt: &began,
			Detail: new("Waiting for you: Claude, Codex, Grok")},
	}}
	want := ", set-up stuck at signIn (needs-you since " + began.Time().UTC().Format(time.RFC3339) + "): Waiting for you: Claude, Codex, Grok"
	if got := setupNote(setup); got != want {
		t.Fatalf("setupNote = %q, want %q", got, want)
	}
}
