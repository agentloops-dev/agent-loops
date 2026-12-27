package storesizes

import (
	"context"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var now = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

func one(t *testing.T, r *Row, m Measure, at time.Time) wire.StoreSize {
	t.Helper()
	page, err := Page([]Row{*r}, map[string]Measure{r.ID: m}, wire.StoreSizesQuery{}, at, 2*time.Hour)
	if err != nil || len(page.Stores) != 1 {
		t.Fatalf("%v, %v", page, err)
	}
	return page.Stores[0]
}

// Every row has an id of its own, a limit and a place or a reason, and its place is one that is
// measured.
func TestTheCatalogueIsWhole(t *testing.T) {
	seen := map[string]bool{}
	atLimits := map[wire.StoreAtLimit]bool{wire.StoreAtLimitRefuse: true, wire.StoreAtLimitWrite: true, wire.StoreAtLimitHourly: true, wire.StoreAtLimitDaily: true}
	kinds := map[string]bool{"document": true, "log": true, "time series": true, "graph": true, "blob": true, "key-value": true, "cache": true, "secret": true}
	for _, owner := range []wire.StoreOwner{wire.StoreOwnerMachine, wire.StoreOwnerControlPlane, wire.StoreOwnerClient, OwnerHosted} {
		rows := Catalogue(owner)
		if len(rows) == 0 {
			t.Errorf("%s has no store", owner)
		}
		for _, r := range rows {
			if seen[r.ID] || r.Scope == "" || !kinds[r.Kind] || r.MaxBytes+r.MaxRecords == 0 || !atLimits[r.AtLimit] {
				t.Errorf("%+v", r)
			}
			seen[r.ID] = true
			if r.At == nil {
				if r.Why == "" && owner != wire.StoreOwnerClient {
					t.Errorf("%s is measured nowhere, with no reason", r.ID)
				}
				continue
			}
			if (len(r.At.Files) == 0 && !r.At.Custom) == (r.At.Prefix == "") {
				t.Errorf("%s has no one place: %+v", r.ID, r.At)
			}
		}
	}
}

// measure is a measurement at now of bytes and records; a negative one is not known.
func measure(bytes, records int64) Measure {
	m := Measure{At: wire.DateOf(now)}
	if bytes >= 0 {
		m.Bytes = &bytes
	}
	if records >= 0 {
		m.Records = &records
	}
	return m
}

// A store at its limit is not over; one past it is, by bytes or by records, and its percent
// is of the limit.
func TestAtAndOverALimit(t *testing.T) {
	row := Row{ID: "machine.x", Owner: wire.StoreOwnerMachine, Scope: "machine", Kind: "blob", MaxBytes: 100, MaxRecords: 2,
		AtLimit: wire.StoreAtLimitRefuse, At: &Place{Base: "root", Files: []string{"x/*"}, Count: "files"}}
	s := one(t, &row, measure(100, 2), now)
	if s.State != wire.StoreSizeStateCurrent || *s.Bytes != 100 || *s.Records != 2 || *s.PercentBytes != 100 || *s.PercentRecords != 100 ||
		*s.AverageRecordBytes != 50 || *s.MeasuredAt != wire.DateOf(now) {
		t.Errorf("at its limits: %+v", s)
	}
	if s := one(t, &row, measure(101, 2), now); s.State != wire.StoreSizeStateOver || *s.PercentBytes <= 100 {
		t.Errorf("a byte over: %+v", s)
	} else if s.AtLimit == nil || *s.AtLimit != wire.StoreAtLimitRefuse {
		t.Errorf("what happens over its limit: %v", s.AtLimit)
	}
	if s := one(t, &row, measure(62, 3), now); s.State != wire.StoreSizeStateOver || *s.PercentRecords != 150 {
		t.Errorf("a record over: %+v", s)
	}
}

func TestStaleAndUnavailable(t *testing.T) {
	row := Row{ID: "machine.x", Owner: wire.StoreOwnerMachine, MaxRecords: 2, At: &Place{Files: []string{"x"}, Count: "items"}}
	if s := one(t, &row, measure(7, 1), now.Add(2*time.Hour+time.Minute)); s.State != wire.StoreSizeStateStale || *s.Records != 1 {
		t.Errorf("an old measurement: %+v", s)
	}
	if s := one(t, &row, Unmeasured(now, "The store could not be listed."), now); s.State != wire.StoreSizeStateUnavailable || s.Why == nil || s.Bytes != nil || s.MeasuredAt != nil {
		t.Errorf("failed: %+v", s)
	}
	page, err := Page([]Row{row, {ID: "client.x", Owner: wire.StoreOwnerClient, MaxBytes: 1}}, nil, wire.StoreSizesQuery{}, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range page.Stores {
		if s.State != wire.StoreSizeStateUnavailable || s.Why == nil {
			t.Errorf("not measured: %+v", s)
		}
	}
	// A measurement with bytes and no count: its record limit cannot be compared.
	if s := one(t, &row, measure(8, -1), now); s.State != wire.StoreSizeStateUnavailable || s.Records != nil || *s.Bytes != 8 {
		t.Errorf("no count: %+v", s)
	}
}

func TestPages(t *testing.T) {
	rows := []Row{{ID: "c"}, {ID: "a"}, {ID: "b"}}
	two := int64(2)
	first, err := Page(rows, nil, wire.StoreSizesQuery{Limit: &two}, now, time.Hour)
	if err != nil || len(first.Stores) != 2 || first.Stores[0].ID != "a" || first.Total != 3 || first.Cursor == nil {
		t.Fatalf("%+v, %v", first, err)
	}
	last, err := Page(rows, nil, wire.StoreSizesQuery{Limit: &two, Cursor: first.Cursor}, now, time.Hour)
	if err != nil || len(last.Stores) != 1 || last.Stores[0].ID != "c" || last.Cursor != nil {
		t.Fatalf("%+v, %v", last, err)
	}
	for _, n := range []int64{0, -1, MostPage + 1} {
		if _, err := Page(rows, nil, wire.StoreSizesQuery{Limit: &n}, now, time.Hour); err == nil {
			t.Errorf("a page of %d", n)
		}
	}
}

// sealed is a store whose objects cannot be read: a measurement reads none.
type sealed struct {
	store.Store
	t *testing.T
}

func (s sealed) Get(context.Context, string) (*store.Object, error) {
	s.t.Error("a measurement read an object")
	return nil, nil
}

func TestKeys(t *testing.T) {
	ctx := context.Background()
	for name, s := range map[string]store.Store{"memory": store.NewMemory(), "folder": store.NewFolder(t.TempDir())} {
		for key, size := range map[string]int{
			"v1/one.json": 10, "v1/one.json.other": 99, "v1/x/a.json": 10, "v1/x/b.json": 20, "v1/x/b.secret.json": 5,
			"v1/bus/p/log/1": 10, "v1/bus/p/log/2": 10, "v1/bus/p/ids/1": 99, "v1/bus/q/log/1": 10,
		} {
			if _, err := s.Put(ctx, key, make([]byte, size), store.Always); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range []struct {
			row            Row
			bytes, records int64
			state          wire.StoreSizeState
		}{
			{Row{ID: "x", MaxBytes: 10, At: &Place{Prefix: "v1/one.json", Count: "files"}}, 10, 1, wire.StoreSizeStateCurrent},
			{Row{ID: "x", MaxRecords: 2, At: &Place{Prefix: "v1/x/", Count: "files", Skip: ".secret.json"}}, 35, 2, wire.StoreSizeStateCurrent},
			{Row{ID: "x", MaxBytes: 20, LimitPer: "person", At: &Place{Prefix: "v1/bus/", Count: "files", Walk: "folder", Sub: "log/", Part: "folder"}}, 30, 3, wire.StoreSizeStateCurrent},
			{Row{ID: "x", MaxBytes: 19, LimitPer: "machine", At: &Place{Prefix: "v1/x/", Count: "files", Part: "object"}}, 35, 3, wire.StoreSizeStateOver},
			{Row{ID: "x", MaxBytes: 20, LimitPer: "machine", At: &Place{Prefix: "v1/bus/", Count: "files", Part: "folders"}}, 129, 4, wire.StoreSizeStateOver},
			{Row{ID: "x", MaxRecords: 1, At: &Place{Prefix: "v1/none/", Count: "files"}}, 0, 0, wire.StoreSizeStateCurrent},
		} {
			got := one(t, &c.row, c.row.Keys(ctx, sealed{s, t}, now), now)
			if got.State != c.state || *got.Bytes != c.bytes || *got.Records != c.records {
				t.Errorf("%s: %s: %+v", name, c.row.At.Prefix, got)
			}
		}
	}
}

// A paced measurement lists sizes, reads no file of a folder store, tells its pace of each
// listing, and stops when its pace or its context says so (#8415).
func TestKeysPaced(t *testing.T) {
	root := t.TempDir()
	writer := store.NewFolder(root)
	for _, key := range []string{"v1/bus/p/log/1", "v1/bus/p/log/2", "v1/bus/q/log/1"} {
		if _, err := writer.Put(context.Background(), key, make([]byte, 10), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	row := Row{ID: "x", MaxBytes: 20, LimitPer: "person", At: &Place{Prefix: "v1/bus/", Count: "files", Walk: "folder", Sub: "log/", Part: "folder"}}
	cold := store.NewFolder(root)
	var listings []int
	m := row.KeysPaced(context.Background(), cold, now, func(n int) bool { listings = append(listings, n); return true })
	if m.Why != "" || *m.Records != 3 || len(listings) != 2 || listings[0]+listings[1] != 3 || cold.HashedByListing() != 0 {
		t.Errorf("paced: %+v, listings %v, %d hashed", m, listings, cold.HashedByListing())
	}
	if m := row.KeysPaced(context.Background(), cold, now, func(int) bool { return false }); m.Why != stopped || m.Records != nil {
		t.Errorf("stopped by pace: %+v", m)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if m := row.KeysPaced(ctx, cold, now, nil); m.Why != stopped {
		t.Errorf("cancelled: %+v", m)
	}
}
