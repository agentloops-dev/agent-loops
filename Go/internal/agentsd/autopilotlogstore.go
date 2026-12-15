package agentsd

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var autopilotLogBounds = store.Bounds{
	MaxRecordBytes: 512 << 10, MaxCount: 1000, MaxAge: store.MaxAge, Action: store.EvictOldest,
}

// autopilotLogStore keeps one file per folder. Its modification time is the
// record's Updated time, so the sweep can apply retention without decoding feeds.
type autopilotLogStore struct {
	dir     string
	mu      sync.Mutex
	count   int
	initErr error
}

func (d *Daemon) openAutopilotLog() *autopilotLogStore {
	s := &autopilotLogStore{dir: filepath.Join(d.Store.Loc.Root, "autopilot-log")}
	if _, err := s.sweep(nowFunc()); err != nil {
		log.Printf("autopilot activity: %v", err)
	}
	return s
}

func (s *autopilotLogStore) path(folder string) string {
	return filepath.Join(s.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(folder))))
}

func (s *autopilotLogStore) read(folder string) (autopilotLogRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initErr != nil {
		return autopilotLogRecord{}, s.initErr
	}
	rec, _, err := readAutopilotLog(s.path(folder), nowFunc())
	return rec, err
}

func readAutopilotLog(path string, at time.Time) (rec autopilotLogRecord, exists bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := diskjson.Unmarshal(data, &rec); err != nil {
		return autopilotLogRecord{}, true, err
	}
	if at.Sub(rec.Updated.Time()) >= autopilotLogBounds.MaxAge {
		return autopilotLogRecord{}, true, nil
	}
	return rec, true, nil
}

// update reads one feed. A pass that adds nothing returns before encoding or writing it.
func (s *autopilotLogStore) update(folder string, change func(*autopilotLogRecord) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initErr != nil {
		return s.initErr
	}
	at := nowFunc()
	path := s.path(folder)
	rec, exists, err := readAutopilotLog(path, at)
	if err != nil {
		return err
	}
	if !change(&rec) || at.Sub(rec.Updated.Time()) >= autopilotLogBounds.MaxAge {
		return nil
	}
	// Leave room between sweeps without letting a burst of new folders fill the disk.
	if !exists && s.count >= 2*autopilotLogBounds.MaxCount {
		return store.ErrLimit
	}
	if err := writeAutopilotLog(path, folder, rec); err != nil {
		return err
	}
	if !exists {
		s.count++
	}
	return nil
}

func writeAutopilotLog(path, folder string, rec autopilotLogRecord) error {
	data, err := diskjson.Marshal(rec)
	if err != nil {
		return err
	}
	if len(folder)+len(data) > autopilotLogBounds.MaxRecordBytes {
		return store.ErrLimit
	}
	// store-bounds: kind=document; count=1000; age=90d; applied=hourly sweep
	return store.WriteAtomicallyAt(path, data, 0o600, rec.Updated.Time())
}

// carryOver can retry after an interrupted migration. Each completed file takes
// precedence, and the legacy file stays until every record has been processed.
func (s *autopilotLogStore) carryOver(at time.Time) error {
	legacy := s.dir + ".json"
	data, err := os.ReadFile(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var records map[string]autopilotLogRecord
	if err := diskjson.Unmarshal(data, &records); err != nil {
		log.Printf("autopilot activity: setting aside unreadable legacy file: %v", err)
		return os.Rename(legacy, fmt.Sprintf("%s.corrupt-%d", legacy, at.Unix()))
	}
	for folder, rec := range records {
		if rec.Updated == 0 || rec.Updated.Time().After(at) {
			rec.Updated = wire.DateOf(at)
		}
		if at.Sub(rec.Updated.Time()) >= autopilotLogBounds.MaxAge {
			continue
		}
		path := s.path(folder)
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			continue
		}
		if err := writeAutopilotLog(path, folder, rec); err != nil {
			return err
		}
	}
	return os.Remove(legacy)
}

func (s *autopilotLogStore) sweep(at time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initErr = s.carryOver(at)
	if s.initErr != nil {
		return 0, s.initErr
	}
	files, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		s.count = 0
		return 0, nil
	}
	if err != nil {
		s.initErr = err
		return 0, err
	}
	var records []os.FileInfo
	for _, file := range files {
		name := file.Name()
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
				log.Printf("autopilot activity: removing temporary file: %v", err)
			}
			continue
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := file.Info()
		if err != nil {
			s.initErr = err
			return 0, err
		}
		if info.Mode().IsRegular() {
			records = append(records, info)
		}
	}
	s.count = len(records)
	slices.SortFunc(records, func(a, b os.FileInfo) int {
		return cmp.Or(b.ModTime().Compare(a.ModTime()), strings.Compare(b.Name(), a.Name()))
	})
	var sweepErr error
	for i, rec := range records {
		if i < autopilotLogBounds.MaxCount && at.Sub(rec.ModTime()) < autopilotLogBounds.MaxAge {
			continue
		}
		err := os.Remove(filepath.Join(s.dir, rec.Name()))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			s.count--
		} else {
			sweepErr = errors.Join(sweepErr, err)
		}
	}
	return len(records) - s.count, sweepErr
}
