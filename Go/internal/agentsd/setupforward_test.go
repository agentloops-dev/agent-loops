package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestSetupReportsAreSentInOrderAfterTheHostHasJoined(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), hostsetup.ReportsFile)
	rep, err := hostsetup.NewReporter(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Starting", "")
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone, "Up", "")

	d := &Daemon{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.forwardSetupReports(ctx, file, time.Millisecond)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	time.Sleep(20 * time.Millisecond) // not joined: nothing is lost

	var mu sync.Mutex
	var got []string
	refuse := true
	var ask askControl = func(_ context.Context, method string, params any) (json.RawMessage, error) {
		// Other jobs of the daemon ask too (user/setPolicy, #5793): they are not set-up reports.
		r, ok := params.(wire.MachineSetupReport)
		if !ok {
			return nil, errors.New("not a set-up report")
		}
		mu.Lock()
		defer mu.Unlock()
		if method != wire.CallMachineSetupStep.Name {
			t.Errorf("method %s", method)
		}
		if r.Step == wire.MachineSetupStepIDInstall && r.State == wire.MachineSetupStateRunning && refuse {
			refuse = false
			return nil, errors.New("the control plane did not answer")
		}
		got = append(got, string(r.Step)+":"+string(r.State))
		return json.RawMessage("{}"), nil
	}
	d.askControl.Store(&ask)
	want := []string{"create:done", "join:done", "install:running", "install:done"}
	for i := 0; i < 200; i++ {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= len(want) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) < len(want) {
		t.Fatalf("got %v", got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestARefusedSetupReportStaysAtItsOffset(t *testing.T) {
	t.Parallel()
	data := []byte("invalid\n" + `{"step":"install","state":"waiting","attempt":2,"nextAttemptAt":"2026-11-29T09:00:00Z"}` + "\n" +
		`{"step":"install","state":"running","attempt":2}` + "\n")
	due := wire.DateOf(time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC))
	offset := 0
	accept := false
	ask := func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		r := params.(wire.MachineSetupReport)
		if r.Attempt == nil || *r.Attempt != 2 {
			t.Fatalf("report: %+v", r)
		}
		switch r.State {
		case wire.MachineSetupStateWaiting:
			if r.NextAttemptAt == nil || *r.NextAttemptAt != due {
				t.Fatalf("queued retry time = %v, want %v", r.NextAttemptAt, due)
			}
		case wire.MachineSetupStateRunning:
			if r.NextAttemptAt != nil {
				t.Fatalf("old report has a retry time: %v", *r.NextAttemptAt)
			}
		case wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone, wire.MachineSetupStateFailed:
			// Nothing to do for these.
		}
		if !accept {
			return nil, errors.New("control plane refused the report")
		}
		return nil, nil
	}
	for range 8 {
		next, _, err := forwardSetupReportLines(t.Context(), ask, data, offset, true, true)
		if next != len("invalid\n") || err == nil {
			t.Fatalf("offset %d, error %v", next, err)
		}
		offset = next
	}
	accept = true
	next, _, err := forwardSetupReportLines(t.Context(), ask, data, offset, true, true)
	if next != len(data) || err != nil {
		t.Fatalf("offset %d, error %v", next, err)
	}
}
