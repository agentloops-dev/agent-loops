package agentsd

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	mdtext "github.com/yuin/goldmark/text"
)

const (
	lineagePollEvery     = 2 * time.Minute
	lineagePollFirst     = 30 * time.Second
	lineagePollOverlap   = time.Minute
	lineagePollIDEvery   = 2 * lineagePollEvery
	lineagePollSources   = 2000
	lineagePollRelations = 100
)

type lineagePollCursor struct {
	HighWater wire.Date
	IDsAt     wire.Date
	SeenAt    wire.Date
}

func (d *Daemon) pollLineageEvery(ctx context.Context) {
	timer := time.NewTimer(lineagePollFirst)
	defer timer.Stop()
	path := filepath.Join(d.Store.Loc.Root, "lineage-poll.json")
	cursors := map[string]lineagePollCursor{}
	readStore(path, &cursors, "lineage starts from recent forge changes")
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		started := time.Now()
		poll, cancel := context.WithTimeout(ctx, lineagePollEvery)
		next := d.pollLineage(poll, cursors, nowFunc())
		cancel()
		if !maps.Equal(cursors, next) {
			// store-bounds: kind=key-value; count=2000; age=90d; applied=write (source name at most 512 bytes)
			if err := writeStore(path, next); err != nil {
				log.Printf("lineage poll: save cursor: %v", err)
			}
		}
		cursors = next
		timer.Reset(max(0, lineagePollEvery-time.Since(started)))
	}
}

func (d *Daemon) pollLineage(ctx context.Context, cursors map[string]lineagePollCursor, now time.Time) map[string]lineagePollCursor {
	d.pollPlanningDocs(ctx, now)
	next := maps.Clone(cursors)
	if next == nil {
		next = map[string]lineagePollCursor{}
	}
	maps.DeleteFunc(next, func(_ string, c lineagePollCursor) bool {
		return now.Sub(c.SeenAt.Time()) > lineage.KeepEnded
	})
	sources := d.forgeSourceList(ctx).Sources
	slices.SortStableFunc(sources, func(a, b wire.ForgeSource) int {
		return cmp.Compare(next[a.Source].SeenAt, next[b.Source].SeenAt)
	})
	for _, s := range sources {
		if ctx.Err() != nil {
			break
		}
		c, known := next[s.Source]
		if (!known && len(next) >= lineagePollSources) || len(s.Source) > wire.MaxRefLength {
			continue
		}
		c.SeenAt = wire.DateOf(now)
		if c.HighWater == 0 {
			// The first poll copies recent work. A graph walk can resolve older refs as needed.
			c.HighWater = wire.DateOf(now.Add(-5 * time.Minute))
		}
		high, err := d.pollLineageChanges(ctx, s, c.HighWater, now)
		if err != nil {
			log.Printf("lineage poll: %s: %v", s.Source, err)
		} else {
			c.HighWater = high
		}
		next[s.Source] = c
	}
	d.reconcileLineageIDs(ctx, sources, next, now)
	return next
}

// GitHub has its own inventory loop. Keep the existing schedule for other forges.
func (d *Daemon) reconcileLineageIDs(ctx context.Context, sources []wire.ForgeSource, cursors map[string]lineagePollCursor, now time.Time) {
	var snapshots []lineage.Snapshot
	for _, s := range sources {
		if ctx.Err() != nil {
			return
		}
		c, known := cursors[s.Source]
		if s.Forge == "github" || !known || now.Sub(c.IDsAt.Time()) < lineagePollIDEvery {
			continue
		}
		if snapshots == nil {
			snapshots = d.lineage().Snapshots()
		}
		if err := d.pollLineageIDs(ctx, s, snapshots, now); err != nil {
			log.Printf("lineage poll: %s: %v", s.Source, err)
			continue
		}
		c.IDsAt = wire.DateOf(now)
		cursors[s.Source] = c
	}
}

func (d *Daemon) pollLineageChanges(ctx context.Context, source wire.ForgeSource, high wire.Date, now time.Time) (wire.Date, error) {
	r := wire.ForgeChangesRequest{Source: &source.Source, Kinds: source.Kinds,
		UpdatedSince: new(wire.DateOf(high.Time().Add(-lineagePollOverlap)))}
	for ctx.Err() == nil {
		page, err := d.forgeChanges(ctx, r)
		if err != nil {
			return high, err
		}
		if len(page.Errors) > 0 {
			return high, fmt.Errorf("changes: %s", page.Errors[0].Message)
		}
		if err := d.mergeLineagePage(ctx, page.Items, now); err != nil {
			return high, err
		}
		if page.NextPageCursor == nil {
			return max(high, page.HighWater), nil
		}
		r.PageCursor = page.NextPageCursor
	}
	return high, ctx.Err()
}

