package agentsd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAutopilotLogStoreMigration(t *testing.T) {
	t.Parallel()
	s := &autopilotLogStore{dir: filepath.Join(t.TempDir(), "autopilot-log")}
	at := nowFunc().Truncate(time.Second)
	current := testAutopilotFeed(at)
	expired := testAutopilotFeed(at.Add(-store.MaxAge))
	legacy := map[string]autopilotLogRecord{"/first": current, "/second": current, "/expired": expired}
	data, err := diskjson.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dir+".json", data, 0o600); err != nil {
		t.Fatal(err)
	}
	// A previous attempt wrote the first folder but did not remove the legacy file.
	current.Entries[0].Reason = "already migrated"
	if err := writeAutopilotLog(s.path("/first"), "/first", current); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sweep(at); err != nil {
		t.Fatal(err)
	}
	for folder, reason := range map[string]string{"/first": "already migrated", "/second": "capacity near"} {
		got, err := s.read(folder)
		if err != nil || len(got.Entries) != autopilotLogRuns || got.Entries[0].Reason != reason {
			t.Fatalf("%s: got %d entries, err %v", folder, len(got.Entries), err)
		}
	}
	for _, path := range []string{s.dir + ".json", s.path("/expired")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s should be gone: %v", path, err)
		}
	}
	if n, err := s.sweep(at.Add(store.MaxAge)); n != 2 || err != nil {
		t.Fatalf("age sweep removed %d feeds: %v", n, err)
	}
}

func TestAutopilotLogStoreCountSweep(t *testing.T) {
	t.Parallel()
	s := &autopilotLogStore{dir: filepath.Join(t.TempDir(), "autopilot-log")}
	at := nowFunc()
	// Give each feed a different time so the sweep has a clear eviction order.
	for i := range autopilotLogBounds.MaxCount + 1 {
		folder := fmt.Sprintf("/folder-%d", i)
		rec := autopilotLogRecord{Updated: wire.DateOf(at.Add(time.Duration(-i) * time.Second))}
		if err := writeAutopilotLog(s.path(folder), folder, rec); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.sweep(at); n != 1 || err != nil || s.count != autopilotLogBounds.MaxCount {
		t.Fatalf("count sweep removed %d feeds and kept %d: %v", n, s.count, err)
	}
	oldest := fmt.Sprintf("/folder-%d", autopilotLogBounds.MaxCount)
	if _, err := os.Stat(s.path(oldest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oldest feed should be gone: %v", err)
	}
	if rec, err := s.read("/folder-0"); err != nil || rec.Updated == 0 {
		t.Fatalf("newest feed is missing: %v", err)
	}
}

func testAutopilotFeed(at time.Time) autopilotLogRecord {
	rec := autopilotLogRecord{Updated: autopilotDiskDate(wire.DateOf(at))}
	for i := range autopilotLogRuns {
		run := rec.Updated - wire.Date(60*i)
		rec.Entries = append(rec.Entries, wire.AutopilotLogEntry{
			At: run, Run: run, Kind: wire.AutopilotLogKindSkipped, Reason: "capacity near",
		})
	}
	return rec
}

// Compare the old read and unchanged-pass paths with the sharded store.
// The measured feed always has 200 runs. Only the number of other feeds changes.
func BenchmarkAutopilotActivity(b *testing.B) {
	for _, count := range []int{1, 20, 100} {
		b.Run(fmt.Sprintf("%d-folders", count), func(b *testing.B) {
			s := &autopilotLogStore{dir: filepath.Join(b.TempDir(), "autopilot-log")}
			at := nowFunc()
			rec := testAutopilotFeed(at)
			records := make(map[string]autopilotLogRecord, count)
			for i := range count {
				folder := fmt.Sprintf("/folder-%d", i)
				records[folder] = rec
				if err := writeAutopilotLog(s.path(folder), folder, rec); err != nil {
					b.Fatal(err)
				}
			}
			const folder = "/folder-0"
			old := store.OpenJSONFile(store.Spec{
				Name: "autopilot-log.json", Kind: "key-value", Scope: "machine", Bounds: autopilotLogBounds,
			}, func() string { return s.dir + ".json" }, func(r *autopilotLogRecord) *wire.Date { return &r.Updated }, nowFunc)
			data, err := diskjson.Marshal(records)
			if err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(old.Path(), data, 0o600); err != nil {
				b.Fatal(err)
			}
			run := rec.Updated + 60
			b.Run("legacy/read", func(b *testing.B) { benchAutopilotLegacyRead(b, old, folder) })
			b.Run("folder/read", func(b *testing.B) { benchAutopilotFolderRead(b, s, folder) })
			b.Run("legacy/unchanged-pass", func(b *testing.B) { benchAutopilotLegacyPass(b, old, folder, run) })
			b.Run("folder/unchanged-pass", func(b *testing.B) {
				d := &Daemon{}
				d.autopilotLogFile = s
				for b.Loop() {
					d.autopilotSkip(folder, run, "capacity near")
				}
			})
		})
	}
}

func benchAutopilotLegacyRead(b *testing.B, old *store.JSONFile[autopilotLogRecord], folder string) {
	for b.Loop() {
		if feeds, err := old.Read(); err != nil || len(feeds[folder].Entries) != autopilotLogRuns {
			b.Fatal("legacy read failed", err)
		}
	}
}

func benchAutopilotFolderRead(b *testing.B, s *autopilotLogStore, folder string) {
	for b.Loop() {
		if feed, err := s.read(folder); err != nil || len(feed.Entries) != autopilotLogRuns {
			b.Fatal("folder read failed", err)
		}
	}
}

func benchAutopilotLegacyPass(b *testing.B, old *store.JSONFile[autopilotLogRecord], folder string, run wire.Date) {
	for b.Loop() {
		feeds, err := old.Read()
		if err != nil || autopilotRunHas(feeds[folder].Entries, run) {
			b.Fatal("unexpected legacy pass", err)
		}
		if err := old.Update(func(feeds map[string]autopilotLogRecord) error {
			entries := feeds[folder].Entries
			if autopilotRunHas(entries, run) || entries[0].Reason != "capacity near" {
				b.Fatal("unexpected legacy skip")
			}
			return nil
		}); err != nil {
			b.Fatal(err)
		}
	}
}
