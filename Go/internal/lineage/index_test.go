package lineage

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// indexedFixture is a store whose index has four edges and two snapshots of the same
// parent ref. The later snapshot wins, and one edge names a ref with no snapshot.
type indexedFixture struct {
	f                    *Files
	path                 string
	parent, child, block wire.LineageNode
}

func openIndexed(t *testing.T) indexedFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lineage.jsonl")
	f := openAt(t, path, t0)
	parent, child, blocker := issue("1"), issue("2"), issue("3")
	link(t, f, child, parent, RelPartOf, t0)
	link(t, f, child, blocker, RelBlockedBy, t0.Add(time.Minute))
	link(t, f, pr("4"), child, RelFixes, t0.Add(2*time.Minute))
	link(t, f, child, pr("9"), RelReferences, t0.Add(3*time.Minute))
	must(t, f.PutSnapshot(Snapshot{
		Ref: parent.Ref, Type: KindIssue, State: SnapshotOpen, Title: "First",
		UpdatedAt: wire.DateOf(t0),
	}))
	must(t, f.PutSnapshot(Snapshot{
		Ref: parent.Ref, Type: KindIssue, State: SnapshotClosed, Title: "Parent",
		Labels: []string{"bug"}, UpdatedAt: wire.DateOf(t0.Add(time.Hour)),
	}))
	return indexedFixture{f: f, path: path, parent: parent, child: child, block: blocker}
}

// The index is built from one read of the log: snapshots, edges from a ref, and edges to
// it. Walks in both directions use it.
func TestIndexOpenWalksBothWays(t *testing.T) {
	x := openIndexed(t)
	snap, ok := x.f.Snapshot(x.parent.Ref)
	if !ok || snap.Title != "Parent" || snap.State != SnapshotClosed || !slices.Equal(snap.Labels, []string{"bug"}) {
		t.Fatalf("snapshot: %+v %v", snap, ok)
	}
	if _, ok := x.f.Snapshot(pr("9").Ref); ok {
		t.Fatal("a ref that only an edge names got a snapshot")
	}
	fwd := x.f.Forward(x.child)
	if len(fwd) != 3 || fwd[0].Rel != RelReferences || fwd[2].Rel != RelPartOf {
		t.Fatalf("forward, newest first: %+v", fwd)
	}
	if rev := x.f.Reverse(x.child); len(rev) != 1 || rev[0].From != pr("4") || rev[0].Rel != RelFixes {
		t.Fatalf("reverse: %+v", rev)
	}
	if rev := x.f.Reverse(x.parent); len(rev) != 1 || rev[0].From != x.child || rev[0].To != x.parent {
		t.Fatalf("parent's reverse: %+v", rev)
	}
	if rev := x.f.Reverse(x.block); len(rev) != 1 || rev[0].Rel != RelBlockedBy {
		t.Fatalf("blocker's reverse: %+v", rev)
	}
	fromChild := x.f.Walk(x.child, 1)
	if len(fromChild.Nodes) != 5 || !slices.Contains(fromChild.Nodes, x.parent) || !slices.Contains(fromChild.Nodes, pr("4")) || !slices.Contains(fromChild.Nodes, pr("9")) {
		t.Fatalf("walk from the child: %+v", fromChild.Nodes)
	}
	fromParent := x.f.Walk(x.parent, 1)
	if !slices.Contains(fromParent.Nodes, x.child) || slices.Contains(fromParent.Nodes, x.block) {
		t.Fatalf("walk from the parent: %+v", fromParent.Nodes)
	}
}

// A walk answers from the maps. The log can be moved aside and the answers stay.
func TestIndexWalksDoNotReadTheLog(t *testing.T) {
	x := openIndexed(t)
	fromChild := x.f.Walk(x.child, 1)
	away := x.path + ".away"
	if err := os.Rename(x.path, away); err != nil {
		t.Fatal(err)
	}
	if got := x.f.Walk(x.child, 1); !reflect.DeepEqual(got, fromChild) {
		t.Fatalf("walk read the log: %+v", got)
	}
	if got := x.f.Reverse(x.child); len(got) != 1 || got[0].From != pr("4") {
		t.Fatalf("reverse read the log: %+v", got)
	}
	if err := os.Rename(away, x.path); err != nil {
		t.Fatal(err)
	}
}

