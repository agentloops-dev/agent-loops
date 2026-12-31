package providers

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// waitSteps waits, at most 5 s, until the made machines' steps have want, in order.
func (h *harness) waitSteps(want ...string) []string {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := h.madeSteps()
		at := 0
		for _, s := range got {
			if at < len(want) && s == want[at] {
				at++
			}
		}
		if at == len(want) {
			return got
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("steps %q, want %q in order", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *coderCarrierFake) setupCalls() ([]string, []coderconnect.SetupAsk) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.setups), slices.Clone(f.setupAsks)
}

func countOf(calls []string, call string) int {
	n := 0
	for _, c := range calls {
		if c == call {
			n++
		}
	}
	return n
}

func coderReady() coderconnect.SetupResult {
	return coderconnect.SetupResult{Name: "build-box", Agent: "main", Build: 1, Template: "docker"}
}

func coderInstalled() coderconnect.SetupResult {
	return coderconnect.SetupResult{Name: "build-box", Agent: "main", Target: "member/build-box.main", Checked: true, Installing: true}
}

// detail is the words of the last report of host's step.
func (h *harness) detail(host string, step wire.MachineSetupStepID) string {
	h.setupMu.Lock()
	defer h.setupMu.Unlock()
	words := ""
	for _, s := range h.setupSteps {
		if s.host == host && s.report.Step == step {
			words = deref(s.report.Detail) + deref(s.report.Error)
		}
	}
	return words
}

// numberedHosts gives each set-up a host ID of its own, as the control plane does.
func numberedHosts(h *harness) {
	var mu sync.Mutex
	n := 0
	h.providers.hooks.HostCommand = func(string, bool) (string, string, time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		host := "h-made-" + strconv.Itoa(n)
		return "install.sh 'agents-control:2:" + host + ":secret'", host, time.Now().Add(time.Hour), nil
	}
}

// A made workspace is set up from its carrier (#9831): Create machine is Coder's build, then
// Install Agents begins with the SSH check, the install line (with its host code and the
// machine's name) goes to the carrier, and Join machine waits for the host.
func TestACoderSetUpBuildsChecksSSHThenInstalls(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	created, err := h.coderCreate(id, "op-setup-01", coderTemplate)
	must(t, err)
	if deref(created.Operation.SetupId) != "h-made-1" || deref(created.Workspace.SetupId) != "h-made-1" || !created.Joining {
		t.Fatalf("created: %+v", created)
	}
	h.waitSteps("h-made-1 create running", "h-made-1 create done", "h-made-1 install running", "h-made-1 install running",
		"h-made-1 join running")
	calls, asks := f.setupCalls()
	if len(calls) < 2 || !slices.Equal(calls[:2], []string{"coder_ready", "coder_install"}) {
		t.Fatalf("calls: %q", calls)
	}
	if asks[0].Workspace != "w-new" || asks[0].Command != "" || asks[1].Agent != "main" ||
		!strings.Contains(asks[1].Command, "agents-control:2:h-made-1:secret") || !strings.HasSuffix(asks[1].Command, "'"+created.Operation.Name+"'") {
		t.Fatalf("asks: %+v", asks)
	}
	if d := h.detail("h-made-1", wire.MachineSetupStepIDCreate); d != "Coder made build-box from docker · build #1 · agent “main” connected" {
		t.Fatalf("create: %q", d)
	}
	if d := h.detail("h-made-1", wire.MachineSetupStepIDInstall); !strings.Contains(d, "SSH check from carrier") ||
		!strings.Contains(d, "coder ssh member/build-box.main") {
		t.Fatalf("install: %q", d)
	}
	// A repeated submit while it runs begins no second set-up and no second create.
	again, err := h.coderCreate(id, "op-setup-01", coderTemplate)
	must(t, err)
	if creates, _ := f.counts(); creates != 1 || deref(again.Operation.SetupId) != "h-made-1" {
		t.Fatalf("again: %d creates, %+v", creates, again.Operation)
	}
	if calls, _ := f.setupCalls(); countOf(calls, "coder_ready") != 1 || countOf(calls, "coder_install") != 1 {
		t.Fatalf("a second set-up: %q", calls)
	}
}

