package providers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine providers on the control plane (#691): adding one, linking a host to its
// workspace, and Start and Stop, against a stand-in provider. A host comes online by the
// router being told so, as its uplink would. Ports WorkspaceProvidersTests.swift.

func TestAProviderIsListedWithItsWorkspacesAndNeverItsSecret(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	listed := h.must(MethodProvidersList, map[string]any{}).(map[string]any)["providers"].([]ProviderSummary)
	if len(listed) != 1 {
		t.Fatalf("listed %v", listed)
	}
	s := listed[0]
	if string(s.ID) != id || s.Name != "DigitalOcean" || deref(s.Preset) != "doctl" {
		t.Errorf("summary %+v", s)
	}
	if names := []string{s.Workspaces[0].Name, s.Workspaces[1].Name}; !reflect.DeepEqual(names, []string{"agents-devbox", "scratch-1"}) {
		t.Errorf("workspaces %v", names)
	}
	if !reflect.DeepEqual(s.Secrets, map[string]bool{"DIGITALOCEAN_TOKEN": true}) {
		t.Errorf("secrets %v", s.Secrets)
	}
	if strings.Contains(string(rawOf(s)), "hunter2") {
		t.Error("the summary holds the secret")
	}
	// Not in the store, nor in the control plane's home: only on the machine that carries
	// it (#3398).
	keys, _ := h.store.List(context.Background(), "")
	for _, k := range keys {
		object, _ := h.store.Get(context.Background(), k.Key)
		if strings.Contains(string(object.Data), "hunter2") {
			t.Errorf("%s holds the secret", k.Key)
		}
	}
	must(t, filepath.WalkDir(h.home, func(path string, d os.DirEntry, err error) error {
		if data, _ := os.ReadFile(path); err == nil && !d.IsDir() && strings.Contains(string(data), "hunter2") {
			t.Errorf("%s holds the secret", path)
		}
		return nil
	}))
}

func TestTheProviderRecordIsKeptAtTheSwiftKey(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	object, _ := h.store.Get(context.Background(), "v1/providers/"+id+".json")
	if object == nil {
		t.Fatal("no record")
	}
	var stored map[string]any
	must(t, json.Unmarshal(object.Data, &stored))
	for _, key := range []string{"id", "name", "kind", "secretNames", "capabilities", "contract", "rev", "commands"} {
		if _, ok := stored[key]; !ok {
			t.Errorf("no %s in %s", key, object.Data)
		}
	}
	// A record as Swift writes it is read, also of a kind that was removed (#6623), and what
	// this build does not know is kept.
	swift := `{"capabilities":[],"contract":1,"id":"do-x1y2","kind":"stdio","name":"DO","rev":1,"secretNames":[],"later":true}`
	var r ProviderRecord
	if err := json.Unmarshal([]byte(swift), &r); err != nil || r.Kind != "stdio" {
		t.Fatalf("%v %+v", err, r)
	}
	if !strings.Contains(string(rawOf(r)), `"later":true`) {
		t.Error("an unknown field was dropped")
	}
}

func TestAServerThatIsNotAProviderIsRefusedInItsWords(t *testing.T) {
	h := newHarness(t)
	h.provider.set("It isn’t a machine provider: it has no workspace_stop tool.", "", 0)
	_, err := h.call(MethodProvidersAdd, map[string]any{"name": "DigitalOcean", "kind": "commands", "commands": map[string]any{"preset": "doctl"}})
	if f := failureOf(err); f == nil || f.Code != CodeInvalidParams || f.Message != "It isn’t a machine provider: it has no workspace_stop tool." {
		t.Fatalf("%v", err)
	}
	if listed := h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary); len(listed) != 0 {
		t.Errorf("listed %v", listed)
	}
}

func TestAProviderWithoutANameIsRefused(t *testing.T) {
	h := newHarness(t)
	_, err := h.call(MethodProvidersAdd, map[string]any{"name": " ", "kind": "commands", "commands": map[string]any{"preset": "docker"}})
	if f := failureOf(err); f == nil || f.Message != "Give it a name." {
		t.Fatalf("%v", err)
	}
}

func TestProvidersAreReadBackAfterARestart(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	again := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods,
		Timing: quickTiming(),
		Hooks:  Hooks{Connect: func(ProviderRecord, map[string]string) (Provider, error) { return h.provider, nil }}})
	again.Start()
	defer again.Stop()
	if s := again.Summaries(); len(s) != 1 || string(s[0].ID) != id {
		t.Errorf("%v", s)
	}
}

func TestStoppedDropletInventoryAfterControlPlaneRestart(t *testing.T) {
	const droplet = "629011214"
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: droplet, Name: "lifecycle-8778-check", State: "running"}}
	})
	h.link(h.add(), devbox, droplet)
	h.must(MethodHostsStop, MachineStop{Host: devbox})
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace != nil && r.Workspace.CanStart })
	h.providers.Stop()

	// Use a fresh control-plane provider service with the same store. The provider
	// cannot answer the first list, as when its carrying machine has yet to reconnect.
	var available atomic.Bool
	provider := &retryMakeProvider{Provider: h.provider, list: func() ([]MachineInfo, error) {
		if !available.Load() {
			return nil, &ProviderFailure{Words: "The carrying machine is offline."}
		}
		return h.provider.List()
	}}
	again := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods,
		Timing: quickTiming(),
		Hooks:  Hooks{Connect: func(ProviderRecord, map[string]string) (Provider, error) { return provider, nil }}})
	again.Start()
	defer again.Stop()
	before := again.forAgent("", false).Providers[0]
	if before.InventoryConfirmed == nil || *before.InventoryConfirmed || len(before.Workspaces) != 0 {
		t.Fatalf("inventory before reconnect: %+v", before)
	}

	available.Store(true)
	again.Refresh("")
	after := again.forAgent("", false).Providers[0]
	if !deref(after.InventoryConfirmed) || len(after.Workspaces) != 1 ||
		after.Workspaces[0].ID != droplet || after.Workspaces[0].State != "stopped" {
		t.Fatalf("inventory after reconnect: %+v", after)
	}
}

func TestALinkedHostsWorkspaceSaysItsProvidersIdleTimeout(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "agents-devbox", Name: "agents-devbox", State: "stopped",
			SSH: new("alex@127.0.0.1 -p 2222"), IdleTimeoutMinutes: new(int64(240))}}
	})
	h.link(h.add(), devbox, "agents-devbox")
	if r := h.row(devbox); r.Workspace == nil || r.Workspace.IdleTimeoutMinutes == nil || *r.Workspace.IdleTimeoutMinutes != 240 {
		t.Fatalf("%+v", r.Workspace)
	}
}

func TestALinkedHostWhoseWorkspaceIsStoppedIsShownStopped(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	r := h.row(devbox)
	if r.State != "stopped" || r.Workspace == nil || r.Workspace.WorkspaceName != "agents-devbox" ||
		r.Workspace.ProviderName != "DigitalOcean" || !r.Workspace.CanStart || !r.Workspace.StartWhenUsed ||
		r.Workspace.StopWhenIdleMinutes == nil || *r.Workspace.StopWhenIdleMinutes != DefaultIdleMinutes {
		t.Fatalf("%+v %+v", r, r.Workspace)
	}
	// The link is the host's record, so it is there after a restart.
	if link := LinkOf(h.records.Host(devbox)); link == nil || link.Workspace != "agents-devbox" {
		t.Errorf("link %+v", link)
	}
}

func TestLinkingAWorkspaceAgainMovesItsLink(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	h.link(id, other, "agents-devbox")
	if LinkOf(h.records.Host(devbox)) != nil {
		t.Error("devbox is still linked")
	}
	if link := LinkOf(h.records.Host(other)); link == nil || link.Workspace != "agents-devbox" {
		t.Error("other is not linked")
	}
	if r := h.row(devbox); r.State != "offline" {
		t.Errorf("%+v", r)
	}
}

func TestRemovingAProviderLeavesItsHostsUnlinked(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	h.must(MethodProvidersRemove, map[string]string{"id": id})
	r := h.row(devbox)
	if r.Workspace != nil || r.State != "offline" || h.records.Host(devbox) == nil {
		t.Fatalf("%+v", r)
	}
	data, _ := os.ReadFile(filepath.Join(h.home, SecretsFileName))
	if strings.Contains(string(data), "hunter2") {
		t.Error("the secret stayed")
	}
}

func TestStartShowsEachPhaseUntilTheHostConnects(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	started := h.must(MethodHostsStart, map[string]string{"host": devbox}).(row)
	if started.State != "starting" {
		t.Errorf("%+v", started)
	}
	waiting := h.waitFor("starting", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "connecting" })
	if deref(waiting.Workspace.Phase) != "connecting" {
		t.Errorf("phase %q", deref(waiting.Workspace.Phase))
	}
	if starts, _ := h.provider.count(); starts != 1 {
		t.Errorf("starts %d", starts)
	}
	h.router.setOnline(devbox, true)
	online := h.waitFor("online", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "" })
	if online.Workspace.WorkspaceState != "running" || !online.Workspace.CanStop || deref(online.Workspace.Problem) != "" {
		t.Errorf("%+v", online.Workspace)
	}
	// How long it took, for a wake-up call (#1004 FR-004).
	if link := LinkOf(h.records.Host(devbox)); link.MeasuredStartSeconds == nil {
		t.Error("no measured start")
	}
}

func TestASecondStartJoinsTheFirst(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "", 200*time.Millisecond)
	for range 3 {
		h.must(MethodHostsStart, map[string]string{"host": devbox})
	}
	h.waitFor("starting", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "connecting" })
	if starts, _ := h.provider.count(); starts != 1 {
		t.Errorf("starts %d", starts)
	}
}

func TestAFailedStartSaysWhyAndOffersStartAgain(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "Error: droplet is locked", 0)
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	r := h.waitFor("stopped", devbox, 5, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	if deref(r.Workspace.Problem) != "Couldn’t start devbox: Error: droplet is locked" || !r.Workspace.CanStart {
		t.Errorf("%+v", r.Workspace)
	}
}

func TestAHostThatDoesNotConnectIsStartedOverSSHThenGivenUp(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.timing.SSHAfter, o.timing.GiveUp = 100*time.Millisecond, 2*time.Second
	})
	h.link(h.add(), devbox, "agents-devbox")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	r := h.waitFor("offline", devbox, 15, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	if !reflect.DeepEqual(h.ssh.all(), []string{"alex@127.0.0.1 -p 2222"}) {
		t.Errorf("ssh %v", h.ssh.all())
	}
	if deref(r.Workspace.Problem) != "devbox didn’t connect in 2 seconds." || !r.Workspace.CanStart {
		t.Errorf("%+v", r.Workspace)
	}
}

