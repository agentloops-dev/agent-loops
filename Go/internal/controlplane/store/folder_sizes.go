package store

import (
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

// Stats counts regular files and their bytes, including lock files. It also
// saves the listing and size indexes on the control plane's size cadence.
func (f *Folder) Stats() (int64, int64, error) {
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
	next := make(map[string]folderSize, len(f.sizes))
	files, size, err := f.sizeTree("", fileStamp(info), next)
	if err == nil {
		f.sizes = next
		f.writeCheckpoint(cacheDir)
	}
	return files, size, err
}

func (f *Folder) sizeTree(rel string, st stamp, next map[string]folderSize) (int64, int64, error) {
	dir := filepath.Join(f.Root, filepath.FromSlash(rel))
	entry, ok := f.sizes[rel]
	if !ok || !entry.Settled || entry.Stamp != st {
		var err error
		entry, err = f.scanSize(rel, dir, st)
		if err != nil {
			return entry.Files, entry.Bytes, err
		}
	}
	next[rel] = entry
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
			n, b, err := f.sizeTree(join(rel, name), fileStamp(child), next)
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
