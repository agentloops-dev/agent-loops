package artifacts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
)

func searchIDs(t *testing.T, s *Store, q Search) []string {
	t.Helper()
	hits, err := s.Search(context.Background(), q)
	if err != nil {
		t.Fatalf("search %+v: %v", q, err)
	}
	ids := make([]string, 0, len(hits))
	for i := range hits {
		ids = append(ids, hits[i].Record.ID)
	}
	return ids
}

func TestSearchFindsTheHeadsTextAndNameInOneProject(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Kind: "document", Author: "person:alex", Layers: doc("# Plan\nMove the walrus to the store.")})
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "notes", Name: "Walrus notes", Kind: "document", Author: "person:alex", Layers: doc("nothing here")})
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "build", Kind: "binary", Author: "person:alex",
		Layers: []Layer{{MediaType: "application/octet-stream", Title: "walrus.bin", Data: []byte("walrus")}}})
	mustPut(t, s, &Put{Topic: "other", ID: "elsewhere", Kind: "document", Author: "person:alex", Layers: doc("walrus")})

	// The name ranks first; binary bytes and another project are not searched.
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "walrus"}); !slices.Equal(got, []string{"notes", "plan"}) {
		t.Fatalf("walrus: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "walrus", Kind: "binary"}); len(got) != 0 {
		t.Fatalf("binary: %v", got)
	}
	// Every word must match, and one word being typed matches as a prefix.
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "walrus store"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("two words: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "wal"}); !slices.Equal(got, []string{"notes", "plan"}) {
		t.Fatalf("prefix: %v", got)
	}

	// A new head replaces the old text: the index follows each put.
	rec, _ := s.Record(context.Background(), "agent-loops", "plan")
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Author: "session:a", Capture: "settled", Parents: []blobstore.Digest{rec.Head}, Layers: doc("# Plan\nThe otter went.")})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "walrus store"}); len(got) != 0 {
		t.Fatalf("old text: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "otter"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("new text: %v", got)
	}

	// A tombstone head has no text.
	rec, _ = s.Record(context.Background(), "agent-loops", "plan")
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Author: "person:alex", Tombstone: true, Parents: []blobstore.Digest{rec.Head}})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "otter"}); len(got) != 0 {
		t.Fatalf("tombstone: %v", got)
	}
}

func TestSearchIndexIsBuiltAgainFromTheStore(t *testing.T) {
	t.Parallel()
	s, blobs, records := newStore(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Kind: "document", Author: "person:alex", Layers: doc("heron")})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "heron"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("first build: %v", got)
	}

	// Another process writes the same store: this index has not seen it.
	other := New(blobs, records, "v1/artifacts/")
	mustPut(t, other, &Put{Topic: "agent-loops", ID: "report", Kind: "document", Author: "person:alex", Layers: doc("heron count")})
	rec, _ := other.Record(context.Background(), "agent-loops", "plan")
	mustPut(t, other, &Put{Topic: "agent-loops", ID: "plan", Author: "person:alex", Parents: []blobstore.Digest{rec.Head}, Layers: doc("egret")})
	// A hit whose head moved is still answered as the store has it, and indexed again.
	hits, err := s.Search(context.Background(), Search{Topic: "agent-loops", Text: "heron"})
	if err != nil || len(hits) != 1 || hits[0].Record.Head == rec.Head {
		t.Fatalf("stale hit: %+v %v", hits, err)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "heron"}); len(got) != 0 {
		t.Fatalf("after reindex: %v", got)
	}

	clock = clock.Add(IndexMaxAge)
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "heron"}); !slices.Equal(got, []string{"report"}) {
		t.Fatalf("rebuilt: %v", got)
	}
}

func TestSearchIsBounded(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	long := strings.Repeat("filler ", MaxIndexedText/7) + "needle"
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "long", Kind: "document", Author: "person:alex", Layers: doc(long)})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "needle"}); len(got) != 0 {
		t.Fatalf("past the per-artifact bound: %v", got)
	}
	for _, text := range []string{"", "  ", strings.Repeat("x", MaxSearchQuery+1)} {
		if _, err := s.Search(context.Background(), Search{Topic: "agent-loops", Text: text}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", text, err)
		}
	}
}

