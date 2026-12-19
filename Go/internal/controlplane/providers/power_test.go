package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func powerWords(cs []wire.MachinePowerChange) string {
	var out strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&out, "%d %s;", c.Key, c.Type)
	}
	return out.String()
}

func TestPowerListDuringStartDoesNotCountAStop(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.add()
	const workspace = "agents-devbox"
	other := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods, Timing: quickTiming()})
	t.Cleanup(other.Stop)
	listed := []MachineInfo{{ID: workspace, State: "stopped"}, {ID: "scratch-1", State: "running"}}
	key := h.providers.callPower(id, workspace, 1, nil)
	if key != 1 {
		t.Fatalf("start change key = %d, want 1", key)
	}
	during := time.Now()
	other.seePower(id, listed, during)
	if got := powerWords(other.powerOf(id, workspace)); got != "1 started;" {
		t.Fatalf("power changes while starting = %q, want one start", got)
	}
	h.providers.finishPower(id, workspace, key, false)
	other.seePower(id, listed, during)
	if got := powerWords(other.powerOf(id, workspace)); got != "1 started;" {
		t.Fatalf("power changes after the late list = %q, want one start", got)
	}
	other.seePower(id, listed, time.Now())
	if got := powerWords(other.powerOf(id, workspace)); got != "1 started;2 stopped;" {
		t.Fatalf("power changes after the fresh list = %q, want one start and one stop", got)
	}
}

// #9032 (tla/MachinePower.tla, MachinePowerFixed): each start and each stop of a machine is one
// power change with one key, whoever made it and whichever copy of the control plane saw it,
// also after a restart. A start that joins one under way makes none, a start that ends
// "failed" is still one start, and a start the provider refused is taken back.
func TestPowerChangesAreCountedOnceAcrossCallsCopiesAndRestarts(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	other := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods, Timing: quickTiming()})
	t.Cleanup(other.Stop)
	must := func(p *Providers, want string) {
		t.Helper()
		if got := powerWords(p.powerOf(id, "agents-devbox")); got != want {
			t.Fatalf("power changes %q, want %q", got, want)
		}
	}
	listed := func(state string) []MachineInfo {
		return []MachineInfo{{ID: "agents-devbox", State: state}, {ID: "scratch-1", State: "running"}}
	}

	// The machine was stopped when the provider was added: no change yet.
	must(h.providers, "")
	// An agent's start makes change 1, and says so; a second start joins it and makes none.
	if r := h.must(MethodHostsStart, map[string]string{"host": devbox}).(row); r.PowerChange != 1 {
		t.Fatalf("the start's answer %+v", r)
	}
	if r := h.must(MethodHostsStart, map[string]string{"host": devbox}).(row); r.PowerChange != 0 {
		t.Fatalf("a start that joined one said %+v", r)
	}
	must(h.providers, "1 started;")
	// The start's own list, after the provider started it, makes none either. Wait for the
	// call to end too (#9316): a poll can list the machine running before the call's
	// finishPower lands, and while the change is pending every list is ignored, the other
	// copy's stop and start below as well.
	deadline := time.Now().Add(5 * time.Second)
	for {
		state, _ := h.providers.listedStateAt(id, "agents-devbox")
		if state == "running" && !powerPending(t, h, id, "agents-devbox") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the start's list says %q, pending %v", state, powerPending(t, h, id, "agents-devbox"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(h.providers, "1 started;")
	// Another copy lists it starting, then running: the same change, no new one.
	other.seePower(id, listed("starting"), time.Now())
	other.seePower(id, listed("running"), time.Now())
	must(other, "1 started;")

	// A person stops and starts it between two of this copy's looks: the other copy sees both.
	other.seePower(id, listed("stopped"), time.Now())
	other.seePower(id, listed("running"), time.Now())
	// This copy lists it running again: it reads the record and adds nothing.
	h.providers.seePower(id, listed("running"), time.Now())
	must(h.providers, "1 started;2 stopped;3 started;")

	// A stop, a start, and a stop again in a few minutes: three changes, none dropped.
	other.seePower(id, listed("stopping"), time.Now())
	other.seePower(id, listed("starting"), time.Now())
	other.seePower(id, listed("stopped"), time.Now())
	must(other, "1 started;2 stopped;3 started;4 stopped;5 started;6 stopped;")

	// A start that ends "failed" is one start: failed is neither up nor down.
	h.providers.seePower(id, listed("starting"), time.Now())
	h.providers.seePower(id, listed("failed"), time.Now())
	must(h.providers, "1 started;2 stopped;3 started;4 stopped;5 started;6 stopped;7 started;")

	// A list asked for before the last change says what was: it makes none.
	h.providers.seePower(id, listed("stopped"), time.Now().Add(-time.Hour))
	must(h.providers, "1 started;2 stopped;3 started;4 stopped;5 started;6 stopped;7 started;")

	// A restart of the control plane goes on from the store: the next key is 8.
	again := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods, Timing: quickTiming()})
	t.Cleanup(again.Stop)
	again.seePower(id, listed("stopped"), time.Now())
	must(again, "1 started;2 stopped;3 started;4 stopped;5 started;6 stopped;7 started;8 stopped;")

	// A change past the last 16 drops the oldest.
	for i := range 20 {
		state := "running"
		if i%2 == 1 {
			state = "stopped"
		}
		again.seePower(id, listed(state), time.Now())
	}
	if got := again.powerOf(id, "agents-devbox"); len(got) != powerChangesMost || got[len(got)-1].Key != 28 {
		t.Fatalf("kept %q", powerWords(got))
	}
}

