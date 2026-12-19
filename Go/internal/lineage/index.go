package lineage

import (
	"fmt"
	"slices"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A copied node is one snapshot line in the log (#7698). A later line for the same ref
// replaces it. The bounds keep the line under the 4 KiB limit when the title is 100
// non-ASCII characters and the ref is at its longest.
const (
	snapshotTitleMost = 100
	// SnapshotLabelsMost is the maximum number of labels in a copied node.
	SnapshotLabelsMost = 16
	snapshotLabelMost  = 64

	// The forge states a snapshot may name (#7698).
	SnapshotOpen    = "open"
	SnapshotClosed  = "closed"
	SnapshotMerged  = "merged"
	SnapshotDeleted = "deleted"
)

// Snapshot is the latest copied node for a ref: the fields the forge is master of, cut
// to the bounds. Edges are not on it. UpdatedAt is the forge time, for a later poll to
// dedupe (#7699).
type Snapshot struct {
	Ref       string    `json:"ref"`
	Title     string    `json:"title,omitempty"`
	State     string    `json:"state"`
	Type      string    `json:"type"`
	Labels    []string  `json:"labels,omitempty"`
	UpdatedAt wire.Date `json:"updatedAt"`

	// Work order fields are copied before the label list is capped.
	CreatedAt *wire.Date `json:"createdAt,omitempty"`
	Priority  string     `json:"priority,omitempty"`
	Size      string     `json:"size,omitempty"`
	OnHold    bool       `json:"onHold,omitempty"`

	// Project documents keep their relative location and the lane filter.
	Path  string `json:"path,omitempty"`
	Forge string `json:"forge,omitempty"`
	Query string `json:"query,omitempty"`
	Order string `json:"order,omitempty"`
}

func knownSnapshotState(state string) bool {
	switch state {
	case SnapshotOpen, SnapshotClosed, SnapshotMerged, SnapshotDeleted:
		return true
	default:
		return false
	}
}

// prepareSnapshot checks a snapshot and cuts its title and labels to the bounds. The ref
// is checked as given: a repo move may lengthen it after this, as a link's ref may.
func prepareSnapshot(in *Snapshot) (Snapshot, error) {
	s := *in
	if err := checkNode(wire.LineageNode{Kind: s.Type, Ref: s.Ref}); err != nil {
		return Snapshot{}, err
	}
	if !knownSnapshotState(s.State) {
		return Snapshot{}, fmt.Errorf("state %q: want open, closed, merged or deleted", s.State)
	}
	s.Title = BoundSnapshotTitle(s.Title)
	s.Labels = boundLabels(s.Labels)
	return s, nil
}

// boundLabels cuts each name to 64 bytes on a UTF-8 boundary, drops an empty name and a
// duplicate, sorts by bytes, and keeps the first 16. Decided: duplicates go, because the
// cap counts names. Alex can overrule.
func boundLabels(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, name := range in {
		name = cutUTF8Bytes(name, snapshotLabelMost)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) > SnapshotLabelsMost {
		out = out[:SnapshotLabelsMost]
	}
	return out
}

// BoundSnapshotTitle limits a title to the length stored in a snapshot.
func BoundSnapshotTitle(title string) string { return cutRunes(title, snapshotTitleMost) }

// cutRunes keeps the first n Unicode code points.
func cutRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	i := 0
	for range n {
		if i >= len(s) {
			return s
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}

// cutUTF8Bytes keeps the longest prefix of at most n bytes that is valid UTF-8.
func cutUTF8Bytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for s != "" && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// addEdge records link i on the forward index of its start and, when the ends differ, on
// the reverse index of its end. Indexes are oldest first. Under mu, with the maps made.
func (f *Files) addEdge(i int, l *wire.LineageLink) {
	f.forward[l.From.Ref] = append(f.forward[l.From.Ref], i)
	if l.To != l.From {
		f.reverse[l.To.Ref] = append(f.reverse[l.To.Ref], i)
	}
}

// mergeNewest merges two oldest-first index lists into one newest-first list. An index
// that is in both is kept once.
func mergeNewest(a, b []int) []int {
	out := make([]int, 0, len(a)+len(b))
	i, j := len(a)-1, len(b)-1
	for i >= 0 || j >= 0 {
		switch {
		case j < 0 || (i >= 0 && a[i] > b[j]):
			out = append(out, a[i])
			i--
		case i < 0 || b[j] > a[i]:
			out = append(out, b[j])
			j--
		default:
			out = append(out, a[i])
			i--
			j--
		}
	}
	return out
}

// edges is the links at idx, newest first, that keep says. Under mu.
func (f *Files) edges(idx []int, keep func(wire.LineageLink) bool) []wire.LineageLink {
	var out []wire.LineageLink
	for i := len(idx) - 1; i >= 0; i-- {
		l := f.links[idx[i]]
		if keep(l) {
			out = append(out, l)
		}
	}
	return out
}

// Snapshot is the latest copied node for ref, after a read of the log. ok is false when
// the log has no snapshot for it. An edge may name such a ref: the edge stays, and this
// does not invent a node.
func (f *Files) Snapshot(ref string) (Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.snapshots[ref]
	s.Labels = slices.Clone(s.Labels)
	return s, ok
}

// Forward is the links from n, newest start first, from the forward index. It does not
// read the log.
func (f *Files) Forward(n wire.LineageNode) []wire.LineageLink {
	f.mu.Lock()
	defer f.mu.Unlock()
	n = f.canonLocked(n)
	return f.edges(f.forward[n.Ref], func(l wire.LineageLink) bool { return l.From == n })
}

// Reverse is the links to n, newest start first, from the reverse index. It does not
// read the log, and it is not cut at MostAnswer: a node's older incoming links stay when
// newer ones would fill Links.
func (f *Files) Reverse(n wire.LineageNode) []wire.LineageLink {
	f.mu.Lock()
	defer f.mu.Unlock()
	n = f.canonLocked(n)
	return f.edges(f.reverse[n.Ref], func(l wire.LineageLink) bool { return l.To == n })
}

// PutSnapshot records a copied node. A later call for the same ref replaces the snapshot.
// The line is appended to the log. The maps are not written as their own file.
func (f *Files) PutSnapshot(s Snapshot) error { //nolint:gocritic // hugeParam: the Store interface takes the snapshot as a value
	s, err := prepareSnapshot(&s)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.putSnapshotLocked(&s, true)
}

func (f *Files) putSnapshotLocked(s *Snapshot, compact bool) error {
	n := f.canonLocked(wire.LineageNode{Kind: s.Type, Ref: s.Ref})
	s.Type, s.Ref = n.Kind, n.Ref
	if f.snapshots == nil {
		f.snapshots = map[string]Snapshot{}
	}
	prev, had := f.snapshots[s.Ref]
	f.snapshots[s.Ref] = *s
	f.noteTopic(n)
	if err := f.appendLine(line{Snapshot: s}, compact); err != nil {
		if had {
			f.snapshots[s.Ref] = prev
		} else {
			delete(f.snapshots, s.Ref)
		}
		return err
	}
	return nil
}

// Snapshots returns the copied nodes. An edge alone does not add a node to this list.
func (f *Files) Snapshots() []Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Snapshot, 0, len(f.snapshots))
	for ref := range f.snapshots {
		s := f.snapshots[ref]
		s.Labels = slices.Clone(s.Labels)
		out = append(out, s)
	}
	return out
}

// MergeSnapshot replaces the outgoing forge edges for a newer snapshot. The snapshot
// follows the edge lines, so a failed append leaves the version open for retry.
func (f *Files) MergeSnapshot(s Snapshot, edges []wire.LineageLinkRequest, at time.Time) ([]wire.LineageLink, error) { //nolint:gocritic // hugeParam: the Store interface takes the snapshot as a value
	s, err := prepareSnapshot(&s)
	if err != nil {
		return nil, err
	}
	if len(encode(line{Snapshot: &s})) > lineMost+1 {
		return nil, fmt.Errorf("snapshot %s exceeds the lineage line size", s.Ref)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	from := f.canonLocked(wire.LineageNode{Ref: s.Ref, Kind: s.Type})
	if old, ok := f.snapshots[from.Ref]; ok && (old.UpdatedAt > s.UpdatedAt ||
		old.UpdatedAt == s.UpdatedAt && (s.State != SnapshotDeleted || old.State == SnapshotDeleted)) {
		return nil, nil
	}

	want := make(map[key]bool, len(edges))
	for _, e := range edges {
		want[key{from, f.canonLocked(e.To), e.Rel}] = true
	}
	var changed []wire.LineageLink
	for _, l := range f.edges(f.forward[from.Ref], func(l wire.LineageLink) bool {
		return l.From == from && l.EndedAt == nil && l.Source == SourceForge &&
			(l.Rel == RelPartOf || l.Rel == RelBlockedBy || l.Rel == RelReferences || l.Rel == RelFixes)
	}) {
		if want[keyOf(&l)] {
			continue
		}
		ended, err := f.endLocked(&wire.LineageEndRequest{From: from, To: l.To, Rel: l.Rel}, at, false)
		if err != nil {
			return changed, err
		}
		changed = append(changed, ended...)
	}
	for _, e := range edges {
		e.From, e.To, e.Source = from, f.canonLocked(e.To), SourceForge
		if _, ok := f.active[key{from, e.To, e.Rel}]; ok {
			continue
		}
		l, err := f.linkLocked(&e, at, false)
		if err != nil {
			return changed, err
		}
		changed = append(changed, l)
	}
	return changed, f.putSnapshotLocked(&s, false)
}