// A failed SSH check fails Install Agents and never begins the install; Re-run (the same
// operation again) sets up the same workspace on a new set-up, and makes no second one.
func TestAFailedSSHCheckStopsTheSetUpAndReRunKeepsTheWorkspace(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready = coderReady()
	f.install = coderconnect.SetupResult{Code: coderconnect.SSHFailed, Reason: "the workspace agent “main” is not connected to coder.example.com"}
	_, err := h.coderCreate(id, "op-setup-02", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create done", "h-made-1 install running", "h-made-1 install failed")
	if d := h.detail("h-made-1", wire.MachineSetupStepIDInstall); d != "SSH check failed: the workspace agent “main” is not connected to coder.example.com. Install did not start." {
		t.Fatalf("failed: %q", d)
	}
	for _, s := range h.madeSteps() {
		if s == "h-made-1 join running" {
			t.Fatal("join began after a failed SSH check")
		}
	}
	f.mu.Lock()
	f.install = coderInstalled()
	f.mu.Unlock()
	rerun, err := h.coderCreate(id, "op-setup-02", coderTemplate)
	must(t, err)
	if deref(rerun.Operation.SetupId) != "h-made-2" || deref(rerun.Operation.WorkspaceId) != "w-new" {
		t.Fatalf("re-run: %+v", rerun.Operation)
	}
	h.waitSteps("h-made-2 install running", "h-made-2 join running")
	if creates, _ := f.counts(); creates != 1 {
		t.Fatalf("%d creates", creates)
	}
	_, asks := f.setupCalls()
	for _, a := range asks {
		if a.Workspace != "w-new" {
			t.Fatalf("another workspace: %+v", a)
		}
	}
}

// An install line that fails in the workspace before the machine joined fails Install
// Agents with its log's last line, and Join machine with it (#9892): the person sees the
// failure and Re-run, which sets up the same workspace again with a new host code.
func TestAFailedInstallFailsInstallAgents(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	f.watch = coderconnect.SetupResult{Name: "build-box", Agent: "main", Target: "member/build-box.main", Ended: true, Exit: 1,
		Code: coderconnect.InstallFailed, Reason: "This control plane offers no host for aarch64-linux."}
	_, err := h.coderCreate(id, "op-setup-09", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 install running", "h-made-1 join running", "h-made-1 install failed", "h-made-1 join failed")
	if d := h.detail("h-made-1", wire.MachineSetupStepIDInstall); d != "Install failed on build-box: This control plane offers no host for aarch64-linux" {
		t.Fatalf("install: %q", d)
	}
	calls, asks := f.setupCalls()
	if !slices.Equal(calls, []string{"coder_ready", "coder_install", "coder_install_watch"}) {
		t.Fatalf("calls: %q", calls)
	}
	// The watch goes to the same workspace and agent, and never carries the host code again.
	if w := asks[2]; w.Workspace != "w-new" || w.Agent != "main" || w.Command != "" {
		t.Fatalf("watch: %+v", w)
	}
	f.mu.Lock()
	f.watch = coderconnect.SetupResult{}
	f.mu.Unlock()
	rerun, err := h.coderCreate(id, "op-setup-09", coderTemplate)
	must(t, err)
	if deref(rerun.Operation.SetupId) != "h-made-2" || deref(rerun.Operation.WorkspaceId) != "w-new" {
		t.Fatalf("re-run: %+v", rerun.Operation)
	}
	h.waitSteps("h-made-2 install running", "h-made-2 join running")
}

// An install that ends well, or still runs when the watch ends, leaves the join wait to it.
func TestAnInstallThatEndsWellKeepsWaitingForTheJoin(t *testing.T) {
	for _, watch := range []coderconnect.SetupResult{{Ended: true}, {}} {
		h := newHarness(t)
		id, f := addGuidedCoder(t, h)
		numberedHosts(h)
		f.create = coderMade("w-new", "build-box")
		f.ready, f.install, f.watch = coderReady(), coderInstalled(), watch
		_, err := h.coderCreate(id, "op-setup-10", coderTemplate)
		must(t, err)
		h.waitSteps("h-made-1 join running")
		deadline := time.Now().Add(5 * time.Second)
		for calls, _ := f.setupCalls(); countOf(calls, "coder_install_watch") == 0; calls, _ = f.setupCalls() {
			if time.Now().After(deadline) {
				t.Fatalf("no watch: %q", calls)
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		for _, s := range h.madeSteps() {
			if strings.HasSuffix(s, " failed") {
				t.Fatalf("%+v: %q", watch, h.madeSteps())
			}
		}
	}
}

// An existing workspace skips the make: Create machine says it uses it, started or not.
func TestAnExistingWorkspaceIsSetUpWithoutAMake(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	// The carrier's create of an existing choice is its lookup.
	f.create = coderconnect.CreateResult{Outcome: coderconnect.Selected, Owner: "u1", Organization: "o1",
		Workspace: &wire.CoderWorkspace{ID: "w1", Name: "dev-box", OwnerId: "u1", OrganizationId: "o1"}}
	f.ready = coderconnect.SetupResult{Name: "dev-box", Agent: "main", Started: true}
	f.install = coderInstalled()
	created, err := h.coderCreate(id, "op-setup-03", map[string]any{"choice": "existing", "workspaceId": "w1"})
	must(t, err)
	if created.Operation.State != "selected" {
		t.Fatalf("%+v", created.Operation)
	}
	h.waitSteps("h-made-1 create running", "h-made-1 create done", "h-made-1 join running")
	if d := h.detail("h-made-1", wire.MachineSetupStepIDCreate); d != "Uses your workspace dev-box · started it · agent “main” connected" {
		t.Fatalf("create: %q", d)
	}
	if f.asks[0].Choice != "existing" || f.asks[0].Template != "" {
		t.Fatalf("not a make: %+v", f.asks[0])
	}
}

// A build that fails fails Create machine with Coder's words; nothing is installed.
func TestAFailedBuildFailsCreateMachine(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready = coderconnect.SetupResult{Code: coderconnect.BuildFailed, Reason: "Coder: “no provisioner daemons” Build #1 of build-box failed."}
	_, err := h.coderCreate(id, "op-setup-04", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create running", "h-made-1 create failed")
	if calls, _ := f.setupCalls(); !slices.Equal(calls, []string{"coder_ready"}) {
		t.Fatalf("calls: %q", calls)
	}
}

// Once Coder's build runs, Create machine says it waits for the workspace's agent, not that
// Coder builds, and the second coder_ready waits for the agent only (#10560).
func TestCreateMachineSaysItWaitsForTheAgentOnceBuilt(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	f.built = &coderconnect.SetupResult{Name: "build-box", Built: true, Build: 1, Template: "docker"}
	_, err := h.coderCreate(id, "op-setup-10560", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create running", "h-made-1 create done")
	// coder_install begins just after Create machine is done: wait for it.
	calls, asks := f.setupCalls()
	for deadline := time.Now().Add(5 * time.Second); len(calls) < 3 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		calls, asks = f.setupCalls()
	}
	if len(calls) < 3 || !slices.Equal(calls[:3], []string{"coder_ready", "coder_ready", "coder_install"}) {
		t.Fatalf("calls: %q", calls)
	}
	if !asks[0].UntilBuilt || asks[1].UntilBuilt || asks[2].UntilBuilt {
		t.Fatalf("asks: %+v", asks[:3])
	}
	h.setupMu.Lock()
	waited := false
	for _, s := range h.setupSteps {
		if s.host == "h-made-1" && s.report.Step == wire.MachineSetupStepIDCreate &&
			deref(s.report.Detail) == "Waiting for the agent in build-box to connect" {
			waited = true
		}
	}
	h.setupMu.Unlock()
	if !waited {
		t.Fatal("Create machine never said it waits for the agent")
	}
}

// Stop and Keep while Coder builds: the set-up stops before Install Agents, and the
// workspace is kept.
func TestCancelDuringTheBuildStopsBeforeTheInstall(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	f.holdReady = make(chan struct{})
	_, err := h.coderCreate(id, "op-setup-05", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create running")
	cancelled := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-setup-05"}).(wire.CoderOperation)
	if cancelled.State != "cancelled" {
		t.Fatalf("cancel: %+v", cancelled)
	}
	close(f.holdReady)
	h.waitSteps("h-made-1 create done", "h-made-1 install failed")
	if d := h.detail("h-made-1", wire.MachineSetupStepIDInstall); !strings.Contains(d, "cancelled") || !strings.Contains(d, "kept in Coder") {
		t.Fatalf("install: %q", d)
	}
	if calls, _ := f.setupCalls(); !slices.Equal(calls, []string{"coder_ready"}) {
		t.Fatalf("calls: %q", calls)
	}
}

// lastStates is the last state of each of host's steps.
func (h *harness) lastStates(host string) map[wire.MachineSetupStepID]wire.MachineSetupState {
	h.setupMu.Lock()
	defer h.setupMu.Unlock()
	out := map[wire.MachineSetupStepID]wire.MachineSetupState{}
	for _, s := range h.setupSteps {
		if s.host == host {
			out[s.report.Step] = s.report.State
		}
	}
	return out
}

// joinWaits is the number of join waits the providers keep for host.
func (h *harness) joinWaits(host string) int {
	h.providers.mu.Lock()
	defer h.providers.mu.Unlock()
	n := 0
	for _, j := range h.providers.joining {
		if j.host == host {
			n++
		}
	}
	return n
}

// Stop and Keep while Join machine waits (#9893): the steps that run fail with the cancel's
// words, the join wait ends, and the workspace is kept.
func TestCancelAfterTheInstallStopsTheRunningSteps(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	_, err := h.coderCreate(id, "op-setup-07", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 install running", "h-made-1 join running")
	cancelled := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-setup-07"}).(wire.CoderOperation)
	if cancelled.State != "cancelled" {
		t.Fatalf("cancel: %+v", cancelled)
	}
	states := h.lastStates("h-made-1")
	if states[wire.MachineSetupStepIDCreate] != wire.MachineSetupStateDone ||
		states[wire.MachineSetupStepIDInstall] != wire.MachineSetupStateFailed || states[wire.MachineSetupStepIDJoin] != wire.MachineSetupStateFailed {
		t.Fatalf("states: %v", states)
	}
	if d := h.detail("h-made-1", wire.MachineSetupStepIDJoin); !strings.Contains(d, "cancelled") || !strings.Contains(d, "kept in Coder") {
		t.Fatalf("join: %q", d)
	}
	if n := h.joinWaits("h-made-1"); n != 0 {
		t.Fatalf("join waits: %d", n)
	}
}

// Stop and Keep while the carrier installs (#9893): Install Agents fails with the cancel's
// words, and Join machine never begins when the install's answer comes.
func TestCancelDuringTheInstallBeginsNoJoin(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	f.holdInstall = make(chan struct{})
	_, err := h.coderCreate(id, "op-setup-08", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create done", "h-made-1 install running")
	h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-setup-08"})
	if s := h.lastStates("h-made-1")[wire.MachineSetupStepIDInstall]; s != wire.MachineSetupStateFailed {
		t.Fatalf("install: %s", s)
	}
	close(f.holdInstall)
	// The install's answer is told, and then nothing more begins.
	h.waitSteps("h-made-1 install failed", "h-made-1 install failed")
	states := h.lastStates("h-made-1")
	if _, began := states[wire.MachineSetupStepIDJoin]; began || states[wire.MachineSetupStepIDInstall] != wire.MachineSetupStateFailed {
		t.Fatalf("states: %v, steps %q", states, h.madeSteps())
	}
	if d := h.detail("h-made-1", wire.MachineSetupStepIDInstall); !strings.Contains(d, "cancelled") {
		t.Fatalf("install: %q", d)
	}
}

// A carrier from before providers.carry/10 is asked nothing: Create machine says to update it.
func TestAnOldCarrierCannotSetUp(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	h.router.mu.Lock()
	if h.router.lacks == nil {
		h.router.lacks = map[string]bool{}
	}
	h.router.lacks[carrier+" "+wire.CapProvidersCarry10] = true
	h.router.mu.Unlock()
	_, err := h.coderCreate(id, "op-setup-06", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 create failed")
	if d := h.detail("h-made-1", wire.MachineSetupStepIDCreate); !strings.Contains(d, "update Dragon Rider") {
		t.Fatalf("create: %q", d)
	}
	if calls, _ := f.setupCalls(); len(calls) != 0 {
		t.Fatalf("calls: %q", calls)
	}
}

// sshToolOf is the provider's SshToolMissing on the Providers page, or "".
func (h *harness) sshToolOf(id string) string {
	h.t.Helper()
	summaries := h.providers.Summaries()
	for i := range summaries {
		if string(summaries[i].ID) == id {
			return deref(summaries[i].SshToolMissing)
		}
	}
	h.t.Fatalf("no provider %s", id)
	return ""
}

// A carried Coder provider's ssh runs on its carrier, so its card never says it needs coder
// from this machine's PATH (#10588): only once a set-up there said the carrier has no Coder
// CLI, and no more once a set-up there gets past that check.
func TestACarriedCoderProviderNeedsCoderOnlyWhenItsCarrierHasNone(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) { o.hasTool = func(string) bool { return false } })
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	if got := h.sshToolOf(id); got != "" {
		t.Fatalf("before a set-up, from this machine's PATH: needs %q", got)
	}
	f.create = coderMade("w-new", "build-box")
	f.ready = coderReady()
	f.install = coderconnect.SetupResult{Code: coderconnect.NoCLI, Reason: "The Coder CLI is not on this machine: install coder, then Re-run."}
	_, err := h.coderCreate(id, "op-setup-cli", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 install running", "h-made-1 install failed")
	if got := h.sshToolOf(id); got != "coder" {
		t.Fatalf("the carrier has no coder: needs %q", got)
	}
	f.mu.Lock()
	f.install = coderInstalled()
	f.mu.Unlock()
	_, err = h.coderCreate(id, "op-setup-cli", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-2 install running", "h-made-2 join running")
	if got := h.sshToolOf(id); got != "" {
		t.Fatalf("the carrier has coder now: needs %q", got)
	}
}

// stepState is the state of step in setup, or "" when it has none.
func stepState(setup *wire.MachineSetup, step wire.MachineSetupStepID) wire.MachineSetupState {
	if setup == nil {
		return ""
	}
	state := wire.MachineSetupState("")
	for i := range setup.Steps {
		if setup.Steps[i].ID == step {
			state = setup.Steps[i].State
		}
	}
	return state
}

// shownOp is the operation id as providers/options gives it.
func (h *harness) shownOp(provider, id string) wire.CoderOperation {
	h.t.Helper()
	ops := h.must(MethodProvidersOptions, map[string]any{"id": provider}).(ProviderOptions).Coder.Operations
	for i := range ops {
		if ops[i].ID == id {
			return ops[i]
		}
	}
	h.t.Fatalf("no operation %s", id)
	return wire.CoderOperation{}
}

// An existing workspace runs before its set-up begins (#10584): Coder's listing of it running
// never says Join machine runs while Create machine does. The set-up says Join once Install
// Agents began, in the order its steps are kept.
func TestAnExistingRunningWorkspaceJoinsOnlyAfterItsInstall(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	h.providers.mu.Lock()
	h.providers.listed[id] = &listed{current: true, workspaces: []MachineInfo{{ID: "w1", Name: "dev-box", State: "running"}}}
	h.providers.mu.Unlock()
	f.create = coderconnect.CreateResult{Outcome: coderconnect.Selected, Owner: "u1", Organization: "o1",
		Workspace: &wire.CoderWorkspace{ID: "w1", Name: "dev-box", OwnerId: "u1", OrganizationId: "o1"}}
	f.ready = coderconnect.SetupResult{Name: "dev-box", Agent: "main"}
	f.install = coderInstalled()
	f.holdReady = make(chan struct{})
	_, err := h.coderCreate(id, "op-setup-10584a", map[string]any{"choice": "existing", "workspaceId": "w1"})
	must(t, err)
	h.waitSteps("h-made-1 create running")
	// Many looks of the join wait at the listing.
	time.Sleep(10 * h.providers.timing.LookEvery)
	if _, began := h.lastStates("h-made-1")[wire.MachineSetupStepIDJoin]; began {
		t.Fatalf("join began before create was done: %q", h.madeSteps())
	}
	close(f.holdReady)
	got := h.waitSteps("h-made-1 create done", "h-made-1 install running", "h-made-1 join running")
	install := slices.Index(got, "h-made-1 install running")
	if join := slices.Index(got, "h-made-1 join running"); join < install {
		t.Fatalf("join ran before the install: %q", got)
	}
	if d := h.detail("h-made-1", wire.MachineSetupStepIDJoin); d != "Waiting for dev-box to join" {
		t.Fatalf("join: %q", d)
	}
}

// A set-up whose install failed keeps its steps on the operation (#10584): providers/options
// and providers/create give them with the failed step and its words, though the join wait that
// showed them on the workspace's row ended. Re-run gives the new set-up's steps.
func TestAFailedInstallKeepsItsStepsOnTheOperation(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	f.watch = coderconnect.SetupResult{Ended: true, Exit: 1, Reason: "Hosts other than Macs run Linux."}
	_, err := h.coderCreate(id, "op-setup-10584b", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 install failed", "h-made-1 join failed")
	if n := h.joinWaits("h-made-1"); n != 0 {
		t.Fatalf("join waits: %d", n)
	}
	op := h.shownOp(id, "op-setup-10584b")
	if op.State != "created" || stepState(op.Setup, wire.MachineSetupStepIDInstall) != wire.MachineSetupStateFailed ||
		stepState(op.Setup, wire.MachineSetupStepIDCreate) != wire.MachineSetupStateDone {
		t.Fatalf("operation: %+v", op)
	}
	f.mu.Lock()
	f.watch = coderconnect.SetupResult{}
	f.mu.Unlock()
	rerun, err := h.coderCreate(id, "op-setup-10584b", coderTemplate)
	must(t, err)
	if deref(rerun.Operation.SetupId) != "h-made-2" {
		t.Fatalf("re-run: %+v", rerun.Operation)
	}
	h.waitSteps("h-made-2 install running")
	if stepState(h.shownOp(id, "op-setup-10584b").Setup, wire.MachineSetupStepIDInstall) != wire.MachineSetupStateRunning {
		t.Fatalf("re-run steps: %+v", h.shownOp(id, "op-setup-10584b").Setup)
	}
}

// Stop and Keep keeps the steps on the operation (#10584, #9893): the cancel's answer and
// providers/options give them, the steps that ran failed with the cancel's words.
func TestACancelledSetUpKeepsItsSteps(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	numberedHosts(h)
	f.create = coderMade("w-new", "build-box")
	f.ready, f.install = coderReady(), coderInstalled()
	_, err := h.coderCreate(id, "op-setup-10584c", coderTemplate)
	must(t, err)
	h.waitSteps("h-made-1 install running", "h-made-1 join running")
	cancelled := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-setup-10584c"}).(wire.CoderOperation)
	if cancelled.State != "cancelled" || stepState(cancelled.Setup, wire.MachineSetupStepIDJoin) != wire.MachineSetupStateFailed {
		t.Fatalf("cancel: %+v", cancelled)
	}
	op := h.shownOp(id, "op-setup-10584c")
	if stepState(op.Setup, wire.MachineSetupStepIDCreate) != wire.MachineSetupStateDone ||
		stepState(op.Setup, wire.MachineSetupStepIDInstall) != wire.MachineSetupStateFailed {
		t.Fatalf("operation: %+v", op)
	}
}