// powerPending is whether the stored record still has a call's change pending for workspace.
func powerPending(t *testing.T, h *harness, provider, workspace string) bool {
	t.Helper()
	object, err := h.store.Get(context.Background(), machinePowerKey(provider))
	if err != nil {
		t.Fatalf("read the power record: %v", err)
	}
	if object == nil {
		return false
	}
	var r powerRecord
	if err := json.Unmarshal(object.Data, &r); err != nil {
		t.Fatalf("read the power record: %v", err)
	}
	return r.Machines[workspace].PendingUntil != nil
}

// A start the provider refused made no change: it is taken back, and the list that says the
// machine is still stopped adds none.
func TestPowerChangeOfARefusedStartIsTakenBack(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, "agents-devbox")
	h.provider.set("", "the provider is out of machines", 0)
	if r := h.must(MethodHostsStart, map[string]string{"host": devbox}).(row); r.PowerChange != 1 {
		t.Fatalf("the start's answer %+v", r)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(h.providers.powerOf(id, "agents-devbox")) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the refused start's change stayed: %q", powerWords(h.providers.powerOf(id, "agents-devbox")))
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.providers.seePower(id, []MachineInfo{{ID: "agents-devbox", State: "stopped"}}, time.Now())
	if got := powerWords(h.providers.powerOf(id, "agents-devbox")); got != "" {
		t.Fatalf("power changes %q after the refused start", got)
	}
}

// #9063: updates run at once, and one that read the record before another wrote can return
// after it. The copy keeps the newer record, so a start's change does not go missing.
func TestPowerKeepsTheNewerRecordWhenAnOlderReadReturnsLate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.add()
	older := powerRecord{Next: 0, Rev: 1, Machines: map[string]machinePower{"agents-devbox": {Class: -1}}}
	newer := powerRecord{Next: 1, Rev: 2, Machines: map[string]machinePower{"agents-devbox": {
		Class: 1, Changes: []wire.MachinePowerChange{{Key: 1, Type: "started"}},
	}}}
	h.providers.keepPower(id, newer)
	h.providers.keepPower(id, older)
	if got := powerWords(h.providers.powerOf(id, "agents-devbox")); got != "1 started;" {
		t.Fatalf("power changes after a late older read = %q, want the start", got)
	}
}

// machines/stop from the Mac client records who asked for the stop.
func TestClientStopPowerSourceSurvivesRestart(t *testing.T) {
	t.Parallel()
	const workspace = "scratch-1"
	h := newHarness(t)
	id := h.add()
	h.link(id, devbox, workspace)
	stop := h.must(MethodHostsStop, map[string]string{"host": devbox}).(row)
	if stop.PowerChange == 0 {
		t.Fatal("client stop made no change")
	}

	restarted := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods, Timing: quickTiming()})
	t.Cleanup(restarted.Stop)
	got := restarted.powerOf(id, workspace)
	if len(got) != 1 || got[0].Key != stop.PowerChange || deref(got[0].By) != "person" {
		t.Fatalf("power changes after restart = %+v, want one person stop", got)
	}
}

// A restarted control plane can list the old running state before an accepted stop completes.
func TestClientStopPowerIgnoresOldStateAfterRestart(t *testing.T) {
	t.Parallel()
	const workspace = "scratch-1"
	h := newHarness(t)
	id := h.add()
	key := h.providers.callPower(id, workspace, -1, optional("person"))
	h.providers.Stop()
	h.providers.finishPower(id, workspace, key, true)

	restarted := NewProviders(Config{Store: h.store, Records: h.records, Router: h.router, Methods: h.methods, Timing: quickTiming()})
	t.Cleanup(restarted.Stop)
	observe := func(state string) {
		restarted.seePower(id, []MachineInfo{{ID: workspace, State: state}}, time.Now())
	}
	observe("running")
	observe("stopped")
	got := restarted.powerOf(id, workspace)
	if len(got) != 1 || got[0].Key != key || deref(got[0].By) != "person" {
		t.Fatalf("power changes after restart = %+v, want one person stop", got)
	}

	observe("running")
	observe("stopped")
	got = restarted.powerOf(id, workspace)
	if len(got) != 3 || got[2].Type != "stopped" || got[2].By != nil {
		t.Fatalf("power changes after unsolicited stop = %+v", got)
	}
}