func TestAFailedSSHStartEndsTheStartAtOnceInWords(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.timing.SSHAfter = 100 * time.Millisecond
		o.sshFails = SayHostKeyUnknown("alex@127.0.0.1 -p 2222")
	})
	h.link(h.add(), devbox, "agents-devbox")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	r := h.waitFor("offline", devbox, 15, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	want := "devbox started, but its agentsd didn’t connect, and starting it over ssh failed. " +
		"Its host key isn’t in your known_hosts. Check and trust it with “ssh alex@127.0.0.1 -p 2222”, then start it again."
	if deref(r.Workspace.Problem) != want || !r.Workspace.CanStart {
		t.Errorf("%q", deref(r.Workspace.Problem))
	}
}

func TestWithoutTheProvidersSSHItStartsOverTheInstallsDestination(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.timing.SSHAfter, o.timing.GiveUp = 100*time.Millisecond, 2*time.Second
		o.workspaces = []MachineInfo{{ID: "cs-1", Name: "cs-1", State: "stopped"}}
		o.installedOver = "cs.cs-1.main"
	})
	h.link(h.add(), devbox, "cs-1")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	r := h.waitFor("offline", devbox, 15, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	if !reflect.DeepEqual(h.ssh.all(), []string{"cs.cs-1.main"}) || deref(r.Workspace.Problem) != "devbox didn’t connect in 2 seconds." {
		t.Errorf("%v %q", h.ssh.all(), deref(r.Workspace.Problem))
	}
}

// A workstation's host key is new at each start (#1701): the ssh start after the control
// plane's own Start is told to take the new one.
func TestTheSSHStartOfAWorkspaceThatRenewsItsKeyTakesTheNewOne(t *testing.T) {
	renews := true
	h := newHarness(t, func(o *harnessOptions) {
		o.timing.SSHAfter, o.timing.GiveUp = 100*time.Millisecond, 2*time.Second
		o.workspaces = []MachineInfo{{ID: "ws-1", Name: "ws-1", State: "stopped", SSH: new("ws-1.alias"), HostKeyRenews: &renews}}
	})
	h.link(h.add(), devbox, "ws-1")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	h.waitFor("offline", devbox, 15, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	if !reflect.DeepEqual(h.ssh.all(), []string{"ws-1.alias (new key taken)"}) {
		t.Errorf("%v", h.ssh.all())
	}
	if got := h.providers.Listed(devbox); got != "ws-1.alias" {
		t.Errorf("listed %q", got)
	}
}

func TestLinkingListsTheProviderAgain(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.provider.setStateLocked("agents-devbox", "running")
	h.link(id, devbox, "agents-devbox")
	r := h.waitFor("offline", devbox, 5, func(r row) bool { return r.Workspace.WorkspaceState == "running" })
	if r.Workspace.WorkspaceState != "running" || r.Workspace.CanStart {
		t.Errorf("%+v", r.Workspace)
	}
}

func TestStopStopsTheWorkspace(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "scratch-1")
	h.router.setOnline(devbox, true)
	stopping := h.must(MethodHostsStop, MachineStop{Host: devbox}).(row)
	if stopping.State != "stopping" {
		t.Errorf("%+v", stopping)
	}
	h.router.setOnline(devbox, false)
	stopped := h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	if stopped.Workspace.WorkspaceState != "stopped" {
		t.Errorf("%+v", stopped.Workspace)
	}
	if _, stops := h.provider.count(); stops != 1 {
		t.Errorf("stops %d", stops)
	}
}

// #1701: a stopped host's connection can stay open a minute through a provider's tunnel.
// It is closed when the stop is done, so a Start waits for a new one and does not take
// the old one for it.
func TestAStoppedHostsOldConnectionIsClosed(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "scratch-1")
	h.router.setOnline(devbox, true)
	h.must(MethodHostsStop, MachineStop{Host: devbox})
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	h.router.mu.Lock()
	stopped := append([]string{}, h.router.stopped...)
	h.router.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != devbox {
		t.Fatalf("closed %q", stopped)
	}
	if h.router.Online(devbox) {
		t.Fatal("still online after its stop")
	}
}

func TestStopWhileAgentsWorkIsAskedFirst(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "scratch-1")
	h.router.setOnline(devbox, true)
	h.providers.Heard(devbox, MachineStatus{Idle: false, Running: []string{"Claude (fix-login)", "Codex (docs)"}})
	_, err := h.call(MethodHostsStop, MachineStop{Host: devbox})
	f := failureOf(err)
	if f == nil || f.Code != CodeAgentsWorking || f.Message != "Stop devbox? Claude (fix-login) and Codex (docs) are working there." ||
		string(f.Data) != `{"running":["Claude (fix-login)","Codex (docs)"]}` {
		t.Fatalf("%v", err)
	}
	yes := true
	if r := h.must(MethodHostsStop, MachineStop{Host: devbox, ConfirmRunning: &yes}).(row); r.State != "stopping" {
		t.Errorf("%+v", r)
	}
}

func TestStopWhileStartingIsRefusedNotDropped(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "", 300*time.Millisecond)
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	_, err := h.call(MethodHostsStop, MachineStop{Host: devbox})
	if f := failureOf(err); f == nil || f.Code != CodeProviderFailed || f.Message != "devbox is starting. Stop it once it has started." {
		t.Fatalf("%v", err)
	}
	if _, stops := h.provider.count(); stops != 0 {
		t.Error("stopped")
	}
}

func TestStopTheMomentAStartedHostIsOnlineIsHeard(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	h.waitFor("starting", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "connecting" })
	h.router.setOnline(devbox, true)
	h.waitFor("online", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "" && r.Workspace.CanStop })
	if r := h.must(MethodHostsStop, MachineStop{Host: devbox}).(row); r.State != "stopping" {
		t.Errorf("%+v", r)
	}
	h.router.setOnline(devbox, false)
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	if _, stops := h.provider.count(); stops != 1 {
		t.Errorf("stops %d", stops)
	}
}

func TestAnUnlinkedHostCannotBeStarted(t *testing.T) {
	h := newHarness(t)
	_, err := h.call(MethodHostsStart, map[string]string{"host": devbox})
	if f := failureOf(err); f == nil || f.Code != CodeNotLinked || f.Message != "devbox isn’t linked to a workspace." {
		t.Fatalf("%v", err)
	}
	if h.row(devbox).Workspace != nil {
		t.Error("a workspace")
	}
}

func TestAnIdleHostIsStoppedAndSaysSo(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) { o.timing.IdleMinute = 20 * time.Millisecond })
	id := h.add()
	h.link(id, devbox, "scratch-1")
	minutes := 2
	h.must(MethodHostsSetOptions, MachineOptions{Host: devbox, StopWhenIdleMinutes: int64Of(&minutes)})
	h.router.setOnline(devbox, true)
	h.providers.Heard(devbox, MachineStatus{Idle: true, Running: []string{}})
	if !eventually(t, func() bool { _, stops := h.provider.count(); return stops == 1 }) {
		t.Fatal("not stopped")
	}
	h.router.setOnline(devbox, false)
	r := h.waitFor("stopped", devbox, 5, func(r row) bool { return deref(r.Workspace.StoppedBy) != "" })
	if deref(r.Workspace.StoppedBy) != "Stopped by Dragon Rider after 2 minutes idle" {
		t.Errorf("%q", deref(r.Workspace.StoppedBy))
	}
}

func TestBusyAgainCancelsTheIdleCount(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) { o.timing.IdleMinute = 30 * time.Millisecond })
	h.link(h.add(), devbox, "scratch-1")
	one := 1
	h.must(MethodHostsSetOptions, MachineOptions{Host: devbox, StopWhenIdleMinutes: int64Of(&one)})
	h.router.setOnline(devbox, true)
	h.providers.Heard(devbox, MachineStatus{Idle: true, Running: []string{}})
	h.providers.Heard(devbox, MachineStatus{Idle: false, Running: []string{"Claude (x)"}})
	time.Sleep(100 * time.Millisecond)
	if _, stops := h.provider.count(); stops != 0 {
		t.Error("stopped while busy")
	}
}

func TestAHostsScheduleIsKeptOnItsLinkAndWakesIt(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	due := time.Now().Add(3 * time.Minute)
	h.providers.Heard(devbox, MachineStatus{Idle: true, Running: []string{}, Schedule: &MachineSchedule{At: dateOf(due), Workflow: new("nightly")}})
	link := LinkOf(h.records.Host(devbox))
	if link.Schedule == nil || link.Schedule.Workflow != "nightly" || !sameTime(link.Schedule.At, &due) {
		t.Fatalf("%+v", link.Schedule)
	}
	r := h.row(devbox)
	if deref(r.Workspace.NextWorkflow) != "nightly" || r.Workspace.WakeAt == nil || r.Workspace.TellsSchedule == nil || !*r.Workspace.TellsSchedule {
		t.Errorf("%+v", r.Workspace)
	}
	// Due within the 5 minutes' lead: started once, and marked so.
	h.providers.wakeUps(time.Now())
	h.waitFor("starting", devbox, 5, nil)
	if link := LinkOf(h.records.Host(devbox)); link.WokeFor == nil {
		t.Error("not marked woken")
	}
	eventually(t, func() bool { starts, _ := h.provider.count(); return starts == 1 })
	h.providers.wakeUps(time.Now())
	time.Sleep(100 * time.Millisecond)
	if starts, _ := h.provider.count(); starts != 1 {
		t.Errorf("starts %d", starts)
	}
}

func TestWakeUpCallsAndKeptUp(t *testing.T) {
	now := time.Now()
	at := now.Add(10 * time.Minute)
	seconds := 60
	link := WorkspaceLink{Schedule: &Schedule{At: &at}, MeasuredStartSeconds: &seconds}
	if w := wakeAt(&link, now); w == nil || !w.Equal(at.Add(-180*time.Second)) {
		t.Errorf("wake %v", w)
	}
	off := false
	link.StartForSchedules = &off
	if wakeAt(&link, now) != nil {
		t.Error("woken with the switch off")
	}
	if !keptUp(&link, 15*time.Minute, now) || keptUp(&link, 5*time.Minute, now) {
		t.Error("kept up wrong")
	}
	link.WokeFor = &at
	if !keptUp(&link, time.Minute, now) {
		t.Error("started for it, but not kept up")
	}
}

