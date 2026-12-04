package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"io"
	"maps"
	"os"
	"path/filepath"
)

const (
	checkpointDir = ".folder-index"
	// store-bounds: not a store: one replaceable checkpoint of the folder store's index, bounded below
	checkpointFile = "v1"
	checkpointMost = 64 << 20
)

type folderCheckpoint struct {
	Listings map[string]listing
	Files    map[string]map[string]knownFile
	Sizes    map[string]folderSize
}

// readCheckpoint is called once before the first listing or size scan. No
// entry is used until its directory or file stamp matches the file system.
func (f *Folder) readCheckpoint() {
	dir := filepath.Join(f.Root, checkpointDir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	p := filepath.Join(dir, checkpointFile)
	info, err = os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > checkpointMost {
		return
	}
	in, err := os.Open(p)
	if err != nil {
		return
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, checkpointMost+1))
	if err != nil || len(data) <= sha256.Size || len(data) > checkpointMost {
		return
	}
	payload, checksum := data[sha256.Size:], data[:sha256.Size]
	hash := sha256.Sum256(payload)
	if !bytes.Equal(hash[:], checksum) {
		return
	}
	var saved folderCheckpoint
	if gob.NewDecoder(bytes.NewReader(payload)).Decode(&saved) != nil {
		return
	}

	f.sizes = saved.Sizes
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	// What is on disk is what was read. A tag a Put added before it is not in the file, so
	// the next pass that changes nothing else need not write it: it is found again by hashing.
	defer func() { f.checkpointGen, f.checkpointSaved = f.index.gen, true }()
	maps.Copy(f.index.folders, saved.Listings)
	for rel, files := range saved.Files {
		if len(files) == 0 {
			continue
		}
		// Put may already have added tags before the first listing.
		maps.Copy(files, f.index.files[rel])
		f.index.files[rel] = files
	}
}

// checkpointCurrent says the checkpoint on disk holds the index as it is now: nothing was
// learned or forgotten since it was read or written.
func (f *Folder) checkpointCurrent() bool {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	return f.checkpointSaved && f.checkpointGen == f.index.gen
}

func (f *Folder) writeCheckpoint(dir string) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	saved := folderCheckpoint{
		Listings: make(map[string]listing),
		Files:    make(map[string]map[string]knownFile),
		Sizes:    f.sizes,
	}
	f.index.mu.Lock()
	gen := f.index.gen
	// Stats visited every live directory. Omit index entries for removed paths.
	for rel := range f.sizes {
		if l, ok := f.index.folders[rel]; ok {
			saved.Listings[rel] = l
			if files := f.index.files[rel]; len(files) > 0 {
				saved.Files[rel] = maps.Clone(files)
			}
		}
	}
	f.index.mu.Unlock()

	var data bytes.Buffer
	data.Write(make([]byte, sha256.Size))
	if gob.NewEncoder(&data).Encode(saved) != nil || data.Len() > checkpointMost {
		return
	}
	hash := sha256.Sum256(data.Bytes()[sha256.Size:])
	copy(data.Bytes(), hash[:])
	tmp := filepath.Join(dir, ".index."+randomHex(16)+".tmp")
	if writeSynced(tmp, data.Bytes()) == nil {
		// A lost checkpoint costs a scan. It is safe to omit a directory sync.
		if os.Rename(tmp, filepath.Join(dir, checkpointFile)) == nil {
			f.index.mu.Lock()
			f.checkpointGen, f.checkpointSaved = gen, true
			f.checkpointWrites++
			f.index.mu.Unlock()
		}
	}
	_ = os.Remove(tmp)
}