func (d *Daemon) mergeLineagePage(ctx context.Context, items []wire.ForgeItem, now time.Time) error {
	if len(items) == 0 {
		return nil
	}
	st := d.lineage()
	var changed []wire.ForgeItem
	var blockersOf []forgeRef
	var forge Forge
	for i := range items {
		item := &items[i]
		if old, ok := st.Snapshot(st.Canon(item.Node).Ref); ok && old.UpdatedAt >= item.UpdatedAt {
			continue
		}
		f, ref, ok := d.forgeOwning(item.Node)
		if !ok {
			continue
		}
		forge = f // A poll page names one source, so every item has the same forge.
		changed = append(changed, *item)
		if item.Node.Kind == lineage.KindIssue && f.Caps().BlockedBy {
			blockersOf = append(blockersOf, ref)
		}
	}
	var blockers map[forgeRef][]planRef
	if len(blockersOf) > 0 {
		var err error
		blockers, err = forge.Blockers(ctx, blockersOf)
		if err != nil {
			return err
		}
	}
	for i := range changed {
		item := &changed[i]
		ref, _ := forge.Owns(item.Node)
		detail, err := forge.Item(ctx, ref, "")
		if err != nil {
			return err
		}
		labels := make([]string, 0, len(item.Labels))
		for _, label := range item.Labels {
			labels = append(labels, label.Name)
		}
		snapshot := lineage.Snapshot{Ref: item.Node.Ref, Type: item.Node.Kind,
			Title: item.Title, State: item.State, Labels: labels, UpdatedAt: item.UpdatedAt}
		if item.Node.Kind == lineage.KindIssue {
			snapshot.CreatedAt, snapshot.Priority = item.CreatedAt, deref(item.Priority)
			snapshot.Size, snapshot.OnHold = itemSize(item), onHold(item)
		}
		if _, err := st.MergeSnapshot(snapshot, lineageForgeEdges(*item, detail, blockers[ref]), now); err != nil {
			return err
		}
	}
	return nil
}

var lineageMarkdown = goldmark.New(goldmark.WithExtensions(extension.Linkify))

func lineageForgeEdges(item wire.ForgeItem, detail wire.ForgeItemDetail, blockers []planRef) []wire.LineageLinkRequest { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	var edges []wire.LineageLinkRequest
	add := func(rel string, n wire.LineageNode) {
		e := wire.LineageLinkRequest{To: n, Rel: rel}
		if n != item.Node && lineage.CheckNode(n) == nil && !slices.Contains(edges, e) && len(edges) < lineagePollRelations {
			edges = append(edges, e)
		}
	}
	if item.Parent != nil {
		add(lineage.RelPartOf, *item.Parent)
	}
	for _, blocker := range blockers {
		add(lineage.RelBlockedBy, blocker.node)
	}
	for _, closed := range detail.Closes {
		add(lineage.RelFixes, closed.Node)
	}

	body := []byte(detail.Body)
	_ = ast.Walk(lineageMarkdown.Parser().Parse(mdtext.NewReader(body)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if len(edges) >= lineagePollRelations {
			return ast.WalkStop, nil
		}
		if !entering {
			return ast.WalkContinue, nil
		}
		var destination string
		switch link := n.(type) {
		case *ast.Link:
			destination = string(link.Destination)
		case *ast.AutoLink:
			destination = string(link.URL(body))
		case *ast.Text:
			for word := range strings.FieldsSeq(string(link.Segment.Value(body))) {
				ref, err := wire.ParseRef(strings.Trim(word, ".,;()[]"))
				if err == nil && (ref.Type == lineage.KindIssue || ref.Type == wire.PullType(ref.Provider) || ref.Type == lineage.KindGoal || ref.Type == lineage.KindLane) {
					kind := ref.Type
					if kind == wire.PullType(ref.Provider) {
						kind = lineage.KindPR
					}
					add(lineage.RelReferences, wire.LineageNode{Kind: kind, Ref: ref.String()})
				}
			}
		}
		if repo, n, ok := issueOfURL(destination); ok {
			add(lineage.RelReferences, repo.issue(n))
		} else if repo, n, ok := prOfURL(destination); ok {
			add(lineage.RelReferences, repo.pr(n))
		}
		return ast.WalkContinue, nil
	})
	return edges
}

// IDs is the full check from #6349. Only consider nodes already copied, and only infer
// a deletion from a complete read of their source.
func (d *Daemon) pollLineageIDs(ctx context.Context, source wire.ForgeSource, snapshots []lineage.Snapshot, now time.Time) error {
	return d.reconcileLineageInventory(ctx, source, snapshots, now, nil)
}

func (d *Daemon) reconcileLineageInventory(ctx context.Context, source wire.ForgeSource, snapshots []lineage.Snapshot, now time.Time, inventory *githubLineageInventory) error {
	st := d.lineage()
	missing := map[wire.LineageNode]lineage.Snapshot{}
	for i := range snapshots {
		s := &snapshots[i]
		r, err := wire.ParseRef(s.Ref)
		if err == nil && r.Provider == source.Forge && slices.Contains(source.Kinds, s.Type) &&
			(source.Source == r.Provider || strings.EqualFold(source.Source, r.Provider+":"+r.Topic)) &&
			s.State != lineage.SnapshotDeleted {
			missing[wire.LineageNode{Kind: s.Type, Ref: s.Ref}] = *s
		}
	}
	r := wire.ForgeIdsRequest{Source: source.Source, Kinds: source.Kinds}
	if inventory != nil {
		// A kind with no cached nodes cannot yield a deletion.
		var kinds []string
		for n := range missing {
			if !slices.Contains(kinds, n.Kind) {
				kinds = append(kinds, n.Kind)
			}
		}
		r.Kinds = kinds
	}
	for len(missing) > 0 {
		page, err := d.forgeIdsWithInventory(ctx, &r, inventory)
		if err != nil {
			return err
		}
		for _, n := range page.Nodes {
			delete(missing, st.Canon(n))
		}
		if page.NextPageCursor == nil {
			break
		}
		r.PageCursor = page.NextPageCursor
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if inventory != nil {
		now = time.Now()
	}
	for _, s := range missing { //nolint:gocritic // rangeValCopy: the body changes its own copy
		s.State = lineage.SnapshotDeleted
		if _, err := st.MergeSnapshot(s, nil, now); err != nil {
			return err
		}
	}
	return nil
}