func TestAMachineRecordWithALinkReadsAndWritesAsSwiftDoes(t *testing.T) {
	old := `{"id":"devbox01","name":"devbox","reach":{"dialOut":{}},"platform":"","version":"","installed":false,"rev":1}`
	var h records.MachineRecord
	if err := json.Unmarshal([]byte(old), &h); err != nil || LinkOf(&h) != nil {
		t.Fatalf("%v %v", err, LinkOf(&h))
	}
	swift := `{"provider":"do-x1","workspace":"w","startWhenUsed":true,"stopWhenIdleMinutes":30,
		"schedule":{"at":"2026-10-16T09:00:00.000Z","workflow":"nightly"},"wokeFor":"2026-10-16T09:00:00Z","later":1}`
	h.Workspace = json.RawMessage(swift)
	link := LinkOf(&h)
	if link == nil || link.Schedule.Workflow != "nightly" || !link.WokeFor.Equal(*link.Schedule.At) {
		t.Fatalf("%+v", link)
	}
	data, _ := json.Marshal(link)
	if !strings.Contains(string(data), `"later":1`) || !strings.Contains(string(data), `"at":"2026-10-16T09:00:00.000Z"`) {
		t.Errorf("%s", data)
	}
}

func TestOverlayAndOfflineRefusal(t *testing.T) {
	ws := &MachineWorkspace{HostState: new("stopped")}
	if Overlay(map[string]any{"state": "offline"}, false, ws)["state"] != "stopped" {
		t.Error("not laid over")
	}
	if Overlay(map[string]any{"state": "online"}, true, ws)["state"] != "online" {
		t.Error("laid over an online host")
	}
	if Overlay(map[string]any{"state": "online"}, true, &MachineWorkspace{HostState: new("stopping")})["state"] != "stopping" {
		t.Error("stopping not shown")
	}
	if OfflineRefusal(ws).Message != "That machine is stopped. Start it to reach it." || OfflineRefusal(nil).Message != "That machine is offline." {
		t.Error("refusal words")
	}
}

func TestProviderIDsAndWords(t *testing.T) {
	id := MakeProviderID("Digital Ocean!")
	if !strings.HasPrefix(id, "digital-ocean-") || len(id) != len("digital-ocean-")+4 {
		t.Errorf("%s", id)
	}
	if !strings.HasPrefix(MakeProviderID("ÄÖ"), "provider-") {
		t.Error("an empty slug")
	}
	if minuteWords(60) != "1 hour" || minuteWords(120) != "2 hours" || minuteWords(1) != "1 minute" || minuteWords(30) != "30 minutes" {
		t.Error("minute words")
	}
	if andList([]string{"a", "b", "c"}) != "a, b and c" || orList([]string{"a", "b", "c"}) != "a, b or c" {
		t.Error("lists")
	}
	if !MayBe(&MachineInfo{Name: "devstack-d7539e59"}, "cws.devstack-d7539e59") || MayBe(&MachineInfo{Name: "dev"}, "devstack") {
		t.Error("mayBe")
	}
}

// Making workspaces (#691 US5). Ports MakingWorkspacesTests.swift.

func (h *harness) create(name string, clones []string) (ProviderCreated, error) {
	provider := h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary)[0].ID
	out, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name, Options: jsonValue(map[string]any{"size": "big"}), Clones: clones})
	if err != nil {
		return ProviderCreated{}, err
	}
	return out.(ProviderCreated), nil
}

func TestTheFormComesFromTheProvidersOptions(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	options := h.must(MethodProvidersOptions, map[string]string{"id": id}).(ProviderOptions)
	if get(get(get(valueOf(options.Schema), "properties"), "size"), "title") != "Size" {
		t.Errorf("%s", options.Schema)
	}
}

func TestAWorkspaceThatInstallsOnFirstBootJoinsAndIsLinked(t *testing.T) {
	h := newHarness(t)
	h.add()
	made, err := h.create("build-2", nil)
	if err != nil || !made.Joining || made.Workspace.ID != "ws-build-2" {
		t.Fatalf("%v %+v", err, made)
	}
	if len(h.provider.firstBoots) != 1 || !strings.HasSuffix(h.provider.firstBoots[0], "sh -s -- 'agents-control:2:h:secret' 'build-2'") {
		t.Errorf("%v", h.provider.firstBoots)
	}
	h.enroll("build002", "build-2")
	if !eventually(t, func() bool { l := LinkOf(h.records.Host("build002")); return l != nil && l.Workspace == "ws-build-2" }) {
		t.Error("not linked")
	}
}

// #6581: a machine the control plane made, which joined with the code its first boot was
// given, is linked to its workspace although its host key is new to the control plane. The
// link keeps no key then, as for a key that can't be fetched: the key is checked when ssh is
// first needed. Before, the link asked a person to trust the key, nothing showed the ask, and
// the droplet stayed "running — not a host".
func TestAMadeMachineWhoseHostKeyIsNewIsLinkedAsItJoins(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.hostKey = func(string, string, string) (string, string, error) { return "", "SHA256:made", nil }
	})
	h.add()
	made, err := h.create("machine-38", nil)
	if err != nil || !made.Joining {
		t.Fatalf("%v %+v", err, made)
	}
	h.enroll("ttbq3gqg", "machine-38")
	if !eventually(t, func() bool {
		l := LinkOf(h.records.Host("ttbq3gqg"))
		return l != nil && l.Workspace == "ws-machine-38"
	}) {
		t.Fatal("not linked")
	}
	if link := LinkOf(h.records.Host("ttbq3gqg")); link.KnownHosts != "" {
		t.Errorf("a key nobody trusted was kept: %+v", link)
	}
}

// A make the control plane waits for says so to every client, and one it gave up on says
// so with a reason, until Delete deletes the workspace at the provider (#4610).
func TestAMadeMachineThatNeverJoinsIsSaidAndCanBeDeleted(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) { o.timing.GiveUp = 300 * time.Millisecond })
	id := h.add()
	made, err := h.create("build-3", nil)
	if err != nil || !made.Joining {
		t.Fatalf("%v %+v", err, made)
	}
	listed := func() *MachineInfo {
		for _, s := range h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary) {
			for _, w := range s.Workspaces {
				if w.ID == "ws-build-3" {
					return &w
				}
			}
		}
		return nil
	}
	// While the control plane waits, the row says Making….
	if w := listed(); w == nil || !deref(w.Joining) || w.NotJoined != nil {
		t.Fatalf("%+v", w)
	}
	if !eventually(t, func() bool { w := listed(); return w != nil && w.NotJoined != nil }) {
		t.Fatal("never given up")
	}
	w := listed()
	if deref(w.Joining) || !strings.Contains(*w.NotJoined, "the join code expired") {
		t.Errorf("%+v", w)
	}
	// Delete on its row: the provider deletes it, and it is gone from the list.
	h.must(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "ws-build-3"})
	h.provider.mu.Lock()
	deleted := append([]string{}, h.provider.deleted...)
	h.provider.mu.Unlock()
	if !reflect.DeepEqual(deleted, []string{"ws-build-3"}) || listed() != nil {
		t.Errorf("deleted %v, listed %+v", deleted, listed())
	}
}

// Delete on a made machine's row takes the row away at once, also when the provider's
// next list still has the workspace, and a second Delete is done, not "There is no
// workspace" (#6079).
func TestADeletedWorkspaceLeavesItsRowAtOnceAndASecondDeleteIsDone(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	if _, err := h.create("build-4", nil); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	h.provider.slowDelete = true
	h.provider.mu.Unlock()
	listed := func() bool {
		for _, s := range h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary) {
			for _, w := range s.Workspaces {
				if w.ID == "ws-build-4" {
					return true
				}
			}
		}
		return false
	}
	// The Refresh just after the Delete gets the list that still has it.
	h.must(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "ws-build-4"})
	if listed() {
		t.Fatal("the deleted workspace's row stayed")
	}
	// Delete again, as a person does when the row stays: the provider says it has none.
	if _, err := h.call(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "ws-build-4"}); err != nil {
		t.Fatalf("a second Delete failed: %v", err)
	}
	h.providers.Refresh(id)
	if listed() {
		t.Error("the deleted workspace came back")
	}
	// A Delete that fails while the provider still lists the workspace still fails.
	h.provider.mu.Lock()
	h.provider.failDelete = "The droplet is locked."
	h.provider.mu.Unlock()
	_, err := h.call(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "scratch-1"})
	if err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("%v", err)
	}
}

// A workspace a machine is linked to is not deleted by its row: Delete on the machine
// does that, with the machine's backup first (#4610).
func TestDeleteWorkspaceRefusesOneAMachineIsLinkedTo(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	_, err := h.call(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "agents-devbox"})
	if err == nil || !strings.Contains(err.Error(), "Delete the machine instead") {
		t.Fatalf("%v", err)
	}
}

// A host that joined with a code made for a workspace is linked to it, whatever name it
// joined with (#3871): a codespace's host joins with its own hostname.
func TestAHostThatJoinedForAWorkspaceIsLinkedToItWhateverItsName(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.enroll("host-1", "codespaces-d724f9")
	h.providers.LinkJoined("host-1", id, "machine-1", "")
	link := LinkOf(h.records.Host("host-1"))
	if link == nil || link.Provider != id || link.Workspace != "machine-1" {
		t.Fatalf("not linked: %+v", link)
	}
	// Joined again, a host already linked to it keeps its options.
	h.must(MethodHostsSetOptions, map[string]any{"host": "host-1", "startWhenUsed": false})
	h.providers.LinkJoined("host-1", id, "machine-1", "")
	if l := LinkOf(h.records.Host("host-1")); l == nil || l.StartWhenUsed == nil || *l.StartWhenUsed {
		t.Errorf("options not kept: %+v", l)
	}
}

func TestANewWorkspaceKeepsPullsBeforeStartingTheMachine(t *testing.T) {
	h := newHarness(t)
	h.add()
	urls := []string{"https://github.com/alexec/one.git", "github.com:alexec/two.git"}
	var kept []string
	h.providers.hooks.KeepPulls = func(host, person string, projects, clones []string) error {
		if host != "h-made" || person != h.caller.Person || !reflect.DeepEqual(projects, []string{"prj-one"}) {
			t.Fatalf("%s %s %v", host, person, projects)
		}
		kept = clones
		return nil
	}
	_, err := h.call(MethodProvidersCreate, ProviderCreate{Name: new("build-4"), Projects: []string{"prj-one"}, Clones: urls})
	must(t, err)
	if !reflect.DeepEqual(kept, urls) {
		t.Fatalf("clones: %v", kept)
	}
	if _, err := h.create("build-5", []string{"https://user:password@example.com/one"}); err == nil {
		t.Fatal("accepted a clone address with credentials")
	}
}

// New Machine with no questions (#3972).

func (h *harness) createNameless() (ProviderCreated, error) {
	out, err := h.call(MethodProvidersCreate, ProviderCreate{})
	if err != nil {
		return ProviderCreated{}, err
	}
	return out.(ProviderCreated), nil
}

