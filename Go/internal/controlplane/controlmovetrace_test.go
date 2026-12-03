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
// #8043). Started again on its own store, the old copy serves beside the new one. It logs one
// TLC row per observation for validate-trace.sh; the model's OneServes fails on the last one.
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
	// The defect (#8167): two copies serve, each with its own store.
	if again.phase.now() != phaseServing || fresh.phase.now() != phaseServing {
		t.Fatal(again.phase.now(), fresh.phase.now())
	}
	row([]string{"CrashOld", "RestartOld"}, again, fresh)
}

// tlaBool is b as TLA+ writes it.
func tlaBool(b bool) string { return strings.ToUpper(strconv.FormatBool(b)) }
