package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// folderSize holds the counts of direct children. Child folders have their own
// stamps because a change in one does not change the stamp of its parent.
type folderSize struct {
	Stamp   stamp
	Files   int64
	Bytes   int64
	Folders []string
	Settled bool
}

// ErrStopped is a size count that its pace stopped: nothing it counted is kept.
var ErrStopped = errors.New("store: the size count was stopped")

// Stats counts regular files and their bytes, including lock files. It also
// saves the listing and size indexes on the control plane's size cadence.
func (f *Folder) Stats() (int64, int64, error) {
	return f.StatsPaced(nil)
}

// StatsPaced is Stats, with pace told after each folder how many entries it stat'ed or
// read there (#8415). It can wait, so a large store is counted in batches; false stops the
// count with ErrStopped, and the sizes and the checkpoint stay as they were. The checkpoint
// is written only when the indexes changed since it was last read or written.
func (f *Folder) StatsPaced(pace func(touched int) bool) (int64, int64, error) {
	f.loadCheckpoint.Do(f.readCheckpoint)
	f.statsMu.Lock()
	defer f.statsMu.Unlock()
	f.index.mu.Lock()
	f.index.statsCalls++
	f.index.mu.Unlock()

	info, err := os.Lstat(f.Root)
	if err != nil {
		return 0, 0, err
	}
	if info.Mode().IsRegular() {
		return 1, info.Size(), nil
	}
	if !info.IsDir() {
		return 0, 0, nil
	}

	cacheDir := filepath.Join(f.Root, checkpointDir)
	// Create the cache directory before reading the root stamp.
	_ = os.Mkdir(cacheDir, 0o700)
	info, err = os.Lstat(f.Root)
	if err != nil {
		return 0, 0, err
	}
	w := sizeWalk{next: make(map[string]folderSize, len(f.sizes)), pace: pace}
	files, size, err := f.sizeTree("", fileStamp(info), &w)
	if err == nil {
		changed := w.scanned || len(w.next) != len(f.sizes)
		f.sizes = w.next
		if changed || !f.checkpointCurrent() {
			f.writeCheckpoint(cacheDir)
		}
	}
	return files, size, err
}

// sizeWalk is one Stats pass: the sizes it found, whether it scanned any folder again, and
// its pace.
type sizeWalk struct {
	next    map[string]folderSize
	scanned bool
	pace    func(touched int) bool
}

func (f *Folder) sizeTree(rel string, st stamp, w *sizeWalk) (int64, int64, error) {
	dir := filepath.Join(f.Root, filepath.FromSlash(rel))
	entry, ok := f.sizes[rel]
	touched := len(entry.Folders)
	if !ok || !entry.Settled || entry.Stamp != st {
		before := f.sizeFileStats
		var err error
		entry, err = f.scanSize(rel, dir, st)
		if err != nil {
			return entry.Files, entry.Bytes, err
		}
		w.scanned = true
		touched = 1 + f.sizeFileStats - before + len(entry.Folders)
	}
	w.next[rel] = entry
	if w.pace != nil && !w.pace(touched) {
		return 0, 0, ErrStopped
	}
	files, size := entry.Files, entry.Bytes
	for _, name := range entry.Folders {
		child, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return files, size, err
		}
		if child.Mode().IsRegular() {
			files++
			size += child.Size()
		}
		if child.IsDir() {
			n, b, err := f.sizeTree(join(rel, name), fileStamp(child), w)
			files += n
			size += b
			if err != nil {
				return files, size, err
			}
		}
	}
	return files, size, nil
}

func (f *Folder) scanSize(rel, dir string, st stamp) (folderSize, error) {
	sum := folderSize{Stamp: st}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return sum, err
	}
	writing := false
	for _, entry := range entries {
		name := entry.Name()
		if rel == "" && name == checkpointDir && entry.IsDir() {
			continue
		}
		if entry.IsDir() {
			sum.Folders = append(sum.Folders, name)
		}
		if !entry.Type().IsRegular() {
			continue
		}
		f.sizeFileStats++
		info, err := entry.Info()
		if err != nil {
			return sum, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		sum.Files++
		sum.Bytes += info.Size()
		// A temporary file can still grow before its writer renames it.
		writing = writing || (strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp"))
	}
	if !writing && f.settled(st) {
		after, ok := stampOf(dir, false)
		sum.Settled = ok && after == st
	}
	return sum, nil
}
