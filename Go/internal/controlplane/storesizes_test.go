package controlplane

import (
	"context"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// measureStores (#6906) keeps the last measurement of the control plane's stores, at most once
// in six hours, whichever copy; its time paces the folder walk for the gauges (#7690).
func TestStoreSizes(t *testing.T) {
	t.Parallel()
	memory := store.NewMemory()
	p := startPlaneWith(t, memory, controllink.NewPrivateKey(), func(*Config) {})
	ctx := context.Background()
	if _, err := memory.Put(ctx, policyVersionsKey+"1.json", make([]byte, 10), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := memory.Put(ctx, machineSetupTimes, make([]byte, 32<<10+1), store.Always); err != nil {
		t.Fatal(err)
	}
	read := func() storeSizesRecord {
		t.Helper()
		r, _, err := p.s.readStoreSizes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(); len(r.Stores) != 0 {
		t.Errorf("before a measurement: %+v", r)
	}
	now := time.Now()
	if err := p.s.measureStores(ctx, now); err != nil {
		t.Fatal(err)
	}
	got := read().Stores
	if m := got["control.policy-versions"]; m.Records == nil || *m.Records != 1 {
		t.Errorf("policy versions: %+v", m)
	}
	if m := got["control.setup-times"]; m.Bytes == nil || *m.Bytes != 32<<10+1 {
		t.Errorf("setup times: %+v", m)
	}

	if err := memory.Delete(ctx, machineSetupTimes); err != nil {
		t.Fatal(err)
	}
	if err := p.s.measureStores(ctx, now.Add(storeSizesEvery-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if m := read().Stores["control.setup-times"]; m.Bytes == nil || *m.Bytes == 0 {
		t.Errorf("measured before its time: %+v", m)
	}
	if err := p.s.measureStores(ctx, now.Add(storeSizesEvery+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if m := read().Stores["control.setup-times"]; m.Bytes != nil && *m.Bytes != 0 {
		t.Errorf("not measured again: %+v", m)
	}
}

// The hourly sweep walks a folder store only when the 6-hour store-size measurement is due.
// The gauges keep the last count until then (#7690). The clock is the test's.
func TestTheHourlySweepCountsTheFolderOnTheStoreSizeCadence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	folder := store.NewFolder(t.TempDir())
	if _, err := folder.Put(ctx, "v1/note.json", []byte("hello"), store.Absent); err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 28, 17, 0, 0, 0, time.UTC)
	measured := clock
	s, err := New(Config{
		Store:      folder,
		PrivateKey: controllink.NewPrivateKey(),
		URL:        "http://127.0.0.1:9",
		Now:        func() time.Time { return clock },
	})
	if err != nil {
		t.Fatal(err)
	}
	events := &eventSweep{log: s.auditEntries}
	swept := ""
	sweep := func() {
		t.Helper()
		if _, err := s.sweepServing(events, &swept); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if folder.StatsCalls() != 1 {
		t.Fatalf("the first sweep walked %d times", folder.StatsCalls())
	}
	files, bytes := s.metrics.storeSize()
	if files == 0 || bytes == 0 {
		t.Fatalf("the gauges were not set: %d files, %d bytes", files, bytes)
	}
	if _, err := folder.Put(ctx, "v1/more.json", []byte("more-bytes"), store.Absent); err != nil {
		t.Fatal(err)
	}
	clock = measured.Add(storeSizesEvery - time.Minute)
	sweep()
	if n := folder.StatsCalls(); n != 1 {
		t.Fatalf("an hourly sweep inside the cadence walked %d times", n)
	}
	if gotFiles, gotBytes := s.metrics.storeSize(); gotFiles != files || gotBytes != bytes {
		t.Fatalf("gauges changed inside the cadence: %d files, %d bytes", gotFiles, gotBytes)
	}
	clock = measured.Add(storeSizesEvery + time.Minute)
	sweep()
	if n := folder.StatsCalls(); n != 2 {
		t.Fatalf("a sweep when the cadence is due walked %d times", n)
	}
	gotFiles, gotBytes := s.metrics.storeSize()
	if gotFiles <= files || gotBytes <= bytes {
		t.Fatalf("gauges did not take the new file: %d files, %d bytes; was %d, %d", gotFiles, gotBytes, files, bytes)
	}
}

// What clients sent of their stores before #10666 goes with the sweep, at most most a time.
func TestTheSweepDeletesClientStoreSizes(t *testing.T) {
	t.Parallel()
	memory := store.NewMemory()
	ctx := context.Background()
	for _, user := range []string{"sam", "kim", "lee"} {
		if _, err := memory.Put(ctx, clientStoreSizesPrefix+user+".json", []byte("{}"), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := memory.Put(ctx, storeSizesKey, []byte("{}"), store.Always); err != nil {
		t.Fatal(err)
	}
	rs := records.New(memory)
	if n, full, err := sweepClientStoreSizes(ctx, rs, time.Now(), 2); err != nil || n != 2 || !full {
		t.Fatalf("first: %d, %v, %v", n, full, err)
	}
	if n, full, err := sweepClientStoreSizes(ctx, rs, time.Now(), 2); err != nil || n != 1 || full {
		t.Fatalf("second: %d, %v, %v", n, full, err)
	}
	if left, _ := memory.List(ctx, clientStoreSizesPrefix); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if o, _ := memory.Get(ctx, storeSizesKey); o == nil {
		t.Error("the measurement went too")
	}
}
