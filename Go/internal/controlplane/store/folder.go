package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Folder is FolderStore: a store in a folder on one machine (contracts/store.md rule 5),
// the host app's single copy, or several copies on one server. A key is a file path; the
// entity tag is the SHA-256 of the file. The paths and the tags are the Swift store's, so
// either can read the other's folder. A write takes an advisory lock on <key>.lock,
// compares, writes a temporary file, syncs it, renames it into place and syncs the
// folder. Folders shared over NFS are not supported: advisory locks there cannot be
// trusted.
//
// Listing is paid for by what changed (#174), not by the size of the store: it walks
// only the folder the prefix names, and keeps each folder's stamp and each file's stamp
// with its tag. A folder whose stamp is unchanged is taken as it was; in one that
// changed, only files whose stamp changed are read and hashed again.
type Folder struct {
	Root           string
	index          *folderIndex
	now            func() time.Time
	loadCheckpoint sync.Once
	statsMu        sync.Mutex
	sizes          map[string]folderSize
	sizeFileStats  int // Regular-file stats during size scans, for tests.
	// checkpointGen is the index's gen that the checkpoint on disk holds, when
	// checkpointSaved; both under index.mu (#8415).
	checkpointGen   uint64
	checkpointSaved bool
	// checkpointWrites is how many checkpoints Stats wrote: for the tests.
	checkpointWrites int
	// folders keeps a Delete's removal of empty folders apart from a Put making its folder
	// and opening its lock (#2676): a Put holds it shared, a removal alone.
	folders sync.RWMutex
}

func NewFolder(root string) *Folder {
	return &Folder{Root: root, index: newFolderIndex(), now: time.Now}
}

// HashedByListing is how many files listing has read and hashed: for the tests.
func (f *Folder) HashedByListing() int {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	return f.index.hashed
}

// StatedByListing is how many entries listing has stat'ed in the folders under prefix, a
// folder's key ending in "/" (#6582): a folder whose stamp is unchanged stats none.
func (f *Folder) StatedByListing(prefix string) int {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	n := 0
	for folder, stated := range f.index.stated {
		if strings.HasPrefix(folder+"/", prefix) {
			n += stated
		}
	}
	return n
}

// file names the file of a key: no "..", no absolute path, no hidden name.
func (f *Folder) file(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") {
		return "", Unavailable("%s is not a key this store keeps", key)
	}
	for _, p := range strings.Split(key, "/") {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, ".") {
			return "", Unavailable("%s is not a key this store keeps", key)
		}
	}
	return filepath.Join(f.Root, filepath.FromSlash(key)), nil
}

func (f *Folder) Get(_ context.Context, key string) (*Object, error) {
	p, err := f.file(key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	// There and not readable (EIO, EACCES) is not absent (#171): absent would have the
	// member forgotten, and a browser delete its key.
	if err != nil {
		return nil, Unavailable("cannot read %s: %v", key, err)
	}
	return &Object{Data: data, ETag: SHA256Tag(data)}, nil
}

func (f *Folder) Put(_ context.Context, key string, data []byte, when Condition) (string, error) {
	p, err := f.file(key)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(p)
	f.folders.RLock()
	lock, err := makeLock(dir, p)
	f.folders.RUnlock()
	if err != nil {
		return "", Unavailable("cannot lock %s: %v", key, err)
	}
	defer lock.Close()
	if err := flock(lock, syscall.LOCK_EX); err != nil {
		return "", Unavailable("cannot lock %s: %v", key, err)
	}
	// Closing the file lets go of the lock too, so a failed unlock loses nothing.
	defer func() { _ = flock(lock, syscall.LOCK_UN) }()

	// Only a file that is not there is absent (#206): one there and unreadable is neither
	// overwritten as absent nor taken as some other version.
	if !when.IsAlways() {
		current, err := os.ReadFile(p)
		there := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", Unavailable("cannot read %s: %v", key, err)
		}
		if when.IsAbsent() && there {
			return "", &ConflictError{key}
		}
		if tag, ok := when.Matching(); ok && (!there || SHA256Tag(current) != tag) {
			return "", &ConflictError{key}
		}
	}
	tmp := filepath.Join(dir, "."+filepath.Base(p)+"."+randomHex(16)+".tmp")
	if err := writeSynced(tmp, data); err != nil {
		os.Remove(tmp)
		return "", Unavailable("cannot write %s: %v", key, err)
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", Unavailable("cannot move %s into place: %v", key, err)
	}
	// The rename is kept only once its folder is synced too.
	d, err := os.Open(dir)
	if err != nil {
		return "", Unavailable("cannot sync the folder of %s: %v", key, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return "", Unavailable("cannot sync the folder of %s: %v", key, err)
	}
	tag := SHA256Tag(data)
	// Known already, so the next listing need not read it back.
	if st, ok := stampOf(p, false); ok {
		f.index.know(key, st, tag, false)
	}
	return tag, nil
}

// makeLock makes the key's folder and opens its lock. Another copy's Delete of the
// folder's last other key may remove the folder, or one above it, while it is made or
// before the lock is opened (#2293, #2676): then it is made again. That fails as not
// there, as there already (MkdirAll's check after its mkdir) or, on macOS, as an invalid
// argument (a file opened in a folder being removed). Once the lock is there, the folder
// is not empty, and stays.
func makeLock(dir, p string) (*os.File, error) {
	for try := 0; ; try++ {
		err := os.MkdirAll(dir, 0o700)
		var lock *os.File
		if err == nil {
			// store-bounds: not a store: the folder store's own lock file, inside the kind's interface
			lock, err = os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
		}
		gone := errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EINVAL)
		if err == nil || !gone || try == 4 {
			return lock, err
		}
	}
}

