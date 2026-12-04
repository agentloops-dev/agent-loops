package controlplane

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// sizeListedFolder is a folder store that counts the keys its size listings give and fails a
// listing that reads files: a measurement needs sizes, not tags (#8415).
type sizeListedFolder struct {
	*store.Folder
	t      *testing.T
	listed int
}

func (f *sizeListedFolder) List(ctx context.Context, prefix string) ([]store.Key, error) {
	f.t.Errorf("a measurement listed %s with tags", prefix)
	return f.Folder.List(ctx, prefix)
}

func (f *sizeListedFolder) ListSizes(ctx context.Context, prefix string) ([]store.Key, error) {
	keys, err := f.Folder.ListSizes(ctx, prefix)
	f.listed += len(keys)
	return keys, err
}

func (f *sizeListedFolder) Unwrap() store.Store { return f.Folder }

// syntheticBus writes buses × perBus bus log records straight into a folder store's root.
func syntheticBus(t *testing.T, root string, buses, perBus int) {
	t.Helper()
	for b := range buses {
		dir := filepath.Join(root, "v1", "bus", fmt.Sprintf("b%d", b), "log")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for n := range perBus {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%06d", n)), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A store-size measurement of a large folder store, cold, lists sizes in batches with a pause
// after each (#8415): between two pauses it lists at most a batch and one folder's listing,
// and it reads no file to hash it. The report and the gauges count every record.
func TestAStoreSizeMeasurementIsPacedInBatches(t *testing.T) {
	t.Parallel()
	const buses, perBus = 6, 1500
	root := t.TempDir()
	syntheticBus(t, root, buses, perBus)

	folder := &sizeListedFolder{Folder: store.NewFolder(root), t: t}
	s, err := New(Config{Store: folder, PrivateKey: controllink.NewPrivateKey(), URL: "http://127.0.0.1:9"})
	if err != nil {
		t.Fatal(err)
	}
	waits, since, most := 0, 0, 0
	s.sizesWait = func(d time.Duration) bool {
		if d != storeSizesPause {
			t.Errorf("waited %v", d)
		}
		waits++
		most = max(most, folder.listed-since)
		since = folder.listed
		return true
	}
	ctx := context.Background()
	now := time.Now()
	if err := s.measureStores(ctx, now); err != nil {
		t.Fatal(err)
	}
	most = max(most, folder.listed-since)
	if most > storeSizesBatch+perBus {
		t.Errorf("listed %d keys between two pauses; at most %d", most, storeSizesBatch+perBus)
	}
	// Each record is listed once and counted once by the folder walk.
	if total := buses * perBus; waits < 2*total/storeSizesBatch {
		t.Errorf("%d pauses for %d records listed and counted", waits, total)
	}
	if n := folder.HashedByListing(); n != 0 {
		t.Errorf("the measurement read and hashed %d files", n)
	}
	last, _, err := s.readStoreSizes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bus := last.Stores["control.bus"]; bus.Records == nil || *bus.Records != buses*perBus || last.At.Time().IsZero() {
		t.Errorf("control.bus: %+v at %v", bus, last.At)
	}
	if files, _ := s.metrics.storeSize(); files < buses*perBus {
		t.Errorf("the gauges count %d files", files)
	}

	// A copy that stops part way keeps nothing: the last measurement stays, and the gauges
	// are not set from a part count.
	syntheticBus(t, root, buses+1, perBus)
	again := &sizeListedFolder{Folder: store.NewFolder(root), t: t}
	stopping, err := New(Config{Store: again, PrivateKey: controllink.NewPrivateKey(), URL: "http://127.0.0.1:9"})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stopping.sizesWait = func(time.Duration) bool {
		calls++
		return calls < 2
	}
	later := now.Add(storeSizesEvery + time.Minute)
	if err := stopping.measureStores(ctx, later); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("the stopped measurement waited %d times", calls)
	}
	kept, _, err := stopping.readStoreSizes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !kept.At.Time().Equal(last.At.Time()) || *kept.Stores["control.bus"].Records != buses*perBus {
		t.Errorf("a stopped measurement wrote %+v at %v", kept.Stores["control.bus"], kept.At)
	}
	if files, bytes := stopping.metrics.storeSize(); files != 0 || bytes != 0 {
		t.Errorf("a stopped measurement set the gauges: %d files, %d bytes", files, bytes)
	}
}