func TestAMakeWithNoNameOrOptionsTakesMachineNAndTheDefaults(t *testing.T) {
	h := newHarness(t)
	h.add()
	made, err := h.createNameless()
	if err != nil || made.Workspace.Name != "machine-1" {
		t.Fatalf("%v %+v", err, made)
	}
	if got := h.provider.madeWith[0]; !reflect.DeepEqual(got, map[string]any{"size": "small"}) {
		t.Errorf("the first choice of each field: %v", got)
	}
	// A name the provider has already is skipped, and a number is never used again.
	h.provider.mu.Lock()
	h.provider.workspaces = append(h.provider.workspaces, MachineInfo{ID: "ws-machine-3", Name: "machine-3", State: "running"})
	h.provider.mu.Unlock()
	h.providers.Refresh("")
	for _, want := range []string{"machine-2", "machine-4"} {
		if made, err := h.createNameless(); err != nil || made.Workspace.Name != want {
			t.Fatalf("want %s: %v %+v", want, err, made)
		}
	}
	h.provider.mu.Lock()
	h.provider.workspaces = nil
	h.provider.mu.Unlock()
	h.providers.Refresh("")
	if made, err := h.createNameless(); err != nil || made.Workspace.Name != "machine-5" {
		t.Fatalf("%v %+v", err, made)
	}
}

func TestAMakeWithNoProviderTakesTheFirstOneAdded(t *testing.T) {
	h := newHarness(t)
	first := h.add()
	time.Sleep(2 * time.Millisecond)
	h.must(MethodProvidersAdd, map[string]any{"name": "Alpha", "kind": "commands",
		"commands": map[string]any{"preset": "doctl", "tag": "alpha"}, "secrets": map[string]string{"DIGITALOCEAN_TOKEN": "hunter2"}})
	if got := h.providers.defaultProvider(""); got != first {
		t.Fatalf("default %s, want %s", got, first)
	}
	held, _ := h.providers.record(first)
	if held.AddedAt == nil {
		t.Fatal("no addedAt")
	}
}

func TestAMakeThatFailsStaysAsAFailedRow(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.provider.mu.Lock()
	h.provider.failCreate = "The droplet limit is reached."
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err == nil || !strings.Contains(err.Error(), "droplet limit") {
		t.Fatalf("%v", err)
	}
	providers := h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary)
	var failed *MachineInfo
	for _, w := range providers[0].Workspaces {
		if w.State == "failed" {
			failed = &w
		}
	}
	if failed == nil || failed.Name != "machine-1" || deref(failed.Reason) != "The droplet limit is reached." {
		t.Fatalf("%+v", providers[0].Workspaces)
	}
	// It is its maker's alone.
	if owner, ok := h.providers.failedOwner(string(providers[0].ID), failed.ID); !ok || owner != "" {
		t.Errorf("%q %v", owner, ok)
	}
	// An agent's list_machines says why too (#4706).
	var said *AgentWorkspace
	for _, w := range h.providers.forAgent("", true).Providers[0].Workspaces {
		if w.State == "failed" {
			said = &w
		}
	}
	if said == nil || deref(said.Reason) != "The droplet limit is reached." {
		t.Errorf("%+v", said)
	}
}

// #5765: New Machine keeps step 1 of the made machine's set-up under the host id it joins as,
// running while the provider makes it, then done (with step 2 running while it boots), or
// failed with the provider's words.
func TestAMakeSaysTheFirstSetUpSteps(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.provider.mu.Lock()
	h.provider.firstBootRuns = true
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	want := []string{"h-made create running", "h-made create done", "h-made join running"}
	if got := h.madeSteps(); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	// An agent's list carries the set-up too, for the lifecycle watcher (#8710).
	var setup *wire.MachineSetup
	for _, w := range h.providers.forAgent("", false).Providers[0].Workspaces {
		if w.Setup != nil {
			setup = w.Setup
		}
	}
	if setup == nil || len(setup.Steps) == 0 || setup.Steps[len(setup.Steps)-1].ID != wire.MachineSetupStepIDJoin {
		t.Errorf("an agent's list: set-up %+v", setup)
	}

	h = newHarness(t)
	h.add()
	h.provider.mu.Lock()
	h.provider.failCreate = "The droplet limit is reached."
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err == nil {
		t.Fatal("the make failed")
	}
	want = []string{"h-made create running", "h-made create failed"}
	if got := h.madeSteps(); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	h.setupMu.Lock()
	last := h.setupSteps[1].report
	h.setupMu.Unlock()
	if last.Error == nil || !strings.Contains(*last.Error, "droplet limit") {
		t.Errorf("the provider's words: %+v", last)
	}
}

// #6073: while the provider makes it, the provider's row has the machine being made with its
// set-up, for a client that opens late; step 1 is done with the provider's own words; and once
// the provider lists it running, step 2 says so, on the joining row, until it joins.
func TestAMakeShowsItsStepsOnItsRowUntilItJoins(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.provider.mu.Lock()
	h.provider.firstBootRuns = true
	h.provider.createTakes = 300 * time.Millisecond
	h.provider.said = []string{"Made an ssh key for Dragon Rider and added it to your DigitalOcean account.",
		"Made droplet machine-1 in San Francisco 3: 2 vCPUs · 4 GB · 80 GB disk · $24/month."}
	h.provider.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := h.createNameless(); done <- err }()
	making := within5s(func() *MachineInfo {
		if r := h.workspaceRow(id, "machine-1"); r != nil && r.Setup != nil {
			return r
		}
		return nil
	})
	if making == nil || making.ID != "making-machine-1" || making.Joining == nil || !*making.Joining ||
		making.Setup.Steps[0].ID != wire.MachineSetupStepIDCreate || making.Setup.Steps[0].State != wire.MachineSetupStateRunning {
		t.Fatalf("while it is made: %+v", making)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if made := h.stepDetail(wire.MachineSetupStepIDCreate, wire.MachineSetupStateDone, ""); made != strings.Join(h.provider.said, " ") {
		t.Errorf("step 1 says %q", made)
	}
	if joining := h.workspaceRow(id, "machine-1"); joining == nil || joining.ID != "ws-machine-1" || joining.Setup == nil {
		t.Fatalf("joining: %+v", joining)
	}
	// It boots: the provider lists it running.
	h.provider.mu.Lock()
	for i := range h.provider.workspaces {
		if h.provider.workspaces[i].ID == "ws-machine-1" {
			h.provider.workspaces[i].State = "running"
		}
	}
	h.provider.mu.Unlock()
	h.providers.Refresh(id)
	started := within5s(func() *string {
		if d := h.stepDetail(wire.MachineSetupStepIDJoin, wire.MachineSetupStateRunning, "Started"); d != "" {
			return &d
		}
		return nil
	})
	if started == nil || *started != "Started machine-1; installing Dragon Rider on it, then it joins" {
		t.Errorf("step 2 says %v", started)
	}
}

// within5s is what look gives within 5 seconds, or nil.
func within5s[T any](look func() *T) *T {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if v := look(); v != nil {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// workspaceRow is a provider's row for the workspace named so, or nil.
func (h *harness) workspaceRow(provider, name string) *MachineInfo {
	ss := h.providers.Summaries()
	for i := range ss {
		s := &ss[i]
		if string(s.ID) != provider {
			continue
		}
		for i := range s.Workspaces {
			w := &s.Workspaces[i]
			if w.Name == name {
				return w
			}
		}
	}
	return nil
}

// stepDetail is the last words said for a step in that state that start with prefix.
func (h *harness) stepDetail(step wire.MachineSetupStepID, state wire.MachineSetupState, prefix string) string {
	h.setupMu.Lock()
	defer h.setupMu.Unlock()
	out := ""
	for _, s := range h.setupSteps {
		if s.report.Step == step && s.report.State == state && strings.HasPrefix(deref(s.report.Detail), prefix) {
			out = deref(s.report.Detail)
		}
	}
	return out
}

// Seven New Machine presses in one second (#4706) reach the provider one at a time: all
// seven sent at once failed within 3 s at GitHub. Each still makes its own machine-N.
func TestMakesOnOneProviderGoOneAtATime(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.provider.mu.Lock()
	h.provider.createTakes = 20 * time.Millisecond
	h.provider.mu.Unlock()
	var wg sync.WaitGroup
	names := make(chan string, 7)
	for range 7 {
		wg.Go(func() {
			made, err := h.createNameless()
			if err != nil {
				t.Error(err)
				return
			}
			names <- made.Workspace.Name
		})
	}
	wg.Wait()
	close(names)
	seen := map[string]bool{}
	for name := range names {
		seen[name] = true
	}
	if len(seen) != 7 {
		t.Errorf("seven names, got %v", seen)
	}
	h.provider.mu.Lock()
	defer h.provider.mu.Unlock()
	if h.provider.mostMaking != 1 {
		t.Errorf("%d makes at the provider at once, want 1", h.provider.mostMaking)
	}
}

// A failed make's row and its reason are kept in the store, so a restart or a redeploy
// keeps them (#4747), still at most keptFailedMakes; removing the provider forgets them.
func TestAFailedMakeIsThereAfterARestart(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.provider.mu.Lock()
	h.provider.failCreate = "The droplet limit is reached."
	h.provider.mu.Unlock()
	for range keptFailedMakes + 2 {
		if _, err := h.createNameless(); err == nil {
			t.Fatal("the make did not fail")
		}
	}
	again := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods,
		Timing: quickTiming(),
		Hooks:  Hooks{Connect: func(ProviderRecord, map[string]string) (Provider, error) { return h.provider, nil }}})
	again.Start()
	defer again.Stop()
	var names []string
	for _, w := range again.Summaries()[0].Workspaces {
		if w.State == "failed" {
			if deref(w.Reason) != "The droplet limit is reached." {
				t.Errorf("reason %q", deref(w.Reason))
			}
			names = append(names, w.Name)
		}
	}
	if want := []string{"machine-3", "machine-4", "machine-5", "machine-6", "machine-7"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("failed rows %v, want %v", names, want)
	}
	if owner, ok := again.failedOwner(id, "failed-machine-7"); !ok || owner != "" {
		t.Errorf("%q %v", owner, ok)
	}
	// A long reason is cut, and an old row is not shown until the sweep deletes it (#6971).
	again.failed(id, "machine-8", "", strings.Repeat("é", failedReasonMost))
	rows := again.failedMakes[id]
	if got := deref(rows[len(rows)-1].info.Reason); len(got) > failedReasonMost || !strings.HasSuffix(got, "é…") {
		t.Errorf("a reason of %d bytes", len(got))
	}
	again.showFailed(id, []keptFailedMake{{Name: "old", At: new(time.Now().Add(-failedMakesKept))}, {Name: "undated"}})
	if rows := again.failedMakes[id]; len(rows) != 1 || rows[0].info.Name != "undated" || rows[0].old(time.Now()) ||
		!rows[0].old(time.Now().Add(failedMakesKept)) {
		t.Errorf("rows %+v", rows)
	}
	if err := again.remove(id); err != nil {
		t.Fatal(err)
	}
	if object, _ := h.store.Get(context.Background(), failedMakesKey(id)); object != nil {
		t.Errorf("the failed makes are still kept: %s", object.Data)
	}
}