func flock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if err != syscall.EINTR {
			return err
		}
	}
}

func writeSynced(path string, data []byte) error {
	// store-bounds: not a store: the folder store's own write, inside the kind's interface
	w, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		w.Close()
		return err
	}
	if err := w.Sync(); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func (f *Folder) Delete(_ context.Context, key string) error {
	p, err := f.file(key)
	if err != nil {
		return err
	}
	os.Remove(p)
	os.Remove(p + ".lock")
	f.index.forget(key)
	f.folders.Lock()
	f.removeEmptyFolders(filepath.Dir(p))
	f.folders.Unlock()
	return nil
}

// removeEmptyFolders removes dir and each folder above it that is empty, up to the root
// (#2293): a key's folder, such as an hour's of v1/usage/hours/, goes with its last key, so
// a List does not walk a folder for each hour there ever was.
func (f *Folder) removeEmptyFolders(dir string) {
	root := filepath.Clean(f.Root)
	for dir = filepath.Clean(dir); strings.HasPrefix(dir, root+string(filepath.Separator)); dir = filepath.Dir(dir) {
		// Only an empty folder goes: one with a key, or a write's lock, stays.
		if os.Remove(dir) != nil {
			return
		}
	}
}

// List walks the folder the prefix names, or the one it ends in: v1/clients/ walks
// v1/clients, v1/codes/ab walks v1/codes and keeps the keys starting ab.
func (f *Folder) List(_ context.Context, prefix string) ([]Key, error) {
	return f.list(prefix, true)
}

// ListSizes lists keys and file sizes without reading file contents.
func (f *Folder) ListSizes(_ context.Context, prefix string) ([]Key, error) {
	return f.list(prefix, false)
}

