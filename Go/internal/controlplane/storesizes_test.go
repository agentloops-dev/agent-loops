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
		for i := range page.Stores {
			s := &page.Stores[i]
			out[s.ID] = *s
		}
		if q.Cursor = page.Cursor; q.Cursor == nil {
			return out
		}
	}
}

// reports/sendStoreSizes (#7204): a client's measurement of its own stores is kept for its person
// alone, and reports/storeSizes answers the client stores with it.
func TestClientsSendTheirStoreSizes(t *testing.T) {
	t.Parallel()
	memory := store.NewMemory()
	p := startPlaneWith(t, memory, controllink.NewPrivateKey(), func(*Config) {})
	_, admin := p.client("Alex's Mac")
	member := p.invite(admin, "Sam", wire.UserRoleMember)
	n := func(v int64) *int64 { return &v }
	why := "The cache did not open."
	call(t, member.window, "", "reports/sendStoreSizes", wire.ClientStoreSizes{Stores: []wire.ClientStoreSize{
		{ID: "client.work-cache", Bytes: n(100 << 20), Records: n(40)},
		{ID: "client.shared-inbox", Bytes: n(11_000_000), Records: n(3)},
		{ID: "client.local-copy", Why: &why},
	}})
	got := everyStoreSize(t, member.window)
	if s := got["client.work-cache"]; s.State != wire.StoreSizeStateCurrent || *s.Bytes != 100<<20 || *s.PercentBytes != 50 || s.MeasuredAt == nil {
		t.Errorf("sent: %+v", s)
	}
	if s := got["client.shared-inbox"]; s.State != wire.StoreSizeStateOver {
		t.Errorf("over its limit: %+v", s)
	}
	if s := got["client.local-copy"]; s.State != wire.StoreSizeStateUnavailable || *s.Why != why {
		t.Errorf("not measured: %+v", s)
	}
	if s := got["client.agentsctl-pairing"]; s.State != wire.StoreSizeStateUnavailable || s.Why == nil {
		t.Errorf("not sent: %+v", s)
	}
	// Another person's are not the admin's.
	if s := everyStoreSize(t, admin)["client.work-cache"]; s.State != wire.StoreSizeStateUnavailable {
		t.Errorf("another person's: %+v", s)
	}

	// A later send replaces only the stores it has.
	call(t, member.window, "", "reports/sendStoreSizes", wire.ClientStoreSizes{Stores: []wire.ClientStoreSize{
		{ID: "client.local-copy", Bytes: n(1 << 20), Records: n(2)},
	}})
	got = everyStoreSize(t, member.window)
	if s := got["client.local-copy"]; s.State != wire.StoreSizeStateCurrent || *s.Records != 2 {
		t.Errorf("sent again: %+v", s)
	}
	if s := got["client.work-cache"]; s.State != wire.StoreSizeStateCurrent {
		t.Errorf("kept: %+v", s)
	}

	for name, sent := range map[string]wire.ClientStoreSizes{
		"not a client store": {Stores: []wire.ClientStoreSize{{ID: "control.audit", Bytes: n(1)}}},
		"less than 0":        {Stores: []wire.ClientStoreSize{{ID: "client.work-cache", Bytes: n(-1)}}},
		"no measure":         {Stores: []wire.ClientStoreSize{{ID: "client.work-cache"}}},
		"too many":           {Stores: make([]wire.ClientStoreSize, 101)},
	} {
		if e := callError(t, member.window, "", "reports/sendStoreSizes", sent); e == "" {
			t.Errorf("%s: kept", name)
		}
	}
}

// A measurement older than 90 days goes at the next send, and the record goes with its person.
func TestClientStoreSizesAgeOut(t *testing.T) {
	t.Parallel()
	memory := store.NewMemory()
	p := startPlaneWith(t, memory, controllink.NewPrivateKey(), func(*Config) {})
	ctx := context.Background()
	n := int64(1)
	now := time.Now()
	send := func(id string, at time.Time) {
		t.Helper()
		if err := p.s.sendStoreSizes(ctx, "sam", wire.ClientStoreSizes{Stores: []wire.ClientStoreSize{{ID: id, Bytes: &n}}}, at); err != nil {
			t.Fatal(err)
		}
	}
	send("client.work-cache", now.Add(-91*24*time.Hour))
	send("client.local-copy", now)
	kept, _, err := p.s.readClientStoreSizes(ctx, "sam")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := kept["client.work-cache"]; ok || len(kept) != 1 {
		t.Errorf("kept %v", kept)
	}
	if err := p.s.sendStoreSizes(ctx, "", wire.ClientStoreSizes{}, now); err == nil {
		t.Error("kept for no person")
	}
}
