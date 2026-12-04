package controlplane

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// reports/storeSizes (#6906): an admin reads the last measurement of the control plane's stores;
// a member sees the client stores alone.
func TestStoreSizes(t *testing.T) {
	t.Parallel()
	memory := store.NewMemory()
	p := startPlaneWith(t, memory, controllink.NewPrivateKey(), func(*Config) {})
	_, admin := p.client("Alex's Mac")
	member := p.invite(admin, "Sam", wire.UserRoleMember)
	ctx := context.Background()
	if _, err := memory.Put(ctx, policyVersionsKey+"1.json", make([]byte, 10), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := memory.Put(ctx, machineSetupTimes, make([]byte, 32<<10+1), store.Always); err != nil {
		t.Fatal(err)
	}
	ask := func(s *controllink.Session) map[string]wire.StoreSize {
		t.Helper()
		return everyStoreSize(t, s)
	}
	if s := ask(admin)["control.policy-versions"]; s.State != wire.StoreSizeStateUnavailable || s.Why == nil {
		t.Errorf("before a measurement: %+v", s)
	}
	now := time.Now()
	if err := p.s.measureStores(ctx, now); err != nil {
		t.Fatal(err)
	}
	got := ask(admin)
	for id, row := range got {
		if row.Owner != wire.StoreOwnerClient && row.Owner != wire.StoreOwnerControlPlane {
			t.Errorf("an organisation admin sees %s: %+v", id, row)
		}
	}
	if s := got["control.policy-versions"]; s.State != wire.StoreSizeStateCurrent || *s.Records != 1 || *s.PercentRecords != 1 {
		t.Errorf("under its limit: %+v", s)
	}
	if s := got["control.setup-times"]; s.State != wire.StoreSizeStateOver {
		t.Errorf("over its limit: %+v", s)
	}
	if s := got["control.log"]; s.State != wire.StoreSizeStateUnavailable || s.Why == nil {
		t.Errorf("outside the store: %+v", s)
	}
	for id, s := range ask(member.window) {
		if s.Owner != wire.StoreOwnerClient || s.State != wire.StoreSizeStateUnavailable {
			t.Errorf("a member sees %s: %+v", id, s)
		}
	}
	if len(ask(member.window)) == 0 {
		t.Error("a member sees no client store")
	}
	n := int64(101)
	if e := callError(t, admin, "", "reports/storeSizes", wire.StoreSizesQuery{Limit: &n}); e == "" {
		t.Error("a page of 101")
	}

	// At most once in six hours, whichever copy; then again.
	if err := memory.Delete(ctx, machineSetupTimes); err != nil {
		t.Fatal(err)
	}
	if err := p.s.measureStores(ctx, now.Add(storeSizesEvery-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s := ask(admin)["control.setup-times"]; s.State != wire.StoreSizeStateOver {
		t.Errorf("measured before its time: %+v", s)
	}
	if err := p.s.measureStores(ctx, now.Add(storeSizesEvery+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s := ask(admin)["control.setup-times"]; s.State != wire.StoreSizeStateCurrent || *s.Bytes != 0 {
		t.Errorf("not measured again: %+v", s)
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

// everyStoreSize is each page of reports/storeSizes, by id.
func everyStoreSize(t *testing.T, s *controllink.Session) map[string]wire.StoreSize {
	t.Helper()
	out := map[string]wire.StoreSize{}
	for q := (wire.StoreSizesQuery{}); ; {
		var page wire.StoreSizes
		if err := json.Unmarshal(call(t, s, "", "reports/storeSizes", q), &page); err != nil {
			t.Fatal(err)
		}
		for _, s := range page.Stores {
			out[s.ID] = s
		}
		if q.Cursor = page.Cursor; q.Cursor == nil {
			return out
		}
	}
}
