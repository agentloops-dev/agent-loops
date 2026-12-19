package artifacts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// countingStore counts the record reads and listings a browse makes.
type countingStore struct {
	store.Store
	gets, lists, pages atomic.Int64
}

// s3Page is the most keys one S3 ListObjectsV2 page answers.
const s3Page = 1000

func (c *countingStore) Get(ctx context.Context, key string) (*store.Object, error) {
	c.gets.Add(1)
	return c.Store.Get(ctx, key)
}

func (c *countingStore) List(ctx context.Context, prefix string) ([]store.Key, error) {
	c.lists.Add(1)
	keys, err := c.Store.List(ctx, prefix)
	c.pages.Add(int64(max(1, (len(keys)+s3Page-1)/s3Page)))
	return keys, err
}

// The Mac MVP review's volume (#8382): 2,261 artifacts in 101 projects, 21 in the one browsed.
func fillReviewStore(t *testing.T, s *Store) {
	t.Helper()
	for i := range 2240 {
		mustPut(t, s, &Put{Topic: fmt.Sprintf("other-%03d", i%100), ID: fmt.Sprintf("o-%04d", i), Kind: "document", Author: "person:a", Layers: doc("x")})
	}
	for i := range 21 {
		mustPut(t, s, &Put{Topic: "relay", ID: fmt.Sprintf("r-%02d", i), Kind: "document", Author: "person:a", Layers: doc("x")})
	}
}

func browseAll(t *testing.T, s *Store, q *Browse) (pages [][]Record) {
	t.Helper()
	for {
		rows, next, err := s.Browse(context.Background(), *q)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, rows)
		if next == "" {
			return pages
		}
		if next == q.After {
			t.Fatalf("cursor did not move: %q", next)
		}
		q.After = next
	}
}

func TestBrowseReturnsOneProjectsRowsOnOnePage(t *testing.T) {
	t.Parallel()
	counted := &countingStore{Store: store.NewMemory()}
	s := New(blobstore.NewKeyed(counted, "v1/artifacts/"), counted, "v1/artifacts/")
	fillReviewStore(t, s)

	measure := func(name string, q Browse) [][]Record {
		t.Helper()
		counted.gets.Store(0)
		counted.lists.Store(0)
		counted.pages.Store(0)
		pages := browseAll(t, s, &q)
		t.Logf("%s: %d listings, %d S3 list pages (at most), %d reads", name, counted.lists.Load(), counted.pages.Load(), counted.gets.Load())
		return pages
	}
	// The first browse in a process reconciles the index: every marker and every record listed
	// once (on the memory store, Folders lists each record's keys, so its page count is high).
	pages := measure("first browse", Browse{Topic: "relay", Limit: 50})
	if len(pages) != 1 || len(pages[0]) != 21 || pages[0][0].ID != "r-00" || pages[0][20].ID != "r-20" {
		t.Fatalf("pages %d, first page %d rows", len(pages), len(pages[0]))
	}
	if gets := counted.gets.Load(); gets != 21 {
		t.Fatalf("first browse reads %d", gets)
	}
	// Steady state: one listing of the project's 21 markers (one S3 page) and one read a row,
	// nothing of the other 100 projects' 2,240 artifacts.
	pages = measure("steady state", Browse{Topic: "relay", Limit: 50})
	if len(pages) != 1 || len(pages[0]) != 21 {
		t.Fatalf("pages %d", len(pages))
	}
	if gets, lists, s3 := counted.gets.Load(), counted.lists.Load(), counted.pages.Load(); gets != 21 || lists != 1 || s3 != 1 {
		t.Fatalf("gets %d, lists %d, pages %d", gets, lists, s3)
	}

	// The cursor is stable across pages and a put made between them.
	rows, next, err := s.Browse(context.Background(), Browse{Topic: "relay", Limit: 10})
	if err != nil || len(rows) != 10 || next != "r-09" {
		t.Fatalf("%d %q %v", len(rows), next, err)
	}
	mustPut(t, s, &Put{Topic: "relay", ID: "r-00a", Kind: "document", Author: "person:a", Layers: doc("x")})
	mustPut(t, s, &Put{Topic: "relay", ID: "r-99", Kind: "image", Author: "person:a", Layers: doc("x")})
	var seen []string
	for _, page := range browseAll(t, s, &Browse{Topic: "relay", Limit: 10, After: next}) {
		for _, rec := range page {
			seen = append(seen, rec.ID)
		}
	}
	if len(seen) != 12 || seen[0] != "r-10" || seen[11] != "r-99" {
		t.Fatalf("%v", seen)
	}

	// Filters still apply within the project.
	pages = browseAll(t, s, &Browse{Topic: "relay", Kind: "image"})
	if len(pages) != 1 || len(pages[0]) != 1 || pages[0][0].ID != "r-99" {
		t.Fatalf("%+v", pages)
	}
	if pages := browseAll(t, s, &Browse{Topic: "nobody"}); len(pages) != 1 || len(pages[0]) != 0 {
		t.Fatalf("%+v", pages)
	}
}