// A line appended under the index is invisible until the log is read again. Rebuild
// drops the maps, reads the log, and gives the same walks. Nothing is written as a file.
func TestIndexRebuildFromLog(t *testing.T) {
	x := openIndexed(t)
	fromChild := x.f.Walk(x.child, 1)
	fromParent := x.f.Walk(x.parent, 1)
	extra := encode(line{Snapshot: &Snapshot{
		Ref: x.parent.Ref, Type: KindIssue, State: SnapshotOpen, Title: "From the log",
		UpdatedAt: wire.DateOf(t0.Add(2 * time.Hour)),
	}})
	if err := os.WriteFile(x.path, append(mustRead(t, x.path), extra...), 0o600); err != nil { //nolint:gosec // G306: the test's own file
		t.Fatal(err)
	}
	if got, _ := x.f.Snapshot(x.parent.Ref); got.Title != "Parent" {
		t.Fatalf("the index changed without a read: %+v", got)
	}
	x.f.mu.Lock()
	x.f.forward, x.f.reverse, x.f.snapshots = nil, nil, nil
	x.f.mu.Unlock()
	if _, ok := x.f.Snapshot(x.parent.Ref); ok {
		t.Fatal("the snapshot map survived being dropped")
	}
	x.f.Rebuild()
	if got, ok := x.f.Snapshot(x.parent.Ref); !ok || got.Title != "From the log" || got.State != SnapshotOpen {
		t.Fatalf("rebuilt snapshot: %+v %v", got, ok)
	}
	if got := x.f.Walk(x.child, 1); !reflect.DeepEqual(got, fromChild) {
		t.Fatalf("rebuilt walk from the child: %+v", got.Nodes)
	}
	if got := x.f.Walk(x.parent, 1); !reflect.DeepEqual(got, fromParent) {
		t.Fatalf("rebuilt walk from the parent: %+v", got.Nodes)
	}
	if rev := x.f.Reverse(pr("9")); len(rev) != 1 || rev[0].From != x.child {
		t.Fatalf("rebuilt reverse to a ref with no snapshot: %+v", rev)
	}
	entries, err := os.ReadDir(filepath.Dir(x.path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "lineage.jsonl" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("the index was written as a file: %v", names)
	}
}

// Opening the same log again builds the same index.
func TestIndexOpenAfterRebuild(t *testing.T) {
	x := openIndexed(t)
	fromChild := x.f.Walk(x.child, 1)
	if err := x.f.Close(); err != nil {
		t.Fatal(err)
	}
	again := openAt(t, x.path, t0.Add(3*time.Hour))
	if got, ok := again.Snapshot(x.parent.Ref); !ok || got.Title != "Parent" {
		t.Fatalf("opened snapshot: %+v %v", got, ok)
	}
	if got := again.Walk(x.child, 1); !reflect.DeepEqual(got, fromChild) {
		t.Fatalf("opened walk: %+v", got.Nodes)
	}
	if got := again.Forward(x.child); len(got) != 3 || got[0].To != pr("9") {
		t.Fatalf("opened forward: %+v", got)
	}
}

// Reverse still has an old incoming edge when newer links fill Links (#7701).
func TestReverseIsNotCutAtTheAnswerLimit(t *testing.T) {
	f := openAt(t, filepath.Join(t.TempDir(), "lineage.jsonl"), t0)
	link(t, f, pr("1"), issue("1"), RelFixes, t0)
	for i := range MostAnswer + 50 {
		link(t, f, session(strconv.Itoa(i)), issue("1"), RelWorksOn, t0.Add(time.Duration(i+1)*time.Second))
	}
	if got := f.Links(issue("1")); got.Limited == nil || slices.ContainsFunc(got.Links, func(l wire.LineageLink) bool {
		return l.Rel == RelFixes
	}) {
		t.Fatalf("Links should stop before the fixes link: limited %v", got.Limited)
	}
	rev := f.Reverse(issue("1"))
	if len(rev) != MostAnswer+51 || rev[len(rev)-1].Rel != RelFixes || rev[len(rev)-1].From != pr("1") {
		t.Fatalf("reverse index len %d, oldest %+v", len(rev), rev[len(rev)-1])
	}
}

// A snapshot is cut to the bounds on write and on read, and a bad one is refused.
func TestSnapshotBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lineage.jsonl")
	f := openAt(t, path, t0)
	labels := make([]string, 0, 4+SnapshotLabelsMost+1)
	labels = append(labels, "zzz", "aaa", "aaa", strings.Repeat("b", 80))
	for i := range SnapshotLabelsMost + 1 {
		labels = append(labels, "m"+strconv.Itoa(i))
	}
	must(t, f.PutSnapshot(Snapshot{
		Ref: issue("1").Ref, Type: KindIssue, State: SnapshotOpen,
		Title: strings.Repeat("名", snapshotTitleMost+20), Labels: labels,
		UpdatedAt: wire.DateOf(t0),
	}))
	got, ok := f.Snapshot(issue("1").Ref)
	if !ok || utf8.RuneCountInString(got.Title) != snapshotTitleMost || len(got.Labels) != SnapshotLabelsMost {
		t.Fatalf("bounds: title %d, %d labels %+v", utf8.RuneCountInString(got.Title), len(got.Labels), got.Labels)
	}
	if got.Labels[0] != "aaa" || len(got.Labels[1]) != snapshotLabelMost || slices.Contains(got.Labels, "zzz") {
		t.Fatalf("labels: %+v", got.Labels)
	}
	if err := f.PutSnapshot(Snapshot{Ref: issue("2").Ref, Type: KindIssue, State: "working"}); err == nil {
		t.Fatal("a session state was taken as a forge state")
	}
	over := issue("3")
	over.Ref += strings.Repeat("1", maxRef)
	if err := f.PutSnapshot(Snapshot{Ref: over.Ref, Type: KindIssue, State: SnapshotOpen}); err == nil {
		t.Fatal("a ref over the largest was taken")
	}
	if _, ok := f.Snapshot(issue("2").Ref); ok {
		t.Fatal("a refused snapshot was kept")
	}

	// A line already in the log is cut on open, the same way.
	long := encode(line{Snapshot: &Snapshot{
		Ref: issue("4").Ref, Type: KindIssue, State: SnapshotMerged,
		Title: strings.Repeat("名", snapshotTitleMost+5), Labels: []string{"b", "a"},
		UpdatedAt: wire.DateOf(t0),
	}})
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(mustRead(t, path), long...), 0o600); err != nil { //nolint:gosec // G306: the test's own file
		t.Fatal(err)
	}
	opened := openAt(t, path, t0)
	read, ok := opened.Snapshot(issue("4").Ref)
	if !ok || utf8.RuneCountInString(read.Title) != snapshotTitleMost || !slices.Equal(read.Labels, []string{"a", "b"}) || read.State != SnapshotMerged {
		t.Fatalf("read bounds: %+v %v", read, ok)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
