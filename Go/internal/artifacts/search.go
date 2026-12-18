package artifacts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"mime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/keyword"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/standard"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	verified "github.com/agentloops-dev/agent-loops/Go/internal/verified/artifacts"
)

// The full-text index (#5961, spec 5713 §5 "Index"): Bleve over each artifact's head, its
// name and the text of its text files. It is derived: it lives in memory, is built from the
// store when the first search needs it, follows each put, and is built again from the store
// when it is older than IndexMaxAge, so a write that another process made is found then. The
// store stays the truth: a search reads each hit's record again and answers what is there now.

// Bounds (data principles: every store is bounded).
const (
	// MaxIndexedText is the most text of one artifact the index takes; the rest is not found.
	MaxIndexedText = 64 << 10
	// MaxIndexText is the most text the whole index takes; past it an artifact is found by
	// its name only.
	MaxIndexText = 64 << 20
	// MaxIndexed is the most artifacts the index holds: the store's own bound, held here too,
	// as the store's count is not checked under one lock across processes.
	MaxIndexed = MaxArtifacts
	// MaxPending is the most puts a build notes to index again when it ends; past it the
	// next search builds the index again.
	MaxPending = 1000
	// MaxSearchQuery is the longest query, in bytes.
	MaxSearchQuery = 256
	// DefaultSearchLimit and MaxSearchLimit are a page of Search.
	DefaultSearchLimit = 50
	MaxSearchLimit     = 100
	// IndexMaxAge is how old the index may be before a search builds it again from the store.
	IndexMaxAge = 15 * time.Minute
)

// Search is one query of the index, in one project.
// Topic, Kind and Label (a label key the artifact has) are part of the query, so they
// choose what is ranked before a page is cut (#8381).
type Search struct {
	Topic, Text, Kind, Label string
	Limit                    int
}

// Hit is one artifact that matches, with the record as it is in the store now.
type Hit struct {
	Record Record
	Score  float64
}

type indexed struct {
	head blobstore.Digest
	// versions is the record's count when it was indexed: a commit of an older record (a
	// replay or a search that read before a put) never replaces a newer one.
	versions int
	text     int
}

// index is the Bleve index of one store, and what it holds.
type index struct {
	mu    sync.Mutex
	bleve bleve.Index
	built time.Time
	docs  map[string]indexed
	text  int
}

type indexDoc struct {
	Topic  string   `json:"topic"`
	Kind   string   `json:"kind"`
	Labels []string `json:"labels,omitempty"`
	Name   string   `json:"name"`
	Text   string   `json:"text"`
}

func indexMapping() mapping.IndexMapping {
	keywordField := bleve.NewTextFieldMapping()
	keywordField.Analyzer = keyword.Name
	keywordField.IncludeTermVectors = false
	textField := bleve.NewTextFieldMapping()
	textField.Analyzer = standard.Name
	textField.Store = false
	textField.IncludeTermVectors = false
	doc := bleve.NewDocumentMapping()
	doc.AddFieldMappingsAt("topic", keywordField)
	doc.AddFieldMappingsAt("kind", keywordField)
	doc.AddFieldMappingsAt("labels", keywordField)
	doc.AddFieldMappingsAt("name", textField)
	doc.AddFieldMappingsAt("text", textField)
	m := bleve.NewIndexMapping()
	m.DefaultMapping = doc
	m.DefaultAnalyzer = standard.Name
	m.StoreDynamic = false
	m.IndexDynamic = false
	return m
}