// A make that fails after the person's yes and before its provider is asked keeps a failed
// row that says why (#7511), as one the provider refused does: it never just ends.
func TestAMakeThatFailsBeforeTheProviderKeepsAFailedRow(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.providers.hooks.HostCommand = func(string, bool) (string, string, time.Time, error) {
		return "", "", time.Time{}, errors.New("no host code could be made")
	}
	if _, err := h.createNameless(); err == nil {
		t.Fatal("the make did not fail")
	}
	var failed []MachineInfo
	for _, w := range h.providers.Summaries()[0].Workspaces {
		if w.State == "failed" {
			failed = append(failed, w)
		}
	}
	if len(failed) != 1 || failed[0].Name != "machine-1" || deref(failed[0].Reason) != "no host code could be made" {
		t.Fatalf("failed rows %+v", failed)
	}
}

// The last-used provider and options, and Make Default (#3979).

func defaultOf(t *testing.T, h *harness) string {
	t.Helper()
	chosen := ""
	ps := h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary)
	for i := range ps {
		p := &ps[i]
		if deref(p.Default) {
			if chosen != "" {
				t.Fatalf("two defaults: %s and %s", chosen, p.ID)
			}
			chosen = string(p.ID)
		}
	}
	return chosen
}

func TestNewMachineTakesTheOptionsUsedLastOnItsProvider(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	provider := wire.ProviderID(id)
	name := "big-1"
	if _, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name,
		Options: wire.JSONValue(rawOf(map[string]any{"size": "big"}))}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith[1]; !reflect.DeepEqual(got, map[string]any{"size": "big"}) {
		t.Errorf("the options used last: %v", got)
	}
}

// A make with no options makes what New Machine's form shows (#6686): the person's choices
// over the form's defaults of now. A make that took the defaults keeps no choice, so a
// default that changes later (#6615's size) is the next make's, and a kept choice the form
// no longer offers gives way to its default.
func TestAMakeWithNoOptionsTakesTheFormsDefaultsOfNow(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	formWith := func(region, size string) string {
		return `{"type": "object", "properties": {
			"region": {"type": "string", "enum": ["nyc3", "sfo2"], "default": "` + region + `"},
			"size": {"type": "string", "enum": ["s-1vcpu-1gb", "s-2vcpu-4gb"], "default": "` + size + `"}}}`
	}
	h.provider.mu.Lock()
	h.provider.form = formWith("nyc3", "s-1vcpu-1gb")
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	// The form changes its defaults, as #6615 did and as the account's nearest region does.
	h.provider.mu.Lock()
	h.provider.form = formWith("sfo2", "s-2vcpu-4gb")
	h.provider.mu.Unlock()
	want := map[string]any{"region": "sfo2", "size": "s-2vcpu-4gb"}
	if got := valueOf(h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions).Values); !reflect.DeepEqual(got, want) {
		t.Errorf("the form shows %v", got)
	}
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith[1]; !reflect.DeepEqual(got, want) {
		t.Errorf("a make with no options made %v, the form shows %v", got, want)
	}
	// What the person chose is kept, and only that: the region, not the default size.
	provider := wire.ProviderID(id)
	name := "east-1"
	if _, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name,
		Options: wire.JSONValue(rawOf(map[string]any{"region": "nyc3", "size": "s-2vcpu-4gb"}))}); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	h.provider.form = formWith("sfo2", "s-1vcpu-1gb")
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith[3]; !reflect.DeepEqual(got, map[string]any{"region": "nyc3", "size": "s-1vcpu-1gb"}) {
		t.Errorf("the region chosen over the size of now: %v", got)
	}
	// A kept choice the form no longer offers gives way to its default.
	h.provider.mu.Lock()
	h.provider.form = `{"type": "object", "properties": {"region": {"type": "string", "enum": ["sfo2"], "default": "sfo2"}}}`
	h.provider.mu.Unlock()
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith[4]; !reflect.DeepEqual(got, map[string]any{"region": "sfo2"}) {
		t.Errorf("a region no longer offered: %v", got)
	}
}

// The options kept before #6686 held the defaults as if chosen: they are not read.
func TestOptionsKeptBeforeTheChoicesAreNotRead(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	old, _ := json.Marshal(map[string]any{"next": 2, "default": id,
		"options": map[string]any{id: map[string]any{"size": "big"}}})
	if _, err := h.store.Put(context.Background(), machineNamesKey(""), old, store.Absent); err != nil {
		t.Fatal(err)
	}
	if _, err := h.createNameless(); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith[0]; !reflect.DeepEqual(got, map[string]any{"size": "small"}) {
		t.Errorf("the form's default, not the old kept options: %v", got)
	}
}

// A person's record is 64 KiB at most (#6759): choices past that are not kept, nor are a
// gone provider's, and the counter goes on.
func TestMachineNamesAreBounded(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	old, _ := json.Marshal(map[string]any{"next": 2, "chosen": map[string]any{"GONE": map[string]any{"size": "big"}}})
	if _, err := h.store.Put(context.Background(), machineNamesKey(""), old, store.Absent); err != nil {
		t.Fatal(err)
	}
	h.must(MethodProvidersCreate, map[string]any{"id": id, "options": map[string]any{"size": strings.Repeat("x", machineNamesMost)}})
	object, err := h.store.Get(context.Background(), machineNamesKey(""))
	if err != nil || object == nil || len(object.Data) > machineNamesMost {
		t.Fatalf("%v %v", object, err)
	}
	var kept machineNames
	if err := json.Unmarshal(object.Data, &kept); err != nil || kept.Next != 3 || kept.Default != id || len(kept.Chosen) != 0 {
		t.Fatalf("%+v %v", kept, err)
	}
}

// The New Machine sheet starts with what New Machine would make (#4634).
func TestTheFormSaysWhatNewMachineWouldMake(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	form := h.must(MethodProvidersOptions, map[string]any{}).(ProviderOptions)
	if string(deref(form.ID)) != id || deref(form.Name) != "machine-1" {
		t.Fatalf("with no id, the default provider and machine-1: %+v", form)
	}
	if got := valueOf(form.Values); !reflect.DeepEqual(got, map[string]any{"size": "small"}) {
		t.Errorf("the first choice of each field: %v", got)
	}
	// Asking again keeps no name.
	if again := h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions); deref(again.Name) != "machine-1" {
		t.Errorf("a second ask: %v", deref(again.Name))
	}
	// The sheet makes with the name it was given; the counter goes past it, and the options
	// used are the next form's values.
	provider := wire.ProviderID(id)
	name := "machine-1"
	if _, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name,
		Options: wire.JSONValue(rawOf(map[string]any{"size": "big", "gone": "x"}))}); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	h.provider.workspaces = nil
	h.provider.mu.Unlock()
	h.providers.Refresh("")
	form = h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions)
	if deref(form.Name) != "machine-2" {
		t.Errorf("after machine-1 was made: %v", deref(form.Name))
	}
	if got := valueOf(form.Values); !reflect.DeepEqual(got, map[string]any{"size": "big"}) {
		t.Errorf("the options used last, only the form's fields: %v", got)
	}
}

func TestMakeDefaultAndTheLastMakeChooseNewMachinesProvider(t *testing.T) {
	h := newHarness(t)
	first := h.add()
	time.Sleep(2 * time.Millisecond)
	second := string(h.must(MethodProvidersAdd, map[string]any{"name": "Alpha", "kind": "commands",
		"commands": map[string]any{"preset": "doctl", "tag": "alpha"}, "secrets": map[string]string{"DIGITALOCEAN_TOKEN": "hunter2"}}).(ProviderSummary).ID)
	h.providers.Refresh("")
	if got := defaultOf(t, h); got != first {
		t.Fatalf("default %s, want the first added %s", got, first)
	}
	h.must(MethodProvidersMakeDefault, map[string]any{"id": second})
	if got := defaultOf(t, h); got != second {
		t.Fatalf("default %s after Make Default, want %s", got, second)
	}
	// A make on another provider makes it the one New Machine uses.
	provider := wire.ProviderID(first)
	name := "on-first"
	if _, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name}); err != nil {
		t.Fatal(err)
	}
	if got := defaultOf(t, h); got != first {
		t.Fatalf("default %s after a make, want %s", got, first)
	}
	if _, err := h.call(MethodProvidersMakeDefault, map[string]any{"id": "no-such"}); err == nil {
		t.Error("no such provider was made the default")
	}
}

// A machine from a repository (#1809).

func (h *harness) createFrom(name, repository string, clones []string) (ProviderCreated, error) {
	provider := h.must(MethodProvidersList, nil).(map[string]any)["providers"].([]ProviderSummary)[0].ID
	out, err := h.call(MethodProvidersCreate, ProviderCreate{ID: &provider, Name: &name, Clones: clones, Repository: &repository})
	if err != nil {
		return ProviderCreated{}, err
	}
	return out.(ProviderCreated), nil
}

func TestAMachineFromARepositoryKeepsItFirstInItsPullList(t *testing.T) {
	h := newHarness(t)
	h.add()
	var got []string
	h.providers.hooks.KeepPulls = func(_, _ string, _, clones []string) error {
		got = clones
		return nil
	}
	_, err := h.createFrom("agents-1", " https://github.com/alexec/agents.git ", []string{"https://github.com/alexec/two"})
	must(t, err)
	if !reflect.DeepEqual(got, []string{"https://github.com/alexec/agents.git", "https://github.com/alexec/two"}) {
		t.Errorf("%v", got)
	}
}

func TestAProviderThatMakesItFromTheRepositoryIsGivenOwnerAndName(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.provider.fromRepository = true
	h.provider.firstBootRuns = false
	if _, err := h.createFrom("agents-2", "https://github.com/alexec/agents", nil); err != nil {
		t.Fatal(err)
	}
	if got := h.provider.madeWith; len(got) != 1 || !reflect.DeepEqual(got[0], map[string]any{"repository": "alexec/agents"}) {
		t.Errorf("%v", got)
	}
}

func TestARepositoryIsAnHTTPSAddress(t *testing.T) {
	h := newHarness(t)
	h.add()
	for _, bad := range []string{"git@github.com:alexec/agents.git", "http://github.com/alexec/agents", "https://github.com/agents",
		"https://token@github.com/alexec/agents"} {
		if _, err := h.createFrom("agents-3", bad, nil); err == nil {
			t.Errorf("took %s", bad)
		}
	}
	if len(h.provider.firstBoots) != 0 {
		t.Error("asked the provider")
	}
}