func (f *Folder) list(prefix string, tags bool) ([]Key, error) {
	f.loadCheckpoint.Do(f.readCheckpoint)
	parts := strings.FieldsFunc(prefix, func(r rune) bool { return r == '/' })
	if !strings.HasSuffix(prefix, "/") && prefix != "" && len(parts) > 0 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 0 && parts[0] == checkpointDir {
		return []Key{}, nil
	}
	var keys []Key
	f.walk(strings.Join(parts, "/"), &keys, tags)
	out := []Key{}
	for _, k := range keys {
		if strings.HasPrefix(k.Key, prefix) {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Folders reads the one folder the prefix names, and only its entries' names and types:
// no file under it is listed or stat'ed (#6569). A prefix that names no folder has none.
func (f *Folder) Folders(_ context.Context, prefix string) ([]string, error) {
	dir := f.Root
	if folder := strings.TrimSuffix(prefix, "/"); folder != "" {
		p, err := f.file(folder)
		if err != nil {
			return nil, err
		}
		dir = p
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, Unavailable("cannot read %s: %v", prefix, err)
	}
	var names []string
	for _, e := range entries {
		// As a listing walks: no hidden name, and a link is not followed.
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// RemoveLeftovers removes what a copy that stopped mid-write left behind, and probes it
// never deleted: temporary files, probe keys and locks with no key beside them, all
// changed before before. It says how many it removed. It reads each folder's names once,
// and stats only a name that can be a leftover (#6585): a store of many keys with their
// locks costs one read of each folder, not a stat of each file.
func (f *Folder) RemoveLeftovers(before time.Time) int {
	return f.removeLeftoversIn("", f.Root, before)
}

// StatsCalls is how many times Stats has walked the folder: for the tests.
func (f *Folder) StatsCalls() int {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	return f.index.statsCalls
}

// LeftoverReads is how many folders RemoveLeftovers has read: for the tests.
func (f *Folder) LeftoverReads() int {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	return f.index.leftoverReads
}

// LeftoverStats is how many names RemoveLeftovers has stat'ed: for the tests.
func (f *Folder) LeftoverStats() int {
	f.index.mu.Lock()
	defer f.index.mu.Unlock()
	return f.index.leftoverStats
}

// removeLeftoversIn is RemoveLeftovers in one folder, rel from the root (p on disk), and
// in those under it. A folder whose stamp is what the last pass saw, and which held no
// leftover that was waiting to age or be released, is not read again (#8316): only its
// sub-folders are stat'ed. A folder is read again when its stamp moves (a name added or
// removed, by this copy or another), when it was not settled, when a waiting leftover has
// become old enough, and on a fresh process, which knows nothing.
func (f *Folder) removeLeftoversIn(rel, p string, before time.Time) int {
	st, ok := stampOf(p, rel == "")
	if !ok || !st.IsDir {
		f.index.forgetSwept(rel)
		return 0
	}
	if m, known := f.index.swept(rel); known && m.Stamp == st && (m.Waiting.IsZero() || !m.Waiting.Before(before)) {
		removed := 0
		for _, name := range m.Folders {
			removed += f.removeLeftoversIn(join(rel, name), filepath.Join(p, name), before)
		}
		return removed
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0
	}
	f.index.mu.Lock()
	f.index.leftoverReads++
	f.index.mu.Unlock()
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		names[e.Name()] = true
	}
	probes := rel == "probe" || strings.HasPrefix(rel, "probe/")
	removed := 0
	m := sweptFolder{Stamp: st}
	retry := false
	var subs []string
	for _, e := range entries {
		name := e.Name()
		// Not followed: a link could lead out of the store.
		if e.IsDir() {
			subs = append(subs, name)
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		lock := strings.HasSuffix(name, ".lock")
		switch {
		case strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp"), probes:
		case lock && !names[strings.TrimSuffix(name, ".lock")]:
		default:
			continue
		}
		done, modified := f.removeLeftover(filepath.Join(p, name), lock, before)
		switch {
		case done:
			removed++
			f.index.forget(join(rel, name))
		case modified.IsZero():
			// Held, or gone and made again: look at it next pass.
			retry = true
		case m.Waiting.IsZero() || modified.Before(m.Waiting):
			m.Waiting = modified
		}
	}
	m.Folders = subs
	// As a listing does: a folder that changed within the clock's grain of now could
	// change again with the same stamp, so it is read again next time.
	if after, ok := stampOf(p, rel == ""); ok && after == st && f.settled(st) && !retry && removed == 0 {
		f.index.keepSwept(rel, &m)
	} else {
		f.index.forgetSwept(rel)
	}
	for _, name := range subs {
		removed += f.removeLeftoversIn(join(rel, name), filepath.Join(p, name), before)
	}
	return removed
}

// removeLeftover removes one name that can be a leftover, when it changed before before
// and, for a lock, nobody holds it and its key is still not there.
func (f *Folder) removeLeftover(p string, lock bool, before time.Time) (bool, time.Time) {
	f.index.mu.Lock()
	f.index.leftoverStats++
	f.index.mu.Unlock()
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false, time.Time{}
	}
	if !info.ModTime().Before(before) {
		// Too young: when it is old enough is when the folder is read again.
		return false, info.ModTime()
	}
	if lock {
		// Only a lock nobody holds: one held is a write under way.
		l, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			return false, time.Time{}
		}
		defer l.Close()
		if syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return false, time.Time{}
		}
		// A write may have made the key since the folder was read.
		if _, err := os.Lstat(strings.TrimSuffix(p, ".lock")); err == nil {
			return false, time.Time{}
		}
	}
	return os.Remove(p) == nil, time.Time{}
}

// walk lists one folder and those under it, from what is known where nothing changed.
func (f *Folder) walk(folder string, keys *[]Key, tags bool) {
	p := f.Root
	if folder != "" {
		p = filepath.Join(f.Root, filepath.FromSlash(folder))
	}
	// The root may be a link (a temporary folder is); nothing under it is followed.
	st, ok := stampOf(p, folder == "")
	if !ok || !st.IsDir {
		f.index.forgetFolder(folder)
		return
	}
	l, known := f.index.listing(folder)
	if !known || l.Stamp != st || !l.Settled || (tags && !l.Tagged) {
		l = f.scan(folder, p, st, tags)
	}
	for _, e := range l.Files {
		*keys = append(*keys, Key{join(folder, e.Name), e.ETag, e.Size})
	}
	for _, name := range l.Folders {
		f.walk(join(folder, name), keys, tags)
	}
}

// scan reads a folder that changed: its entries again, and a file only if its stamp
// moved.
func (f *Folder) scan(folder, p string, st stamp, tags bool) listing {
	entries, err := os.ReadDir(p)
	l := listing{Stamp: st, Tagged: tags}
	incomplete := err != nil
	stated := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".lock") {
			continue
		}
		key := join(folder, name)
		file := filepath.Join(p, name)
		// Not followed: a link could lead out of the store.
		entry, ok := stampOf(file, false)
		stated++
		if !ok {
			incomplete = true
			continue
		}
		switch {
		case entry.IsDir:
			l.Folders = append(l.Folders, name)
		case entry.IsFile:
			if !tags {
				l.Files = append(l.Files, named{Name: name, Size: entry.Size})
			} else if tag, ok := f.index.etag(key, entry); ok {
				l.Files = append(l.Files, named{name, tag, entry.Size})
			} else if data, err := os.ReadFile(file); err == nil {
				tag := SHA256Tag(data)
				f.index.know(key, entry, tag, true)
				l.Files = append(l.Files, named{name, tag, int64(len(data))})
			} else {
				// There and unreadable (EACCES, EIO) is listed all the same (#206): left
				// out, its member would be refused as unknown and a browser delete its
				// key. The tag is no file's hash, so whoever lists it reads it, fails, and
				// keeps what they held. It is not remembered: it is tried again.
				incomplete = true
				l.Files = append(l.Files, named{name, unreadableTag(entry), entry.Size})
			}
		}
	}
	// A folder changed within the clock's grain of now could change again with the same
	// time; it is scanned again next time rather than trusted. So is one holding a file
	// that could not be read: a chmod changes neither stamp.
	if !incomplete && f.settled(st) {
		after, ok := stampOf(p, folder == "")
		l.Settled = ok && after == st
	}
	f.index.keep(folder, &l, stated)
	return l
}

