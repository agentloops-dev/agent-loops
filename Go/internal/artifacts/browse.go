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

// Browse selects one bounded page of project records. A cursor advances over inspected
// IDs, including non-matches, so a sparse filter can return an empty page with a next cursor.
type Browse struct {
	Topic, Name, Kind, Label, After string
	Since                           time.Time
	Limit                           int
}

func (s *Store) Browse(ctx context.Context, q Browse) ([]Record, string, error) {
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
	ids, err := store.Folders(ctx, s.records, s.dir())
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
		if rec != nil && q.matches(*rec) {
			rows = append(rows, *rec)
		}
		if (len(rows) == limit || i+1 == end) && i+1 < len(ids) {
			return rows, ids[i], nil
		}
	}
	return rows, "", nil
}

func (q Browse) matches(rec Record) bool {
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
