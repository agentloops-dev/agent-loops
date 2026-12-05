package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A paced count of a folder store tells its pace each folder's work, so a caller can wait
// between batches; one it stops keeps no sizes and writes no checkpoint. A count that finds
// nothing changed writes no checkpoint, also after a restart (#8415).
func TestFolderStatsPacedAndCheckpointOnlyOnChange(t *testing.T) {
	const folders, perFolder = 8, 200
	root := t.TempDir()
	for d := range folders {
		dir := filepath.Join(root, "v1", fmt.Sprintf("f%d", d))
		must(t, os.MkdirAll(dir, 0o700))
		for n := range perFolder {
			must(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", n)), []byte("12345"), 0o600))
		}
	}
	open := func() *Folder {
		f := NewFolder(root)
		f.now = func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) }
		return f
	}

	// Stopped after the third folder: nothing is kept.
	f := open()
	calls := 0
	_, _, err := f.StatsPaced(func(int) bool { calls++; return calls < 3 })
	if !errors.Is(err, ErrStopped) || calls != 3 || len(f.sizes) != 0 || f.checkpointWrites != 0 {
		t.Fatalf("stopped count: %v after %d calls, %d sizes kept, %d checkpoints", err, calls, len(f.sizes), f.checkpointWrites)
	}
	if _, err := os.Stat(filepath.Join(root, checkpointDir, checkpointFile)); !os.IsNotExist(err) {
		t.Fatalf("a stopped count wrote a checkpoint: %v", err)
	}

	// Cold, after a measurement's listing: each call is one folder's work, at most its
	// entries and the folder itself.
	_, err = f.ListSizes(ctx, "v1/")
	must(t, err)
	touched, most := 0, 0
	files, size, err := f.StatsPaced(func(n int) bool { touched += n; most = max(most, n); return true })
	must(t, err)
	if files != folders*perFolder || size != 5*folders*perFolder {
		t.Fatalf("counted %d files, %d bytes", files, size)
	}
	if touched < folders*perFolder || most > perFolder+folders+1 {
		t.Fatalf("cold count touched %d, at most %d in one folder", touched, most)
	}
	if f.checkpointWrites != 1 {
		t.Fatalf("cold count wrote %d checkpoints", f.checkpointWrites)
	}

	// Warm and unchanged: no file stat'ed, no checkpoint written.
	stats := f.sizeFileStats
	_, _, err = f.Stats()
	must(t, err)
	if f.sizeFileStats != stats || f.checkpointWrites != 1 {
		t.Fatalf("unchanged count: %d file stats, %d checkpoints", f.sizeFileStats-stats, f.checkpointWrites)
	}

	// After a restart the checkpoint read is current: nothing to write.
	f = open()
	_, err = f.ListSizes(ctx, "v1/")
	must(t, err)
	_, _, err = f.Stats()
	must(t, err)
	if f.sizeFileStats != 0 || f.checkpointWrites != 0 {
		t.Fatalf("after restart: %d file stats, %d checkpoints", f.sizeFileStats, f.checkpointWrites)
	}

	// A changed entry is written once.
	_, err = f.Put(ctx, "v1/f0/new", []byte("x"), Absent)
	must(t, err)
	_, _, err = f.Stats()
	must(t, err)
	if f.checkpointWrites != 1 {
		t.Fatalf("after a change: %d checkpoints", f.checkpointWrites)
	}
}
