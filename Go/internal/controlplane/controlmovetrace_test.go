package controlplane

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// settingsStop refuses to write the settings while stopped: the old copy stops after
// handover/take and before changeEndpoints is on disk.
type settingsStop struct {
	store.Store
	stopped atomic.Bool
}

func (f *settingsStop) Put(ctx context.Context, key string, data []byte, when store.Condition) (string, error) {
	if f.stopped.Load() && key == records.SettingsKey {
		return "", errors.New("the copy stopped")
	}
	return f.Store.Put(ctx, key, data, when)
}

// TestControlMoveRestartTrace is the TLA+ trace check of a control plane move whose old copy
// stops after the new copy took over and before it forwards (specs/058-control-plane/model,
// #8043). Started again on its own store, the old copy finds its handing-over mark, stays
// frozen and forwards to the new copy (#8167); before the fix it served beside the new one. It
// logs one TLC row per observation for validate-trace.sh.
func TestControlMoveRestartTrace(t *testing.T) {
	t.Parallel()
	old := &settingsStop{Store: store.NewMemory()}
	r := newMoveRigOn(t, old)
	oldURL := r.p.s.cfg.URL
	ctx := context.Background()

	row := func(actions []string, copy *Service, fresh *Service) {
		t.Helper()
		quoted := make([]string, len(actions))
		for i, s := range actions {
			quoted[i] = strconv.Quote(s)
		}
		newPhase, took := "absent", false
		if fresh != nil {
			newPhase = fresh.phase.now()
			if settings := fresh.records.Settings(); settings != nil {
				list := currentEndpoints(settings)
				took = newPhase == phaseServing && len(list) > 0 && list[0].URL == fresh.cfg.URL
			}
		}
		marked, err := old.Get(ctx, copy.forwardingKey())
		must(t, err)
		endpointsNew := false
		if fresh != nil {
			if object, err := old.Get(ctx, records.SettingsKey); err == nil && object != nil {
				endpointsNew = strings.Contains(string(object.Data), fresh.cfg.URL)
			}
		}
		t.Log("TLC row [actions |-> <<" + strings.Join(quoted, ", ") + ">>, old |-> " + strconv.Quote(copy.phase.now()) +
			", new |-> " + strconv.Quote(newPhase) + ", took |-> " + tlaBool(took) + ", mark |-> " + tlaBool(marked != nil) +
			", endpointsNew |-> " + tlaBool(endpointsNew) + "]")
	}
	row([]string{"Init"}, r.p.s, nil)

	old.stopped.Store(true)
	r.move()
	ended := r.waitEnded()
	if ended.Phase != wire.ControlMovePhaseFailed || ended.Error == nil || !strings.Contains(*ended.Error, "The new copy took over") {
		t.Fatalf("%+v", ended)
	}
	r.mu.Lock()
	fresh := r.fresh
	r.mu.Unlock()
	if r.p.s.phase.now() != phaseFrozen || fresh.phase.now() != phaseServing {
		t.Fatal(r.p.s.phase.now(), fresh.phase.now())
	}
	row([]string{"Receive", "Freeze", "Copy", "SendTake", "Take", "TakeAnswered"}, r.p.s, fresh)

	// The old copy stops and starts again on its own store, at its own address.
	r.p.s.Stop()
	old.stopped.Store(false)
	cfg := r.p.s.cfg
	cfg.Port = 0
	again, err := New(cfg)
	must(t, err)
	_, err = again.Start(ctx)
	must(t, err)
	t.Cleanup(again.Stop)
	if again.cfg.URL != oldURL {
		t.Fatal(again.cfg.URL)
	}
	// #8167: it does not serve beside the new copy. It forwards to it, and the mark ends.
	if phase := again.phase.now(); phase == phaseServing {
		t.Fatal(phase)
	}
	r.p.waitFor(func() bool { return again.phase.now() == phaseForwarding && again.moving.now() == "" }, "the old copy to forward")
	if fresh.phase.now() != phaseServing {
		t.Fatal(fresh.phase.now())
	}
	if mark, err := old.Get(ctx, again.handingKey()); err != nil || mark != nil {
		t.Fatal(mark, err)
	}
	if moves := again.listMoves(ctx); len(moves) == 0 || moves[0].Phase != wire.ControlMovePhaseForwarding {
		t.Fatalf("%+v", moves)
	}
	row([]string{"CrashOld", "RestartOld", "Check", "SetEndpoints", "MarkForwarding"}, again, fresh)
}

// tlaBool is b as TLA+ writes it.
func tlaBool(b bool) string { return strings.ToUpper(strconv.FormatBool(b)) }