// Search answers the artifacts of a project whose name or text matches, best first.
func (s *Store) Search(ctx context.Context, q Search) ([]Hit, error) {
	if err := checkTopic(q.Topic); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(q.Text)
	if text == "" || len(text) > MaxSearchQuery {
		return nil, fmt.Errorf("%w: a search is 1 to %d bytes", ErrInvalid, MaxSearchQuery)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	limit = min(limit, MaxSearchLimit)
	var idx *index
	var result *bleve.SearchResult
	for range 2 {
		var err error
		if idx, err = s.searchIndex(ctx); err != nil {
			return nil, err
		}
		idx.mu.Lock()
		result, err = idx.bleve.SearchInContext(ctx, searchRequest(q, text, limit))
		idx.mu.Unlock()
		if errors.Is(err, bleve.ErrorIndexClosed) {
			// A build replaced it between the two: search the new one.
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	if result == nil {
		return nil, bleve.ErrorIndexClosed
	}
	hits := make([]Hit, 0, len(result.Hits))
	for _, h := range result.Hits {
		rec, _, err := s.read(ctx, h.ID)
		if err != nil {
			return nil, err
		}
		if rec == nil || rec.Deleted || rec.Topic != q.Topic {
			s.Unindex(h.ID)
			continue
		}
		if idx.headOf(h.ID) != rec.Head {
			// Another process moved it: index what is there now, and answer it if it still
			// matches on the next search.
			_ = s.Reindex(ctx, *rec)
		}
		if _, has := rec.Labels[q.Label]; q.Kind != "" && rec.Kind != q.Kind || q.Label != "" && !has {
			continue
		}
		hits = append(hits, Hit{Record: *rec, Score: h.Score})
	}
	return hits, nil
}

func searchRequest(q Search, text string, limit int) *bleve.SearchRequest {
	must := []query.Query{}
	for field, term := range map[string]string{"topic": q.Topic, "kind": q.Kind, "labels": q.Label} {
		if term != "" {
			termQuery := bleve.NewTermQuery(term)
			termQuery.SetField(field)
			must = append(must, termQuery)
		}
	}
	var should []query.Query
	for _, field := range []string{"name", "text"} {
		match := bleve.NewMatchQuery(text)
		match.SetField(field)
		match.SetOperator(query.MatchQueryOperatorAnd)
		if field == "name" {
			match.SetBoost(2)
		}
		should = append(should, match)
		// The last word as a prefix, so a word being typed finds what it starts.
		words := strings.Fields(strings.ToLower(text))
		if last := words[len(words)-1]; len(words) == 1 && utf8.RuneCountInString(last) >= 2 {
			prefix := bleve.NewPrefixQuery(last)
			prefix.SetField(field)
			should = append(should, prefix)
		}
	}
	must = append(must, bleve.NewDisjunctionQuery(should...))
	request := bleve.NewSearchRequestOptions(bleve.NewConjunctionQuery(must...), limit, 0, false)
	request.SortBy([]string{"-_score", "_id"})
	return request
}

// searchIndex is the store's index, built from the store when there is none or it is old.
// indexMu lets one build run at a time; indexState guards the pointer and the pending ids, so
// a put never waits for a build.
func (s *Store) searchIndex(ctx context.Context) (*index, error) {
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	s.indexState.Lock()
	current := s.index
	if current != nil && s.now().Sub(current.built) < IndexMaxAge {
		s.indexState.Unlock()
		return current, nil
	}
	s.pending, s.pendingLost = map[string]bool{}, false
	s.indexState.Unlock()
	idx, err := s.buildIndex(ctx)
	s.indexState.Lock()
	pending, lost := s.pending, s.pendingLost
	s.pending, s.pendingLost = nil, false
	if err == nil {
		if lost {
			// More puts came than it notes: this index serves until the next search, which
			// builds it again from the store.
			idx.built = time.Time{}
			pending = nil
		}
		s.index = idx
	}
	s.indexState.Unlock()
	if err != nil {
		return nil, err
	}
	if current != nil {
		current.mu.Lock()
		_ = current.bleve.Close()
		current.mu.Unlock()
	}
	// A put that ended while the build read the store may have been read before it: index
	// what the store has now.
	for id := range pending {
		rec, _, err := s.read(ctx, id)
		if err != nil {
			return nil, err
		}
		if rec == nil {
			idx.remove(id)
			continue
		}
		if err := s.reindexInto(ctx, idx, rec); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

// buildIndex reads every record in the store and indexes its head.
func (s *Store) buildIndex(ctx context.Context) (*index, error) {
	b, err := bleve.NewMemOnly(indexMapping())
	if err != nil {
		return nil, err
	}
	idx := &index{bleve: b, built: s.now(), docs: map[string]indexed{}}
	ids, err := store.Folders(ctx, s.records, s.dir())
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	batch := b.NewBatch()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			_ = b.Close()
			return nil, err
		}
		rec, _, err := s.read(ctx, id)
		if err != nil {
			_ = b.Close()
			return nil, err
		}
		if rec == nil || rec.Deleted {
			continue
		}
		if len(idx.docs) >= MaxIndexed {
			break
		}
		doc, err := s.indexDocument(ctx, rec, idx.text)
		if err != nil {
			_ = b.Close()
			return nil, err
		}
		doc.Text = cutText(doc.Text, max(0, MaxIndexText-idx.text))
		if err := batch.Index(rec.ID, doc); err != nil {
			_ = b.Close()
			return nil, err
		}
		idx.docs[rec.ID] = indexed{head: rec.Head, versions: rec.Versions, text: len(doc.Text)}
		idx.text += len(doc.Text)
		if batch.Size() >= 200 {
			if err := b.Batch(batch); err != nil {
				_ = b.Close()
				return nil, err
			}
			batch.Reset()
		}
	}
	if err := b.Batch(batch); err != nil {
		_ = b.Close()
		return nil, err
	}
	return idx, nil
}

// Reindex puts an artifact's head in the index, if there is one: a put calls it, and a
// search that found an old head. During a build it notes the id for the build instead.
func (s *Store) Reindex(ctx context.Context, rec Record) error { //nolint:gocritic // exported API: changing it changes callers in other packages (#9349)
	s.indexState.Lock()
	idx := s.index
	if s.pending != nil {
		if len(s.pending) < MaxPending {
			s.pending[rec.ID] = true
		} else {
			s.pendingLost = true
		}
		idx = nil
	}
	s.indexState.Unlock()
	if idx == nil {
		return nil
	}
	return s.reindexInto(ctx, idx, &rec)
}

func (s *Store) reindexInto(ctx context.Context, idx *index, rec *Record) error {
	if rec.Deleted {
		idx.remove(rec.ID)
		return nil
	}
	idx.mu.Lock()
	used := idx.text - idx.docs[rec.ID].text
	idx.mu.Unlock()
	doc, err := s.indexDocument(ctx, rec, used)
	if err != nil {
		return err
	}
	return idx.commit(rec, &doc)
}

// commit puts doc, rec's head, in the index under its lock, and holds the bounds there: the
// text another commit took while this one read its files is taken off the room again (doc's
// text is cut to what is left), and a new artifact past MaxIndexed is not indexed. A record
// older than the one indexed is left out.
func (idx *index) commit(rec *Record, doc *indexDoc) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	had, known := idx.docs[rec.ID]
	if known && rec.Versions < had.versions || !known && len(idx.docs) >= MaxIndexed {
		return nil
	}
	room := max(0, MaxIndexText-(idx.text-had.text))
	doc.Text = cutText(doc.Text, room)
	if err := idx.bleve.Index(rec.ID, *doc); err != nil {
		return err
	}
	idx.text += len(doc.Text) - had.text
	idx.docs[rec.ID] = indexed{head: rec.Head, versions: rec.Versions, text: len(doc.Text)}
	return nil
}

// cutText is at most n bytes of text, cut at a rune's start (proved in package verified/artifacts).
func cutText(text string, n int) string { return verified.CutText(text, n) }

// Unindex takes an artifact out of the index.
func (s *Store) Unindex(id string) {
	s.indexState.Lock()
	idx := s.index
	s.indexState.Unlock()
	if idx != nil {
		idx.remove(id)
	}
}

func (idx *index) remove(id string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	_ = idx.bleve.Delete(id)
	idx.text -= idx.docs[id].text
	delete(idx.docs, id)
}

func (idx *index) headOf(id string) blobstore.Digest {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.docs[id].head
}

// indexDocument is what the index keeps of an artifact's head: its name, and the text of its
// text files up to MaxIndexedText, or none once the index holds MaxIndexText (used is what
// it holds without this artifact).
func (s *Store) indexDocument(ctx context.Context, rec *Record, used int) (indexDoc, error) {
	doc := indexDoc{Topic: rec.Topic, Kind: rec.Kind, Labels: slices.Sorted(maps.Keys(rec.Labels)), Name: rec.Name}
	room := min(MaxIndexedText, MaxIndexText-used)
	if room <= 0 || rec.Head == "" {
		return doc, nil
	}
	manifest, err := s.manifest(ctx, rec.Head)
	if errors.Is(err, ErrNotFound) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	if manifest.ArtifactType == tombstoneType {
		return doc, nil
	}
	var text strings.Builder
	for _, l := range visibleLayers(manifest.Layers) {
		if text.Len() >= room {
			break
		}
		if !isText(l.MediaType) || l.Size > MaxPutBytes {
			continue
		}
		data, err := s.blobs.Get(ctx, blobstore.Digest(l.Digest))
		if errors.Is(err, blobstore.ErrNotFound) {
			continue
		}
		if err != nil {
			return doc, err
		}
		if !utf8.Valid(data) {
			continue
		}
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		text.Write(data[:min(len(data), room-text.Len())])
	}
	doc.Text = cutText(strings.ToValidUTF8(text.String(), ""), room)
	return doc, nil
}

// isText is a file type whose bytes are text a person reads.
func isText(mediaType string) bool {
	t, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	switch {
	case strings.HasPrefix(t, "text/"), strings.HasSuffix(t, "+json"), strings.HasSuffix(t, "+xml"), strings.HasSuffix(t, "+yaml"):
		return true
	}
	switch t {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "application/toml",
		"application/javascript", "application/x-sh", "application/sql", "image/svg+xml":
		return true
	}
	return false
}
