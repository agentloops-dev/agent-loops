package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFolderCheckpointAfterRestart(t *testing.T) {
	root := t.TempDir()
	reopen := func() *Folder {
		f := NewFolder(root)
		f.now = func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) }
		return f
	}

	first := reopen()
	for _, key := range []string{"v1/bus/log/a", "v1/bus/log/b", "v1/other/c"} {
		_, err := first.Put(ctx, key, []byte(key), Absent)
		must(t, err)
	}
	want, err := first.List(ctx, "v1/")
	must(t, err)
	wantFiles, wantBytes, err := first.Stats()
	must(t, err)
	if wantFiles != 6 {
		t.Fatalf("expected three records and three locks, got %d files", wantFiles)
	}

	second := reopen()
	got, err := second.List(ctx, "v1/")
	must(t, err)
	if !slices.Equal(got, want) || second.StatedByListing("v1/") != 0 {
		t.Fatalf("listing after restart: %v, %d entry stats", got, second.StatedByListing("v1/"))
	}
	files, size, err := second.Stats()
	must(t, err)
	if files != wantFiles || size != wantBytes || second.sizeFileStats != 0 {
		t.Fatalf("size after restart: %d files, %d bytes, %d file stats", files, size, second.sizeFileStats)
	}

	// A different writer replaces a record, removes one, and adds one at a new
	// name. The unchanged sibling folder still needs no scan.
	writer := NewFolder(root)
	newData := []byte("a different size")
	tag, err := writer.Put(ctx, "v1/bus/log/a", newData, Always)
	must(t, err)
	must(t, writer.Delete(ctx, "v1/bus/log/b"))
	newTag, err := writer.Put(ctx, "v1/bus/log/d", []byte("d"), Absent)
	must(t, err)
	want = []Key{
		{Key: "v1/bus/log/a", ETag: tag, Size: int64(len(newData))},
		{Key: "v1/bus/log/d", ETag: newTag, Size: 1},
		want[2],
	}

	third := reopen()
	sizes, err := third.ListSizes(ctx, "v1/")
	must(t, err)
	if len(sizes) != len(want) {
		t.Fatalf("size listing = %v", sizes)
	}
	for i, key := range sizes {
		if key.Key != want[i].Key || key.Size != want[i].Size {
			t.Fatalf("size listing entry = %v, want key and size from %v", key, want[i])
		}
	}
	got, err = third.List(ctx, "v1/")
	must(t, err)
	if !slices.Equal(got, want) || third.HashedByListing() != 2 || third.StatedByListing("v1/other/") != 0 {
		t.Fatalf("listing after changes: %v, %d hashes, %d sibling stats",
			got, third.HashedByListing(), third.StatedByListing("v1/other/"))
	}
	files, size, err = third.Stats()
	must(t, err)
	wantBytes = want[0].Size + want[1].Size + want[2].Size
	if files != wantFiles || size != wantBytes || third.sizeFileStats != 4 {
		t.Fatalf("size after changes: %d files, %d bytes, %d file stats", files, size, third.sizeFileStats)
	}

	// Leave an intact header and some data, but change a payload byte. A fresh
	// copy must scan and hash the records from the store.
	scratch, err := os.OpenRoot(root)
	must(t, err)
	t.Cleanup(func() { must(t, scratch.Close()) })
	p := filepath.Join(checkpointDir, checkpointFile)
	data, err := scratch.ReadFile(p)
	must(t, err)
	data[len(data)-1] ^= 1
	must(t, scratch.WriteFile(p, data, 0o600))

	fourth := reopen()
	got, err = fourth.List(ctx, "v1/")
	must(t, err)
	if !slices.Equal(got, want) || fourth.HashedByListing() != 3 {
		t.Fatalf("listing with a corrupt checkpoint: %v, %d hashes", got, fourth.HashedByListing())
	}
	files, size, err = fourth.Stats()
	must(t, err)
	if files != wantFiles || size != wantBytes || fourth.sizeFileStats != 6 {
		t.Fatalf("size with a corrupt checkpoint: %d files, %d bytes, %d file stats", files, size, fourth.sizeFileStats)
	}
}