func (f *Folder) settled(st stamp) bool {
	return time.Unix(0, st.Modified).Before(f.now().Add(-2 * time.Second))
}

func join(folder, name string) string {
	if folder == "" {
		return name
	}
	return folder + "/" + name
}

// unreadableTag is what a file listed and not readable is tagged with: never a hash, so
// never matched. The same words as Swift's.
func unreadableTag(s stamp) string {
	modified := time.Unix(0, s.Modified)
	return fmt.Sprintf(`"unreadable-%d-%d-%d.%d"`, s.Inode, s.Size, modified.Unix(), modified.Nanosecond())
}

// stamp is StoreStamp: what a file or folder is, as lstat says, enough to tell it
// changed without reading it.
type stamp struct {
	Inode    uint64
	Size     int64
	Modified int64
	Changed  int64
	Device   uint64
	IsDir    bool
	IsFile   bool
}

func stampOf(p string, following bool) (stamp, bool) {
	stat := os.Lstat
	if following {
		stat = os.Stat
	}
	info, err := stat(p)
	if err != nil {
		return stamp{}, false
	}
	return fileStamp(info), true
}

func fileStamp(info fs.FileInfo) stamp {
	s := stamp{Size: info.Size(), Modified: info.ModTime().UnixNano(), IsDir: info.IsDir(), IsFile: info.Mode().IsRegular()}
	if sys, ok := info.Sys().(*syscall.Stat_t); ok {
		s.Inode = uint64(sys.Ino)
		s.Device = uint64(sys.Dev)
		s.Changed = changeTime(sys)
	}
	return s
}

type named struct {
	Name, ETag string
	Size       int64
}

type listing struct {
	Stamp stamp
	// Changed long enough ago that the same stamp means the same entries.
	Settled bool
	Tagged  bool
	Files   []named
	Folders []string
}

