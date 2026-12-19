package agentsd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type planningRecord struct {
	path     string
	snapshot lineage.Snapshot
}

type planningRecords map[string]planningRecord

func (records planningRecords) note(st lineage.Store, path string, s lineage.Snapshot, err error) { //nolint:gocritic // hugeParam: the body changes its own copy
	if err != nil {
		log.Printf("lineage planning: %q: %v", path, err)
	}
	if s.Ref == "" {
		return
	}
	s.Ref = st.Canon(wire.LineageNode{Kind: s.Type, Ref: s.Ref}).Ref
	if prior, found := records[s.Ref]; found {
		log.Printf("lineage planning: duplicate ref %s in %q and %q", s.Ref, prior.path, path)
		prior.snapshot.State = lineage.SnapshotDeleted
		records[s.Ref] = prior
		return
	}
	if err != nil {
		s.State = lineage.SnapshotDeleted
	}
	records[s.Ref] = planningRecord{path: path, snapshot: s}
}

// Poll the registered folders alongside the forge. The graph keeps the location and
// lane filter. The goal and rationale text stays in the source document.
func (d *Daemon) pollPlanningDocs(ctx context.Context, now time.Time) {
	st := d.lineage()
	records := planningRecords{}
	complete := true
	for _, folder := range d.Store.Folders() {
		if ctx.Err() != nil {
			return
		}
		path := store.FolderPath(folder.Folder)
		scope, err := wire.ParseRef(d.docRefPrefix(path) + "-")
		if err != nil {
			log.Printf("lineage planning: %s: %v", path, err)
			complete = false
			continue
		}
		err = readPlanningFolder(ctx, path, scope, func(rel string, s lineage.Snapshot, err error) {
			records.note(st, filepath.Join(path, filepath.FromSlash(rel)), s, err)
		})
		if err != nil {
			log.Printf("lineage planning: %s: %v", path, err)
			complete = false
		}
		if len(records) >= lineage.MostSnapshots {
			complete = false
			log.Printf("lineage planning: reached the graph snapshot limit")
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	records.save(st, now, complete)
}

func (records planningRecords) save(st lineage.Store, now time.Time, complete bool) {
	for ref := range records {
		snapshot := records[ref].snapshot
		if snapshot.State == lineage.SnapshotOpen {
			if old, ok := st.Snapshot(ref); !ok || !samePlanningDoc(&old, &snapshot) {
				putPlanningDoc(st, snapshot, now)
			}
		}
	}
	list := st.Snapshots()
	for i := range list {
		old := &list[i]
		if (old.Type != lineage.KindGoal && old.Type != lineage.KindLane) || old.State == lineage.SnapshotDeleted {
			continue
		}
		r, seen := records[old.Ref]
		if seen && r.snapshot.State == lineage.SnapshotDeleted || !seen && complete {
			putPlanningDoc(st, lineage.Snapshot{Ref: old.Ref, Type: old.Type, State: lineage.SnapshotDeleted}, now)
		}
	}
}

func samePlanningDoc(a, b *lineage.Snapshot) bool {
	return a.State == b.State && a.Title == b.Title && a.Path == b.Path &&
		a.Forge == b.Forge && a.Query == b.Query && a.Order == b.Order
}

func putPlanningDoc(st lineage.Store, s lineage.Snapshot, now time.Time) { //nolint:gocritic // hugeParam: the body changes its own copy
	s.UpdatedAt = wire.DateOf(now)
	if err := st.PutSnapshot(s); err != nil {
		log.Printf("lineage planning: store %s: %v", s.Ref, err)
	}
}

const (
	planningEntriesMost = 1000
	planningBytesMost   = 64 << 10
	planningPathMost    = 256
)

// planningRoots are where a folder keeps its goal and lane records, in the order they are
// looked for: docs/goals and docs/lanes, where Docs finds them too (#8021), then the legacy
// planning/goals and planning/lanes of a project that has not moved them. For each kind, the
// first folder that exists is read and the other is not, so a moved record has one ref.
var planningRoots = []string{"docs", "planning"}

func readPlanningFolder(ctx context.Context, folder string, scope wire.Ref, found func(string, lineage.Snapshot, error)) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	remaining := planningEntriesMost
	var problems []error
	for _, kind := range []string{lineage.KindGoal, lineage.KindLane} {
		dir, err := planningDir(root, kind)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if dir == "" {
			continue
		}
		problems = append(problems, walkPlanningDir(ctx, root, dir, &remaining, func(path string) error {
			rel := filepath.ToSlash(path)
			raw, err := readPlanningFile(root, path)
			if err != nil {
				return err
			}
			s, err := parsePlanningDoc(raw, rel, kind, scope)
			found(rel, s, err)
			return nil
		}))
	}
	return errors.Join(problems...)
}

// planningDir is the first of planningRoots with a folder for kind's records, or "" when none has.
func planningDir(root *os.Root, kind string) (string, error) {
	for _, top := range planningRoots {
		dir := filepath.Join(top, kind+"s")
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !info.IsDir() {
			continue
		}
		if err != nil {
			return "", err
		}
		return dir, nil
	}
	return "", nil
}

func walkPlanningDir(ctx context.Context, root *os.Root, dir string, remaining *int, visit func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := planningEntries(root, dir, *remaining+1)
	if err != nil {
		return err
	}
	if len(entries) > *remaining {
		return fmt.Errorf("%s: more than %d entries of goal and lane records", dir, planningEntriesMost)
	}
	*remaining -= len(entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var problems []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if len(path) < planningPathMost {
				problems = append(problems, walkPlanningDir(ctx, root, path, remaining, visit))
			}
		} else if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".md") {
			problems = append(problems, visit(path))
		}
	}
	return errors.Join(problems...)
}

func planningEntries(root *os.Root, path string, count int) ([]fs.DirEntry, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(count)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return entries, err
}

func readPlanningFile(root *os.Root, path string) ([]byte, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected a regular file", path)
	}
	return io.ReadAll(io.LimitReader(f, planningBytesMost+1))
}