func TestOneThatCantRunTheFirstBootIsLeftToAddOverSSH(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.provider.firstBootRuns = false
	made, err := h.create("build-3", nil)
	if err != nil || made.Joining || deref(made.Workspace.SSH) != "root@10.0.0.9" {
		t.Fatalf("%v %+v", err, made)
	}
}

func TestANameAHostHasOrNoHostCouldHaveMakesNothing(t *testing.T) {
	h := newHarness(t)
	h.add()
	if _, err := h.create("devbox", nil); err == nil {
		t.Error("made devbox")
	}
	if _, err := h.create("two words", nil); err == nil {
		t.Error("made two words")
	}
	if len(h.provider.firstBoots) != 0 {
		t.Error("asked the provider")
	}
}

func TestDeleteWorkspaceTakesTheWorkspaceAndTheHost(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.must(MethodHostsDelete, map[string]string{"host": devbox})
	if !reflect.DeepEqual(h.provider.deleted, []string{"agents-devbox"}) || h.records.Host(devbox) != nil {
		t.Errorf("%v %v", h.provider.deleted, h.records.Host(devbox))
	}
}

// A machine is the only copy of its agents: one that is online backs up first, and is
// deleted once the backup is made (#1815). A backup that fails leaves it, and says why.
func TestDeleteWorkspaceBacksUpFirst(t *testing.T) {
	release := make(chan error)
	var asked atomic.Int32
	h := newHarness(t, func(o *harnessOptions) {
		o.backUp = func(host string, _ Caller) (bool, error) {
			asked.Add(1)
			return true, <-release
		}
	})
	h.link(h.add(), devbox, "agents-devbox")
	h.router.setOnline(devbox, true)
	h.must(MethodHostsDelete, map[string]string{"host": devbox})
	r := h.row(devbox)
	if r.Workspace == nil || deref(r.Workspace.HostState) != "stopping" || deref(r.Workspace.Phase) != "backing up" || r.Workspace.CanStart || r.Workspace.CanStop {
		t.Fatalf("while it backs up: %+v", r.Workspace)
	}
	if h.providers.Asleep(devbox) {
		t.Error("asleep while its backup goes over its link")
	}
	if _, err := h.call(MethodHostsStart, map[string]string{"host": devbox}); err == nil {
		t.Error("started while it is backed up to be deleted")
	}
	release <- errors.New("the store is full")
	h.waitFor("online", devbox, 5, func(r row) bool { return deref(r.Workspace.Problem) != "" })
	if p := deref(h.row(devbox).Workspace.Problem); !strings.HasPrefix(p, "Couldn’t back up devbox, so it wasn’t deleted: ") {
		t.Fatalf("problem %q", p)
	}
	if h.records.Host(devbox) == nil {
		t.Fatal("deleted after its backup failed")
	}
	h.must(MethodHostsDelete, map[string]string{"host": devbox})
	release <- nil
	deadline := time.Now().Add(5 * time.Second)
	for h.records.Host(devbox) != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.records.Host(devbox) != nil || asked.Load() != 2 {
		t.Fatalf("not deleted after its backup; asked %d", asked.Load())
	}
}

func TestAnOfflineHostIsDeletedWithNoBackup(t *testing.T) {
	var asked atomic.Int32
	h := newHarness(t, func(o *harnessOptions) {
		o.backUp = func(string, Caller) (bool, error) { asked.Add(1); return true, nil }
	})
	h.link(h.add(), devbox, "agents-devbox")
	h.must(MethodHostsDelete, map[string]string{"host": devbox})
	if h.records.Host(devbox) != nil || asked.Load() != 0 {
		t.Fatalf("asked %d", asked.Load())
	}
}

func TestAnUnlinkedHostHasNoWorkspaceToDelete(t *testing.T) {
	h := newHarness(t)
	h.add()
	if _, err := h.call(MethodHostsDelete, map[string]string{"host": devbox}); err == nil || len(h.provider.deleted) != 0 {
		t.Error("deleted")
	}
}

// Agents' workspace tools (#691 US6). Ports AgentWorkspaceToolsTests.swift.

func (h *harness) agentCall(method string, params any) (any, error) {
	return h.providers.HostSaid(other, MethodHostMachines, rawOf(MachineWorkspaceCall{Agent: "Claude (fix-login)", Method: method,
		Params: rawOf(params)}))
}

func TestAnAgentSeesWorkspacesAndTheirHostsAndNoSecret(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	answer, err := h.agentCall(MethodWorkspacesAgent, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	listed := answer.(AgentMachines)
	p := listed.Providers[0]
	if p.Name != "DigitalOcean" || !p.CanMake || p.Options == nil {
		t.Errorf("%+v", p)
	}
	for _, w := range p.Workspaces {
		if w.ID == "agents-devbox" && (deref(w.Host) != "devbox" || deref(w.HostState) != "stopped") {
			t.Errorf("%+v", w)
		}
	}
	text := string(rawOf(answer))
	if strings.Contains(text, "hunter2") || strings.Contains(text, "DIGITALOCEAN_TOKEN") {
		t.Error("a secret")
	}
}

func TestAnAgentStartsAHostByItsName(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	out, err := h.agentCall(MethodHostsStart, map[string]string{"host": "devbox"})
	if err != nil || out.(row).ID != devbox || out.(row).State != "starting" {
		t.Fatalf("%v %+v", err, out)
	}
	if _, err := h.agentCall(MethodHostsStart, map[string]string{"host": "nowhere"}); failureOf(err) == nil {
		t.Error("started nowhere")
	}
}

func TestAnAgentMakesAtAProviderByItsName(t *testing.T) {
	h := newHarness(t)
	h.add()
	out, err := h.agentCall(MethodProvidersCreate, map[string]string{"id": "DigitalOcean", "name": "branch-build"})
	if err != nil || out.(ProviderCreated).Workspace.Name != "branch-build" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestAnAgentCantAskAnythingElse(t *testing.T) {
	h := newHarness(t)
	h.add()
	for _, method := range []string{MethodProvidersAdd, MethodProvidersRemove, "machines/remove", MethodProvidersList} {
		if _, err := h.agentCall(method, map[string]any{}); failureOf(err) == nil || failureOf(err).Code != CodeNotPermitted {
			t.Errorf("%s: %v", method, err)
		}
	}
}

// A stopped workspace is asleep, so its tunnel does not dial it and start it again (#864): from
// the stop until a start.
func TestAStoppedWorkspaceIsAsleepUntilAStart(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "scratch-1")
	h.router.setOnline(devbox, true)
	if h.providers.Asleep(devbox) {
		t.Error("a running one is asleep")
	}
	h.must(MethodHostsStop, MachineStop{Host: devbox})
	if !h.providers.Asleep(devbox) {
		t.Error("not asleep while it stops")
	}
	h.router.setOnline(devbox, false)
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	if !h.providers.Asleep(devbox) {
		t.Error("not asleep once stopped")
	}
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	if h.providers.Asleep(devbox) {
		t.Error("asleep while it starts")
	}
	if h.providers.Asleep("nobody") {
		t.Error("a host with no link is asleep")
	}
}

// A removed person's started machine is deleted through its provider, with no backup
// (FR-029, #1763); the host's record is the remover's to take off.
func TestARemovedPersonsMachineIsDeletedThroughItsProvider(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	link := LinkOf(h.records.Host(devbox))
	if link == nil {
		t.Fatal("not linked")
	}
	if err := h.providers.DeleteForRemoval(link, "devbox", "sam"); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	deleted := slices.Clone(h.provider.deleted)
	h.provider.mu.Unlock()
	if !reflect.DeepEqual(deleted, []string{"agents-devbox"}) {
		t.Errorf("%v", deleted)
	}
}

// #1002, D13, FR-018: a suspended person's started machines are stopped through their
// provider, never deleted, and are not started while the suspension lasts.
func TestASuspendedPersonsMachinesAreStoppedNotDeleted(t *testing.T) {
	h := newHarness(t)
	suspended := false
	h.providers.hooks.OwnerOf = func(host string) string {
		switch host {
		case devbox:
			return "kim"
		case carrier:
			return ""
		}
		return "lee"
	}
	h.providers.hooks.Suspended = func(person string) bool { return suspended && person == "kim" }
	id := h.add()
	h.link(id, devbox, "scratch-1")
	h.router.setOnline(devbox, true)
	suspended = true
	h.providers.StopFor("kim", "suspension (Acme Okta)")
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	if _, stops := h.provider.count(); stops != 1 {
		t.Fatalf("stops %d", stops)
	}
	if h.records.Host(devbox) == nil || h.row(devbox).Workspace == nil {
		t.Fatal("the machine or its link went")
	}
	// Not started while suspended; by hand, for use, or again by StopFor.
	_, err := h.call(MethodHostsStart, map[string]string{"host": devbox})
	if f := failureOf(err); f == nil || f.Code != CodeProviderFailed {
		t.Fatalf("%v", err)
	}
	h.providers.StartForUse(devbox, "a kept prompt")
	h.providers.StopFor("kim", "suspension (Acme Okta)")
	if starts, stops := h.provider.count(); starts != 0 || stops != 1 {
		t.Fatalf("starts %d stops %d", starts, stops)
	}
	// Once it ends, the person starts it again by hand.
	suspended = false
	h.must(MethodHostsStart, map[string]string{"host": devbox})
}

// A member links only a workspace they are shown: one on none of the machines or on
// their own, never one on another person's machine, nor one not listed.
func TestAMemberCannotLinkAnotherPersonsWorkspace(t *testing.T) {
	h := newHarness(t)
	h.providers.hooks.IsAdmin = func(person string) bool { return person == "admin" }
	h.providers.hooks.InGroup = func(string, string) bool { return true }
	h.providers.hooks.OwnerOf = func(host string) string {
		switch host {
		case devbox:
			return "lee"
		case carrier:
			return "admin"
		}
		return "kim"
	}
	h.caller.Person = "admin"
	id := h.add()
	group := "crew"
	if err := h.providers.SetGroup(id, &group); err != nil {
		t.Fatal(err)
	}
	h.link(id, devbox, "scratch-1")

	h.caller.Person = "kim"
	for _, workspace := range []string{"scratch-1", "not-listed"} {
		_, err := h.call(MethodHostsLink, map[string]string{"host": other, "provider": id, "workspace": workspace})
		if f := failureOf(err); f == nil || f.Code != CodeInvalidParams {
			t.Fatalf("%s: %v", workspace, err)
		}
	}
	if link := LinkOf(h.records.Host(devbox)); link == nil || link.Workspace != "scratch-1" {
		t.Fatalf("lee's link moved: %+v", link)
	}
	if LinkOf(h.records.Host(other)) != nil {
		t.Fatal("kim's machine was linked")
	}
	h.link(id, other, "agents-devbox")
	if link := LinkOf(h.records.Host(other)); link == nil || link.Workspace != "agents-devbox" {
		t.Fatalf("%+v", link)
	}
}

// A codespace is reached through gh with its provider's token (#3347), which stays on the
// machine that carries the provider (#3398): its agentsd is started over ssh from there,
// and the control plane's own ssh start is not used. The token went to that machine once,
// and is in no record.
func TestACarriedCodespaceIsStartedOverSSHFromItsMachine(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "fuzzy-space", Name: "fuzzy", State: "running", SSH: new("cs.fuzzy-space.main")}}
	})
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Codespaces", "kind": "commands",
		"commands": map[string]any{"preset": "codespaces-api"}, "secrets": map[string]string{"GITHUB_TOKEN": "ghp_test"}})
	h.link(string(out.(ProviderSummary).ID), devbox, "fuzzy-space")
	if !eventually(t, func() bool { return len(sshAsks(h, "start")) == 1 }) {
		t.Fatalf("asks %v", h.router.asks())
	}
	start := sshAsks(h, "start")[0]
	if start.Provider != out.(ProviderSummary).ID || deref(start.Codespace) != "fuzzy-space" ||
		start.Destination != "cs.fuzzy-space.main" || deref(start.Name) != "devbox" {
		t.Errorf("%+v", start)
	}
	if got := h.ssh.all(); len(got) != 0 {
		t.Errorf("the control plane started it over ssh itself: %v", got)
	}
	kept := 0
	for _, a := range h.router.asks() {
		if a.host == carrier && a.method == wire.CallProvidersKeepSecrets.Name &&
			strings.Contains(string(a.params), "ghp_test") {
			kept++
		}
	}
	if kept != 1 {
		t.Errorf("the token went to its machine %d times", kept)
	}
	listed, _ := h.store.List(context.Background(), "")
	for _, key := range listed {
		object, _ := h.store.Get(context.Background(), key.Key)
		if strings.Contains(string(object.Data), "ghp_test") {
			t.Errorf("%s holds the token", key.Key)
		}
	}
}