type knownFile struct {
	Stamp stamp
	ETag  string
}

// folderIndex is FolderIndex: what a folder store knows of its files between listings
// (#174), by folder.
type folderIndex struct {
	mu      sync.Mutex
	files   map[string]map[string]knownFile
	folders map[string]listing
	hashed  int
	// statsCalls is how many times Stats has walked the folder: for the tests.
	statsCalls int
	// leftoverStats is how many names RemoveLeftovers has stat'ed: for the tests.
	leftoverStats int
	// leftoverReads is how many folders RemoveLeftovers has read: for the tests.
	leftoverReads int
	// sweptFolders is what the last leftovers pass saw of each folder (#8316).
	sweptFolders map[string]sweptFolder
	// stated is how many entries each folder's scans have stat'ed: for the tests.
	stated map[string]int
	// gen counts changes to files and folders, so Stats writes a checkpoint only when
	// the index differs from the one on disk (#8415).
	gen uint64
}

// sweptFolder is a folder the leftovers pass read and found nothing to remove in: its
// stamp, its sub-folders, and the oldest change of a leftover that was too young to
// remove (zero when none waits).
type sweptFolder struct {
	Stamp   stamp
	Waiting time.Time
	Folders []string
}

func (x *folderIndex) swept(folder string) (sweptFolder, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	m, ok := x.sweptFolders[folder]
	return m, ok
}

func (x *folderIndex) keepSwept(folder string, m *sweptFolder) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.sweptFolders == nil {
		x.sweptFolders = map[string]sweptFolder{}
	}
	x.sweptFolders[folder] = *m
}

func (x *folderIndex) forgetSwept(folder string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.sweptFolders, folder)
}

func newFolderIndex() *folderIndex {
	return &folderIndex{files: map[string]map[string]knownFile{}, folders: map[string]listing{}, stated: map[string]int{}}
}

func split(key string) (string, string) {
	return strings.TrimSuffix(path.Dir(key), "."), path.Base(key)
}

func (x *folderIndex) etag(key string, s stamp) (string, bool) {
	folder, name := split(key)
	x.mu.Lock()
	defer x.mu.Unlock()
	k, ok := x.files[folder][name]
	if !ok || k.Stamp != s {
		return "", false
	}
	return k.ETag, true
}

func (x *folderIndex) know(key string, s stamp, etag string, hashed bool) {
	folder, name := split(key)
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.files[folder] == nil {
		x.files[folder] = map[string]knownFile{}
	}
	x.files[folder][name] = knownFile{s, etag}
	x.gen++
	if hashed {
		x.hashed++
	}
}

func (x *folderIndex) forget(key string) {
	folder, name := split(key)
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.files[folder], name)
	x.gen++
}

func (x *folderIndex) listing(folder string) (listing, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	l, ok := x.folders[folder]
	return l, ok
}

// keep holds a folder scanned again, which stat'ed stated entries; files no longer in it
// are forgotten.
func (x *folderIndex) keep(folder string, l *listing, stated int) {
	present := map[string]bool{}
	for _, e := range l.Files {
		present[e.Name] = true
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.folders[folder] = *l
	x.gen++
	x.stated[folder] += stated
	for name := range x.files[folder] {
		if !present[name] {
			delete(x.files[folder], name)
		}
	}
}

// forgetFolder forgets a folder that is gone, and everything under it.
func (x *folderIndex) forgetFolder(folder string) {
	inside := folder + "/"
	x.mu.Lock()
	defer x.mu.Unlock()
	x.gen++
	for k := range x.folders {
		if k == folder || strings.HasPrefix(k, inside) {
			delete(x.folders, k)
		}
	}
	for k := range x.files {
		if k == folder || strings.HasPrefix(k, inside) {
			delete(x.files, k)
		}
	}
}

// LockFolder serializes a multi-record operation across copies of a folder store.
func (f *Folder) LockFolder(ctx context.Context, key string) (func(), error) {
	p, err := f.file(key)
	if err != nil {
		return nil, err
	}
	f.folders.RLock()
	lock, err := makeLock(filepath.Dir(p), p)
	f.folders.RUnlock()
	if err != nil {
		return nil, Unavailable("cannot lock %s: %v", key, err)
	}
	if err := flock(lock, syscall.LOCK_EX); err != nil {
		_ = lock.Close()
		return nil, Unavailable("cannot lock %s: %v", key, err)
	}
	if err := ctx.Err(); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}
