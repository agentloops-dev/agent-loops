package controlplane

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A take whose answer is lost (#8167): the old copy stays frozen, asks the new copy, hears
// that it took over, and forwards. Two copies never serve.
func TestControlMoveAfterALostTakeAnswerAsksAndForwards(t *testing.T) {
	t.Parallel()
	r := newMoveRig(t)
	r.p.s.moving.loseTakeAnswer.Store(true)
	r.move()
	ended := r.waitEnded()
	if ended.Phase != wire.ControlMovePhaseForwarding || ended.Error != nil {
		t.Fatalf("%+v", ended)
	}
	r.mu.Lock()
	fresh := r.fresh
	r.mu.Unlock()
	if r.p.s.phase.now() != phaseForwarding || fresh.phase.now() != phaseServing {
		t.Fatal(r.p.s.phase.now(), fresh.phase.now())
	}
	if mark, err := r.p.store.Get(context.Background(), r.p.s.handingKey()); err != nil || mark != nil {
		t.Fatal(mark, err)
	}
}

// refusesNewEndpoints fails the take's own write of the settings (a write over a record held,
// where the copy creates them), so the new copy does not take over.
type refusesNewEndpoints struct{ store.Store }

func (f refusesNewEndpoints) Put(ctx context.Context, key string, data []byte, when store.Condition) (string, error) {
	if key == records.SettingsKey && when != store.Absent {
		return "", errors.New("the disk is full")
	}
	return f.Store.Put(ctx, key, data, when)
}

// A take that fails at the new copy (#8167): the old copy asks, has the new copy refuse any
// later take, and only then serves again. The new copy, started again, receives and does not
// serve the records it never took.
func TestControlMoveWhoseTakeFailsServesOnceTheNewCopyRefuses(t *testing.T) {
	t.Parallel()
	r := newMoveRig(t)
	st := refusesNewEndpoints{store.NewMemory()}
	r.receive = func(key []byte) *Service { return r.startCopy(st, key, true) }
	r.move()
	ended := r.waitEnded()
	if ended.Phase != wire.ControlMovePhaseFailed || !strings.Contains(*ended.Error, "did not take over") {
		t.Fatalf("%+v", ended)
	}
	if r.p.s.phase.now() != phaseServing {
		t.Fatal(r.p.s.phase.now())
	}
	if mark, err := r.p.store.Get(context.Background(), r.p.s.handingKey()); err != nil || mark != nil {
		t.Fatal(mark, err)
	}
	r.mu.Lock()
	fresh, key := r.fresh, r.opened
	r.mu.Unlock()
	link, err := DialHandover(context.Background(), fresh.cfg.URL, "", key)
	must(t, err)
	defer link.Close()
	if _, err := link.Call("handover/take", nil); err == nil || !strings.Contains(err.Error(), "will not take over") {
		t.Fatal(err)
	}

	fresh.Stop()
	again := r.startCopy(st, key, true)
	if again.phase.now() != phaseReceiving {
		t.Fatal(again.phase.now())
	}
}

// An old copy that handed over at its own address stays frozen when it starts again (#8167):
// before, "This one stays frozen" was in memory only.
func TestACopyThatHandedOverAtItsOwnAddressStaysFrozen(t *testing.T) {
	t.Parallel()
	st := store.NewMemory()
	p := startPlaneWith(t, st, controllink.NewPrivateKey(), func(cfg *Config) {
		data, err := records.Encode(handingMark{Move: newMoveID(), URL: cfg.URL, Until: records.At(time.Now().Add(time.Hour)), Took: true})
		fakeMust(err)
		_, err = st.Put(context.Background(), "handover/handing-"+controllink.B64URL([]byte(cfg.URL)), data, store.Always)
		fakeMust(err)
	})
	if p.s.phase.now() != phaseFrozen {
		t.Fatal(p.s.phase.now())
	}
}