// Add as Machine… on a carried codespace (#3497): the machine that carries its provider
// installs Agents in it, with a host code made here; the control plane's ssh is not used,
// and no token comes back. A host key to trust first is shown, and only the machine that
// runs an install says its progress.
func TestACarriedCodespaceIsInstalledFromItsMachine(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "fuzzy-space", Name: "fuzzy", State: "running", SSH: new("cs.fuzzy-space.main")}}
	})
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Codespaces", "kind": "commands",
		"commands": map[string]any{"preset": "codespaces-api"}, "secrets": map[string]string{"GITHUB_TOKEN": "ghp_test"}})
	id := out.(ProviderSummary).ID
	codes := 0
	code := func() (string, error) { codes++; return "agents-control:2:h:code", nil }
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		var ask wire.ProviderSSH
		must(t, json.Unmarshal(params, &ask))
		if ask.Op != "install" {
			return rawOf(wire.ProviderCarried{})
		}
		if deref(ask.Trust) != "SHA256:abc" {
			return rawOf(wire.ProviderCarried{Result: rawOf(SSHResult{NeedsTrust: new("SHA256:abc")})})
		}
		if _, err := h.providers.HostSaid(other, wire.NotifyMachineInstallProgress.Name, rawOf(wire.ControlInstallProgress{Name: "fuzzy", Step: "not-this"})); err != nil {
			t.Fatal(err)
		}
		if _, err := h.providers.HostSaid(carrier, wire.NotifyMachineInstallProgress.Name, rawOf(wire.ControlInstallProgress{Name: "fuzzy", Step: "setUp"})); err != nil {
			t.Fatal(err)
		}
		return rawOf(wire.ProviderCarried{Result: rawOf(SSHResult{})})
	}
	request := wire.MachineInstall{Destination: "cs.fuzzy-space.main", Name: new("fuzzy"), Provider: &id,
		Workspace: new("fuzzy-space")}
	answer, carried, err := h.providers.InstallCarried(&request, "", code)
	if !carried || err != nil || !reflect.DeepEqual(answer, map[string]any{"needsTrust": "SHA256:abc", "name": "fuzzy"}) {
		t.Fatalf("%v %v %v", answer, carried, err)
	}
	request.Trust = new("SHA256:abc")
	answer, _, err = h.providers.InstallCarried(&request, "", code)
	if err != nil || !reflect.DeepEqual(answer, map[string]any{"started": true, "name": "fuzzy", "tunnel": false}) {
		t.Fatalf("%v %v", answer, err)
	}
	installs := sshAsks(h, "install")
	if len(installs) != 2 || codes != 2 {
		t.Fatalf("%d asks, %d codes", len(installs), codes)
	}
	last := installs[1]
	if last.Provider != id || deref(last.Codespace) != "fuzzy-space" || last.Destination != "cs.fuzzy-space.main" ||
		deref(last.Name) != "fuzzy" || deref(last.HostCode) != "agents-control:2:h:code" || deref(last.Trust) != "SHA256:abc" {
		t.Errorf("%+v", last)
	}
	if got := h.ssh.all(); len(got) != 0 {
		t.Errorf("the control plane used its own ssh: %v", got)
	}
	if !h.router.heard(`"step":"connect"`) || !h.router.heard(`"step":"setUp"`) || h.router.heard("not-this") {
		t.Error("the install's progress was not said as it should be")
	}
	// After the install, a machine's progress is not said.
	if _, err := h.providers.HostSaid(carrier, wire.NotifyMachineInstallProgress.Name, rawOf(wire.ControlInstallProgress{Name: "fuzzy", Step: "late"})); err != nil {
		t.Fatal(err)
	}
	if h.router.heard("late") {
		t.Error("progress said with no install running")
	}
	// Another person's: refused, and its machine is not asked.
	if _, carried, err := h.providers.InstallCarried(&request, "kim", code); !carried || err == nil ||
		!strings.Contains(err.Error(), "isn’t yours") {
		t.Fatalf("%v %v", carried, err)
	}
	// A provider no machine carries, or no workspace named: installed as any server is.
	if _, carried, _ := h.providers.InstallCarried(&wire.MachineInstall{Destination: "cs.fuzzy-space.main"}, "", code); carried {
		t.Error("an install with no provider went to the carrying machine")
	}
	doctl := wire.ProviderID(h.add())
	if _, carried, _ := h.providers.InstallCarried(&wire.MachineInstall{Destination: "cs.fuzzy-space.main", Provider: &doctl,
		Workspace: new("fuzzy-space")}, "", code); carried {
		t.Error("a doctl workspace went to the carrying machine")
	}
}

// sshAsks is each providers/ssh asked of the carrying machine, with op.
func sshAsks(h *harness, op string) []wire.ProviderSSH {
	var out []wire.ProviderSSH
	for _, a := range h.router.asks() {
		var request wire.ProviderSSH
		if a.host == carrier && a.method == wire.CallProvidersSSH.Name && json.Unmarshal(a.params, &request) == nil &&
			request.Op == op {
			out = append(out, request)
		}
	}
	return out
}

// A coder-api provider says it needs coder for ssh only when this machine has no coder
// (#3367); a provider that reaches its machines without a CLI never says it, nor does a
// codespaces-api one, whose codespaces are reached from the machine that carries it (#3398).
func TestAProviderSaysItNeedsCoderOnlyWhenThisMachineHasNone(t *testing.T) {
	for _, has := range []bool{true, false} {
		h := newHarness(t, func(o *harnessOptions) { o.hasTool = func(name string) bool { return has && name == "coder" } })
		out := h.must(MethodProvidersAdd, map[string]any{"name": "Coder", "kind": "commands",
			"commands": map[string]any{"preset": "coder-api", "url": "https://coder.example"}, "secrets": map[string]string{"CODER_SESSION_TOKEN": "t"}})
		h.must(MethodProvidersAdd, map[string]any{"name": "Codespaces", "kind": "commands",
			"commands": map[string]any{"preset": "codespaces-api"}, "secrets": map[string]string{"GITHUB_TOKEN": "ghp_test"}})
		h.add()
		want := map[string]string{string(out.(ProviderSummary).ID): "coder"}
		if has {
			want = map[string]string{}
		}
		got := map[string]string{}
		for _, s := range h.providers.Summaries() {
			if s.SshToolMissing != nil {
				got[string(s.ID)] = *s.SshToolMissing
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("has gh %v: %v", has, got)
		}
	}
}

// A provider other than codespaces-api is started over ssh by the control plane, as
// before: only a codespace's token is on its machine.
func TestADoctlProviderIsStartedOverSSHByTheControlPlane(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.timing.SSHAfter = 0
		o.workspaces = []MachineInfo{{ID: "ws-1", Name: "ws-1", State: "stopped", SSH: new("cs.ws-1.main")}}
	})
	h.link(h.add(), devbox, "ws-1")
	h.must(MethodHostsStart, map[string]string{"host": devbox})
	if !eventually(t, func() bool { return len(h.ssh.all()) == 1 }) {
		t.Fatalf("ssh %v", h.ssh.all())
	}
	if got := sshAsks(h, "start"); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

// A codespace started from GitHub, not from Agents, has no host running: it has no systemd
// (#3348). A list that finds it running with its host offline starts the host over ssh,
// once each time it starts.
func TestARunningCodespaceWithItsHostOfflineIsStartedOverSSH(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "fuzzy-space", Name: "fuzzy", State: "running", SSH: new("cs.fuzzy-space.main")}}
	})
	out := h.must(MethodProvidersAdd, map[string]any{"name": "Codespaces", "kind": "commands",
		"commands": map[string]any{"preset": "codespaces-api"}, "secrets": map[string]string{"GITHUB_TOKEN": "ghp_test"}})
	id := string(out.(ProviderSummary).ID)
	h.link(id, devbox, "fuzzy-space")
	if !eventually(t, func() bool { return len(sshAsks(h, "start")) == 1 }) {
		t.Fatalf("ssh %v", sshAsks(h, "start"))
	}
	// Listed again, still running and offline: not tried again.
	h.providers.Refresh(id)
	time.Sleep(50 * time.Millisecond)
	if got := sshAsks(h, "start"); len(got) != 1 || got[0].Destination != "cs.fuzzy-space.main" {
		t.Fatalf("ssh %v", got)
	}
	// Stopped and started again from GitHub: tried again.
	h.provider.setStateLocked("fuzzy-space", "stopped")
	h.providers.Refresh(id)
	h.provider.setStateLocked("fuzzy-space", "running")
	h.providers.Refresh(id)
	if !eventually(t, func() bool { return len(sshAsks(h, "start")) == 2 }) {
		t.Fatalf("ssh %v", sshAsks(h, "start"))
	}
	// Online: nothing to start.
	h.router.setOnline(devbox, true)
	h.provider.setStateLocked("fuzzy-space", "stopped")
	h.providers.Refresh(id)
	h.provider.setStateLocked("fuzzy-space", "running")
	h.providers.Refresh(id)
	time.Sleep(50 * time.Millisecond)
	if got := sshAsks(h, "start"); len(got) != 2 {
		t.Fatalf("ssh %v", got)
	}
}