func markers(t *testing.T, records store.Store) []string {
	t.Helper()
	keys, err := records.List(context.Background(), "v1/artifacts/by-topic/")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, strings.TrimPrefix(k.Key, "v1/artifacts/by-topic/"))
	}
	return out
}

// A store, or a mixed deploy, with artifacts an older build made: no markers. Every browse
// reconciles, so one made after another browse shows too, not only those made before the first.
func TestBrowseShowsArtifactsAnOlderWriterMade(t *testing.T) {
	t.Parallel()
	s, _, records := newStore(t)
	ctx := context.Background()
	older := func(topic, id string) {
		t.Helper()
		mustPut(t, s, &Put{Topic: topic, ID: id, Kind: "document", Author: "person:a", Layers: doc("x")})
		if err := records.Delete(ctx, "v1/artifacts/by-topic/"+topic+"/"+id); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 30 {
		older(fmt.Sprintf("p-%d", i%3), fmt.Sprintf("a-%02d", i))
	}
	if got := markers(t, records); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	pages := browseAll(t, s, &Browse{Topic: "p-1"})
	if len(pages) != 1 || len(pages[0]) != 10 {
		t.Fatalf("%+v", pages)
	}
	for _, rec := range pages[0] {
		if rec.Topic != "p-1" {
			t.Fatalf("%+v", rec)
		}
	}
	if got := markers(t, records); len(got) != 30 {
		t.Fatalf("%v", got)
	}
	// An older writer makes one after the index is whole: it shows by the next reconcile,
	// at most ReconcileEvery later, and the browses between stay scoped to the project.
	older("p-1", "b-late")
	if pages := browseAll(t, s, &Browse{Topic: "p-1"}); len(pages[0]) != 10 {
		t.Fatalf("%+v", pages)
	}
	now := time.Now().Add(ReconcileEvery)
	s.now = func() time.Time { return now }
	pages = browseAll(t, s, &Browse{Topic: "p-1"})
	if len(pages[0]) != 11 || pages[0][10].ID != "b-late" {
		t.Fatalf("%+v", pages)
	}
}

// Markers stay at most the records: a failed create and a lost claim write none, and a browse
// deletes one with no record.
func TestProjectMarkersAreAtMostTheRecords(t *testing.T) {
	t.Parallel()
	s, _, records := newStore(t)
	ctx := context.Background()
	mustPut(t, s, &Put{Topic: "p-a", ID: "shared", Kind: "document", Author: "person:a", Layers: doc("x")})
	// Another project claims the same ID: refused, and no marker under it.
	if _, _, _, err := s.Put(ctx, Put{Topic: "p-b", ID: "shared", Kind: "document", Author: "person:a", Layers: doc("y")}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// A create that fails its checks.
	if _, _, _, err := s.Put(ctx, Put{Topic: "p-b", ID: "no-kind", Author: "person:a", Layers: doc("y")}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if got := markers(t, records); len(got) != 1 || got[0] != "p-a/shared" {
		t.Fatalf("%v", got)
	}
	// A marker with no record (written by hand, or its record gone) is deleted by the first
	// browse's reconcile, in any project.
	for _, key := range []string{"p-b/gone", "p-c/gone-too"} {
		if _, err := records.Put(ctx, "v1/artifacts/by-topic/"+key, []byte("{}"), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	if pages := browseAll(t, s, &Browse{Topic: "p-b"}); len(pages[0]) != 0 {
		t.Fatalf("%+v", pages)
	}
	if got := markers(t, records); len(got) != 1 || got[0] != "p-a/shared" {
		t.Fatalf("%v", got)
	}
	// A marker under the wrong project shows nothing there: the record's topic is checked.
	if _, err := records.Put(ctx, "v1/artifacts/by-topic/p-b/shared", []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}
	if pages := browseAll(t, s, &Browse{Topic: "p-b"}); len(pages[0]) != 0 {
		t.Fatalf("%+v", pages)
	}
	if got := markers(t, records); len(got) != 1 || got[0] != "p-a/shared" {
		t.Fatalf("%v", got)
	}
	// A wrong marker as the ID's only one: the browse that reads it deletes it, and the next
	// reconcile writes the record's own; it deletes a stray in a project nobody browses too.
	if err := records.Delete(ctx, "v1/artifacts/by-topic/p-a/shared"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"p-b/shared", "p-c/stray"} {
		if _, err := records.Put(ctx, "v1/artifacts/by-topic/"+key, []byte("{}"), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	if pages := browseAll(t, s, &Browse{Topic: "p-b"}); len(pages[0]) != 0 {
		t.Fatalf("%+v", pages)
	}
	now := time.Now().Add(ReconcileEvery)
	s.now = func() time.Time { return now }
	if pages := browseAll(t, s, &Browse{Topic: "p-a"}); len(pages[0]) != 1 {
		t.Fatalf("%+v", pages)
	}
	if got := markers(t, records); len(got) != 1 || got[0] != "p-a/shared" {
		t.Fatalf("%v", got)
	}
}
