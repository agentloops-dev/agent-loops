package artifacts

import (
	"context"
	"slices"
	"strings"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Browse selects one bounded page of one project's records. It lists only that project's
// IDs (the project index, below), so a project's page holds its own rows, not the store's
// (#8382). A cursor advances over inspected IDs, including non-matches, so a sparse filter can
// return an empty page with a next cursor.
type Browse struct {
	Topic, Name, Kind, Label, After string
	Since                           time.Time
	Limit                           int
}

func (s *Store) Browse(ctx context.Context, q Browse) ([]Record, string, error) { //nolint:gocritic // exported API: changing it changes callers in other packages (#9349)
	if err := checkTopic(q.Topic); err != nil {
		return nil, "", err
	}
	if q.After != "" {
		if err := checkID(q.After); err != nil {
			return nil, "", err
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultVersionsLimit
	}
	limit = min(limit, MaxVersionsLimit)
	ids, err := s.projectIDs(ctx, q.Topic)
	if err != nil {
		return nil, "", err
	}
	start, found := slices.BinarySearch(ids, q.After)
	if found {
		start++
	}
	end := min(len(ids), start+MaxVersionsLimit)
	rows := make([]Record, 0, limit)
	for i := start; i < end; i++ {
		rec, _, err := s.read(ctx, ids[i])
		if err != nil {
			return nil, "", err
		}
		// The record is the truth: a marker with no record, or under another project, goes
		// (the next reconcile writes the record's own).
		if rec == nil || rec.Topic != q.Topic {
			if err := s.records.Delete(ctx, s.projectsDir()+q.Topic+"/"+ids[i]); err != nil {
				return nil, "", err
			}
		}
		if rec != nil && q.matches(rec) {
			rows = append(rows, *rec)
		}
		if (len(rows) == limit || i+1 == end) && i+1 < len(ids) {
			return rows, ids[i], nil
		}
	}
	return rows, "", nil
}

// The project index (#8382): one marker per artifact under its project's folder, so a browse
// lists one project's IDs, not the store's. A create writes the marker after the artifact's
// first record, so a failed create, or one that lost the ID to another project, writes none; a
// record's topic never changes, so a marker never moves.
//
// A browse reads each marker's record: a marker with no record, or under another project, is
// deleted there. A record with no marker (made by an older build, or a create that stopped
// between its two writes) can only be found by listing every record, so that is done at most
// once each ReconcileEvery in a process, by a browse (there is no timer): such a record shows
// on the process's first browse after that interval.
//
// store-bounds: kind=document; count=10000 markers, one per artifact; size=2B a row; age=until-deleted; applied=on write (refused)
func (s *Store) projectsDir() string { return s.prefix + "by-topic/" }

// ReconcileEvery is how often a process lists every record to mend the project index.
const ReconcileEvery = 15 * time.Minute

func (s *Store) indexProject(ctx context.Context, topic, id string) error {
	if _, err := s.records.Put(ctx, s.projectsDir()+topic+"/"+id, []byte("{}"), store.Absent); err != nil && !store.IsConflict(err) {
		return err
	}
	return nil
}

// projectIDs lists one project's artifact IDs, sorted: one listing of its markers, after the
// whole index is reconciled when that is due.
func (s *Store) projectIDs(ctx context.Context, topic string) ([]string, error) {
	if err := s.reconcileProjects(ctx); err != nil {
		return nil, err
	}
	dir := s.projectsDir() + topic + "/"
	keys, err := s.records.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		if id := strings.TrimPrefix(k.Key, dir); checkID(id) == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// markedProjects maps each marked ID to its markers' projects, and deletes each marker with
// no record.
func (s *Store) markedProjects(ctx context.Context, keys []store.Key, records []string) (map[string][]string, error) {
	marked := make(map[string][]string, len(keys))
	for _, k := range keys {
		t, id, ok := strings.Cut(strings.TrimPrefix(k.Key, s.projectsDir()), "/")
		if !ok || checkTopic(t) != nil || checkID(id) != nil {
			continue
		}
		if _, found := slices.BinarySearch(records, id); !found {
			if err := s.records.Delete(ctx, k.Key); err != nil {
				return nil, err
			}
			continue
		}
		marked[id] = append(marked[id], t)
	}
	return marked, nil
}

// mendMarkers leaves id with one marker, under its record's project.
func (s *Store) mendMarkers(ctx context.Context, id string, topics []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rec, _, err := s.read(ctx, id)
	if err != nil || rec == nil {
		return err
	}
	for _, t := range topics {
		if t != rec.Topic {
			if err := s.records.Delete(ctx, s.projectsDir()+t+"/"+id); err != nil {
				return err
			}
		}
	}
	return s.indexProject(ctx, rec.Topic, rec.ID)
}

// reconcileProjects, when due, writes the marker of each record that has none and deletes each
// marker with no record, or not under its record's project. Two listings, and a read for each
// record with no marker or more than one; all of it is bounded by MaxArtifacts.
func (s *Store) reconcileProjects(ctx context.Context) error {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	if !s.reconciledAt.IsZero() && s.now().Sub(s.reconciledAt) < ReconcileEvery {
		return nil
	}
	// The markers first: a marker is written after its record, so each listed marker's
	// record is in the listing of records that follows.
	keys, err := s.records.List(ctx, s.projectsDir())
	if err != nil {
		return err
	}
	records, err := store.Folders(ctx, s.records, s.dir())
	if err != nil {
		return err
	}
	marked, err := s.markedProjects(ctx, keys, records)
	if err != nil {
		return err
	}
	for _, id := range records {
		if len(marked[id]) == 1 {
			continue
		}
		if err := s.mendMarkers(ctx, id, marked[id]); err != nil {
			return err
		}
	}
	s.reconciledAt = s.now()
	return nil
}

func (q *Browse) matches(rec *Record) bool {
	if rec.Topic != q.Topic || rec.Deleted || rec.Updated.Before(q.Since) ||
		q.Kind != "" && rec.Kind != q.Kind || !strings.Contains(strings.ToLower(rec.Name), strings.ToLower(q.Name)) {
		return false
	}
	_, hasLabel := rec.Labels[q.Label]
	return q.Label == "" || hasLabel
}

// RestoreBranch checks the named branch before appending a tracked checkout restore.
func (s *Store) RestoreBranch(ctx context.Context, name, selected Ref, head blobstore.Digest, author, branch string) (Record, Version, error) {
	rec, old, err := s.Get(ctx, selected)
	if err != nil {
		return Record{}, Version{}, err
	}
	if rec.ID != name.ID || rec.Topic != name.Topic || old.Tombstone {
		return Record{}, Version{}, ErrNotFound
	}
	if branch != "" && (rec.Source == nil || rec.Source.Mode != Tracked || old.Branch != branch) {
		return Record{}, Version{}, ErrInvalid
	}
	if branch == "" && rec.Source != nil && rec.Source.Mode == Tracked {
		for name, state := range rec.Branches {
			if state.Head == head {
				branch = name
				break
			}
		}
		if branch == "" {
			return Record{}, Version{}, &store.ConflictError{Key: s.recordKey(rec.ID)}
		}
	}
	if !rec.matchesHead(branch, head) || rec.Deleted {
		return Record{}, Version{}, &store.ConflictError{Key: s.recordKey(rec.ID)}
	}
	data, err := s.Content(ctx, old)
	if err != nil {
		return Record{}, Version{}, err
	}
	p := Put{Topic: name.Topic, ID: name.ID, Author: author, Parents: []blobstore.Digest{head}, expectedHead: head, Source: rec.Source, Branch: branch, Restored: true}
	for i, layer := range old.Layers {
		p.Layers = append(p.Layers, Layer{MediaType: layer.MediaType, Title: layer.Annotations[ocispec.AnnotationTitle], Data: data[i]})
	}
	rec, version, _, err := s.Put(ctx, p)
	return rec, version, err
}