// A host that joined with the command was never reached over ssh, so its link asks to
// trust the workspace's host key, and keeps it for the ssh start (#3379).
func TestLinkingAHostNoInstallTrustedKeepsTheHostKeyTrustedThen(t *testing.T) {
	var asked []string
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "fuzzy-space", Name: "fuzzy", State: "stopped", SSH: new("cs.fuzzy-space.main")}}
		o.hostKey = func(host, destination, trust string) (string, string, error) {
			asked = append(asked, host+" "+destination+" "+trust)
			if trust != "SHA256:abc" {
				return "", "SHA256:abc", nil
			}
			return "cs.fuzzy-space.main ssh-ed25519 KEY\n", "", nil
		}
	})
	id := h.add()
	request := MachineLink{Host: wire.MachineRef(devbox), Provider: wire.ProviderID(id), Workspace: "fuzzy-space"}
	_, err := h.call(MethodHostsLink, request)
	var f *Failure
	if !errors.As(err, &f) || f.Code != CodeHostKeyToTrust || string(f.Data) != `{"fingerprint":"SHA256:abc"}` {
		t.Fatalf("%v", err)
	}
	if LinkOf(h.records.Host(devbox)) != nil {
		t.Fatal("linked before its key was trusted")
	}
	request.Trust = new("SHA256:abc")
	h.must(MethodHostsLink, request)
	link := LinkOf(h.records.Host(devbox))
	if link == nil || link.KnownHosts != "cs.fuzzy-space.main ssh-ed25519 KEY\n" {
		t.Fatalf("%+v", link)
	}
	// Linked again, to the same workspace: the key it keeps is not asked for again.
	h.link(id, devbox, "fuzzy-space")
	if link := LinkOf(h.records.Host(devbox)); link == nil || link.KnownHosts == "" {
		t.Fatalf("%+v", link)
	}
	if want := []string{devbox + " cs.fuzzy-space.main ", devbox + " cs.fuzzy-space.main SHA256:abc"}; !reflect.DeepEqual(asked, want) {
		t.Fatalf("%q", asked)
	}
}

// A key that can't be fetched (the workspace is stopped, say) does not stop the link.
func TestALinkWhoseHostKeyCannotBeFetchedKeepsNone(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.hostKey = func(string, string, string) (string, string, error) { return "", "", errors.New("no route") }
	})
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	if link := LinkOf(h.records.Host(devbox)); link == nil || link.KnownHosts != "" {
		t.Fatalf("%+v", link)
	}
}

// A workspace that starts its own host (systemd, a boot script) is left to do it.
func TestARunningWorkspaceThatStartsItsOwnHostIsNotStartedOverSSH(t *testing.T) {
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "ws-1", Name: "ws-1", State: "running", SSH: new("root@203.0.113.7")}}
	})
	h.link(h.add(), devbox, "ws-1")
	h.waitFor("offline", devbox, 5, func(r row) bool { return r.Workspace.WorkspaceState == "running" })
	time.Sleep(50 * time.Millisecond)
	if got := h.ssh.all(); len(got) != 0 {
		t.Fatalf("ssh %v", got)
	}
}

// Delete on a failed make's row takes the row away, also after a restart, and asks the
// provider for nothing: it never made the machine (#6078). Only its maker or an admin
// may.
func TestDeleteOnAFailedMakesRowForgetsIt(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	h.providers.hooks.IsAdmin = func(person string) bool { return person == "admin" }
	h.providers.hooks.InGroup = func(string, string) bool { return true }
	group := "crew"
	if err := h.providers.SetGroup(id, &group); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	h.provider.failCreate = "api.digitalocean.com answered 403"
	h.provider.mu.Unlock()
	h.caller.Person = "kim"
	for range 2 {
		if _, err := h.createNameless(); err == nil {
			t.Fatal("the make did not fail")
		}
	}
	failedNames := func(p *Providers) []string {
		var names []string
		for _, w := range p.Summaries()[0].Workspaces {
			if w.State == "failed" {
				names = append(names, w.Name)
			}
		}
		return names
	}
	if got := failedNames(h.providers); !reflect.DeepEqual(got, []string{"machine-1", "machine-2"}) {
		t.Fatalf("failed rows %v", got)
	}
	// Another member may not delete kim's row.
	h.caller.Person = "lee"
	_, err := h.call(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "failed-machine-1"})
	if f := failureOf(err); f == nil || f.Code != CodeNotPermitted {
		t.Fatalf("%v", err)
	}
	// Kim deletes one, an admin the other.
	h.caller.Person = "kim"
	h.must(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "failed-machine-1"})
	if got := failedNames(h.providers); !reflect.DeepEqual(got, []string{"machine-2"}) {
		t.Fatalf("failed rows %v", got)
	}
	h.caller.Person = "admin"
	h.must(MethodProvidersDeleteWorkspace, map[string]string{"id": id, "workspace": "failed-machine-2"})
	h.provider.mu.Lock()
	deleted := append([]string{}, h.provider.deleted...)
	h.provider.mu.Unlock()
	if len(deleted) != 0 {
		t.Errorf("the provider was asked to delete %v", deleted)
	}
	again := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods,
		Timing: quickTiming(),
		Hooks:  Hooks{Connect: func(ProviderRecord, map[string]string) (Provider, error) { return h.provider, nil }}})
	again.Start()
	defer again.Stop()
	if got := failedNames(again); len(got) != 0 {
		t.Fatalf("after a restart, failed rows %v", got)
	}
}

// An agent's delete reaches providers/deleteWorkspace only for a failed make's row (#6078),
// or a machine with no host that its person is shown (#6080): one it is not shown is
// refused, and the provider is asked nothing.
func TestAnAgentDeletesOnlyAFailedMakesRowOrAMachineItIsShown(t *testing.T) {
	h := newHarness(t)
	h.providers.hooks.OwnerOf = func(string) string { return "" }
	id := h.add()
	_, err := h.providers.AgentCall(devbox, "claude", MethodProvidersDeleteWorkspace,
		rawOf(map[string]string{"id": id, "workspace": "ws-build-3"}), nil)
	if failureOf(err) == nil || failureOf(err).Code != CodeNoSuchHost {
		t.Fatalf("%v", err)
	}
	h.provider.mu.Lock()
	deleted := len(h.provider.deleted)
	h.provider.mu.Unlock()
	if deleted != 0 {
		t.Fatal("the provider was asked to delete")
	}
}

// An agent's delete_machine deletes a machine with no host at its provider (#6080), named
// by the provider's name or id, but not one a host is linked to, nor one it is not shown.
func TestAnAgentDeletesAMachineWithNoHost(t *testing.T) {
	h := newHarness(t)
	id := h.add()
	if _, err := h.create("build-3", nil); err != nil {
		t.Fatal(err)
	}
	h.link(id, devbox, "agents-devbox")
	for _, ws := range []string{"agents-devbox", "ws-nobody"} {
		if _, err := h.agentCall(MethodProvidersDeleteWorkspace, map[string]any{"id": id, "workspace": ws}); failureOf(err) == nil ||
			failureOf(err).Code != CodeNoSuchHost {
			t.Errorf("%s: %v", ws, err)
		}
	}
	if _, err := h.agentCall(MethodProvidersDeleteWorkspace, map[string]any{"id": "digitalocean", "workspace": "ws-build-3"}); err != nil {
		t.Fatal(err)
	}
	h.provider.mu.Lock()
	deleted := append([]string{}, h.provider.deleted...)
	h.provider.mu.Unlock()
	if !reflect.DeepEqual(deleted, []string{"ws-build-3"}) {
		t.Errorf("deleted %v", deleted)
	}
}

// #5875: an agent's list of machines carries each machine's last capacity push, when it has one.
func TestForAgentCarriesEachMachinesCapacity(t *testing.T) {
	h := newHarness(t)
	h.add()
	h.providers.hooks.OwnerOf = func(string) string { return "kim" }
	heard := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	load := 3.25
	h.providers.hooks.Capacity = func(host string) (wire.CapacityLevel, *float64, time.Time, bool) {
		return wire.CapacityLevelFull, &load, heard, host == devbox
	}
	byName := map[string]AgentHost{}
	for _, host := range h.providers.forAgent("kim", true).Hosts {
		byName[host.Name] = host
	}
	var withFigure, without int
	for _, host := range byName {
		if host.Capacity == nil {
			without++
			if host.LoadPerCore5 != nil || host.CapacityAt != nil {
				t.Errorf("%+v", host)
			}
			continue
		}
		withFigure++
		if *host.Capacity != wire.CapacityLevelFull || *host.LoadPerCore5 != 3.25 || host.CapacityAt.Time() != heard {
			t.Errorf("%+v", host)
		}
	}
	if withFigure != 1 || without == 0 {
		t.Errorf("%d with a figure, %d without: %+v", withFigure, without, byName)
	}
}

// An agent's list says who asked for a machine's last stop through the control plane, until
// it is heard again (#8712): the Recover a stopped machine workflow starts again only a
// machine its provider stopped alone.
func TestAnAgentsListSaysWhoStoppedAMachine(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	through := func() string {
		for _, w := range h.providers.forAgent("", false).Providers[0].Workspaces {
			if w.ID == "agents-devbox" {
				return deref(w.StoppedThrough)
			}
		}
		t.Fatalf("devbox is not in an agent's list: %+v", h.providers.forAgent("", false))
		return ""
	}
	h.router.setOnline(devbox, true)
	h.providers.Heard(devbox, MachineStatus{Idle: false, Running: []string{}})
	h.must(MethodHostsStop, MachineStop{Host: devbox})
	h.router.setOnline(devbox, false)
	h.waitFor("stopped", devbox, 5, func(r row) bool { return r.Workspace.CanStart })
	if got := through(); got != "a person, from the window or the web page" {
		t.Errorf("after a person's stop: %q", got)
	}
	h.router.setOnline(devbox, true)
	h.providers.Heard(devbox, MachineStatus{Idle: false, Running: []string{}})
	if got := through(); got != "" {
		t.Errorf("heard again: %q", got)
	}
}

func TestStoppedThroughWords(t *testing.T) {
	for who, want := range map[string]string{
		"client 1a2b3c":                     "a person, from the window or the web page",
		"agent Claude (fix-login) on box-1": "an agent Claude (fix-login) on box-1",
		"idle (30 min)":                     "Dragon Rider, when it was idle (30 min)",
		"suspension":                        "suspension",
	} {
		if got := stoppedThroughWords(who); got != want {
			t.Errorf("%q: %q, want %q", who, got, want)
		}
	}
}