func TestIndexHoldsItsBoundsUnderConcurrentCommits(t *testing.T) {
	t.Parallel()
	b, err := bleve.NewMemOnly(indexMapping())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	// Nearly full: each writer read room for a whole artifact before any of them committed.
	idx := &index{bleve: b, docs: map[string]indexed{"full": {text: MaxIndexText - MaxIndexedText}}, text: MaxIndexText - MaxIndexedText}
	text := strings.Repeat("é", MaxIndexedText/2)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if err := idx.commit(&Record{ID: fmt.Sprintf("a%d", i), Versions: 1}, &indexDoc{Topic: "t", Name: "n", Text: text}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	sum := 0
	for _, d := range idx.docs {
		sum += d.text
	}
	if idx.text > MaxIndexText || sum != idx.text {
		t.Fatalf("text %d (sum %d), bound %d", idx.text, sum, MaxIndexText)
	}

	// Past MaxIndexed a new artifact is not indexed; one it holds is still updated.
	for i := len(idx.docs); i < MaxIndexed; i++ {
		idx.docs[fmt.Sprintf("x%d", i)] = indexed{}
	}
	if err := idx.commit(&Record{ID: "new", Versions: 1}, &indexDoc{Topic: "t", Name: "n"}); err != nil || len(idx.docs) != MaxIndexed {
		t.Fatalf("count: %d %v", len(idx.docs), err)
	}
	if _, ok := idx.docs["new"]; ok {
		t.Fatal("indexed past MaxIndexed")
	}
	if err := idx.commit(&Record{ID: "a0", Head: "sha256:x", Versions: 2}, &indexDoc{Topic: "t", Name: "n"}); err != nil || idx.docs["a0"].head != "sha256:x" {
		t.Fatalf("update: %+v %v", idx.docs["a0"], err)
	}
	// An older record, read before that put, does not replace it.
	if err := idx.commit(&Record{ID: "a0", Head: "sha256:old", Versions: 1}, &indexDoc{Topic: "t", Name: "n"}); err != nil || idx.docs["a0"].head != "sha256:x" {
		t.Fatalf("older: %+v %v", idx.docs["a0"], err)
	}
}

func TestCutTextKeepsWholeRunes(t *testing.T) {
	t.Parallel()
	if got := cutText("aé", 2); got != "a" {
		t.Fatalf("%q", got)
	}
	if got := cutText("abc", 5); got != "abc" {
		t.Fatalf("%q", got)
	}
	// A negative n panicked at text[:n] (#8913).
	if got := cutText("abc", -1); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestPutsDuringABuildAreIndexedWhenItEnds(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Kind: "document", Author: "person:alex", Layers: doc("heron")})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "heron"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("first: %v", got)
	}
	clock := time.Now().Add(IndexMaxAge)
	s.now = func() time.Time { return clock }

	// As a build runs: a put that the build may have read before it is noted, not indexed.
	s.indexState.Lock()
	s.pending = map[string]bool{}
	s.indexState.Unlock()
	rec, _ := s.Record(ctx, "agent-loops", "plan")
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Author: "person:alex", Parents: []blobstore.Digest{rec.Head}, Layers: doc("egret")})
	s.indexState.Lock()
	noted := s.pending["plan"]
	s.pending = nil
	s.indexState.Unlock()
	if !noted {
		t.Fatal("the put was not noted")
	}

	// The build's end indexes the store's head, and a replay of the older record changes nothing.
	idx, err := s.searchIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.reindexInto(ctx, idx, &rec); err != nil {
		t.Fatal(err)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "egret"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("new head: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "heron"}); len(got) != 0 {
		t.Fatalf("old head came back: %v", got)
	}

	// More puts than a build notes: the next search builds again from the store.
	s.indexState.Lock()
	s.pending = map[string]bool{}
	for i := range MaxPending {
		s.pending[fmt.Sprintf("p%d", i)] = true
	}
	s.indexState.Unlock()
	rec, _ = s.Record(ctx, "agent-loops", "plan")
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "plan", Author: "person:alex", Parents: []blobstore.Digest{rec.Head}, Layers: doc("ibis")})
	s.indexState.Lock()
	lost, size := s.pendingLost, len(s.pending)
	s.indexState.Unlock()
	if !lost || size != MaxPending {
		t.Fatalf("lost %v, pending %d", lost, size)
	}
	clock = clock.Add(IndexMaxAge)
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "ibis"}); !slices.Equal(got, []string{"plan"}) {
		t.Fatalf("after overflow: %v", got)
	}
}

// The issue's reproduction (#8381): 60 artifacts match the text with equal scores, and the
// only one with the label ranks last; the label chooses before the page is cut.
func TestSearchFiltersByLabelBeforeThePageIsCut(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	for i := range 60 {
		mustPut(t, s, &Put{Topic: "agent-loops", ID: fmt.Sprintf("a%02d", i), Kind: "document", Author: "person:alex", Layers: doc("kestrel")})
	}
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "z-rare", Kind: "document", Author: "person:alex",
		Labels: map[string]string{"release": "1.0"}, Layers: doc("kestrel")})
	mustPut(t, s, &Put{Topic: "other", ID: "z-other", Kind: "document", Author: "person:alex",
		Labels: map[string]string{"release": "1.0"}, Layers: doc("kestrel")})

	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "kestrel"}); len(got) != DefaultSearchLimit || slices.Contains(got, "z-rare") {
		t.Fatalf("unfiltered page: %d %v", len(got), got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "kestrel", Label: "release"}); !slices.Equal(got, []string{"z-rare"}) {
		t.Fatalf("label: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "kestrel", Label: "release", Kind: "binary"}); len(got) != 0 {
		t.Fatalf("label and another kind: %v", got)
	}
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "kestrel", Label: "missing"}); len(got) != 0 {
		t.Fatalf("a label nothing has: %v", got)
	}

	// The index follows a put that takes the label off.
	rec, _ := s.Record(context.Background(), "agent-loops", "z-rare")
	mustPut(t, s, &Put{Topic: "agent-loops", ID: "z-rare", Author: "person:alex", Labels: map[string]string{},
		Parents: []blobstore.Digest{rec.Head}, Layers: doc("kestrel")})
	if got := searchIDs(t, s, Search{Topic: "agent-loops", Text: "kestrel", Label: "release"}); len(got) != 0 {
		t.Fatalf("label taken off: %v", got)
	}
}
