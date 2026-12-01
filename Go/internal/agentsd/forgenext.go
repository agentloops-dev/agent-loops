package agentsd

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// forge/next (#5689, epic #5687): the work that is ready, in one order, with the reason for each
// place, so a lead and Work take the same next item. The order is one for every folder (Alex,
// 2026-11-15): on hold last, then priority, then size (Alex, 2026-11-24, #7034), then the oldest.
// A milestone's due date gives no place (#7033). Lane membership and update
// order refine these keys for issues (#7712).

// nextMost is how many rows forge/next gives.
const nextMost = 100

func (d *Daemon) registerForgeNext() {
	On(d, wire.CallForgeNext, func(ctx context.Context, _ *Client, r wire.ForgeNextRequest) (wire.ForgeNext, error) {
		return d.forgeNext(ctx, r)
	})
}

// nextCompare is the one order (#5689, #7034): not on hold first; priority high, medium, none,
// low; size XS, S, M, L, XL, none last; the oldest first (createdAt, none last), then the lowest
// number, then the ref, so the order is total.
func nextCompare(a, b wire.ForgeItem) int {
	return cmp.Or(nextKeys(a, b), compareLast(a.CreatedAt, b.CreatedAt),
		cmp.Compare(refNumber(a.Node.Ref), refNumber(b.Node.Ref)), cmp.Compare(a.Node.Ref, b.Node.Ref))
}

// nextKeys compares on hold, priority and size: the keys before the age.
func nextKeys(a, b wire.ForgeItem) int {
	return cmp.Or(cmp.Compare(boolRank(onHold(a)), boolRank(onHold(b))),
		cmp.Compare(standingRank(a), standingRank(b)), cmp.Compare(sizeRank(a), sizeRank(b)))
}

// nextSizes are the sizes of the points rubric (#4532), the smallest first.
var nextSizes = []string{"XS", "S", "M", "L", "XL"}

// itemSize is the size of an item's size: label (#4532), in any case, as XS to XL: the larger of
// two, and "" for none.
func itemSize(i wire.ForgeItem) string {
	size := -1
	for _, l := range i.Labels {
		name, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(l.Name)), "size:")
		if !ok {
			continue
		}
		if n := slices.Index(nextSizes, strings.ToUpper(strings.TrimSpace(name))); n > size {
			size = n
		}
	}
	if size < 0 {
		return ""
	}
	return nextSizes[size]
}

// sizeRank is an item's size as a rank, XS first and no size last.
func sizeRank(i wire.ForgeItem) int {
	if n := slices.Index(nextSizes, itemSize(i)); n >= 0 {
		return n
	}
	return len(nextSizes)
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compareLast compares two dates, the earliest first, with no date after every date.
func compareLast(a, b *wire.Date) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(*a, *b)
}

// nextOrder sorts items in the one order.
func nextOrder(items []wire.ForgeItem) { slices.SortStableFunc(items, nextCompare) }

// nextReasons are the short words for the keys that put i where it is; aged says its age
// put it above the next row, which ties with it on every key before the age.
func nextReasons(i wire.ForgeItem, aged bool) []string {
	var out []string
	if onHold(i) {
		out = append(out, "on hold")
	}
	if p := deref(i.Priority); p != "" {
		out = append(out, "priority "+p)
	} else {
		out = append(out, "no priority")
	}
	if size := itemSize(i); size != "" {
		out = append(out, "size "+size)
	} else {
		out = append(out, "no size")
	}
	if aged {
		out = append(out, "oldest")
	}
	return out
}

// forgeNext is forge/next: the folder's open issues (or open epics, or one epic's children) that
// are ready, and those on hold that are otherwise ready, in the one order.
func (d *Daemon) forgeNext(ctx context.Context, r wire.ForgeNextRequest) (wire.ForgeNext, error) {
	const method = "forge/next"
	level := strings.ToLower(strings.TrimSpace(deref(r.Level)))
	switch {
	case strings.TrimSpace(r.Folder) == "":
		return wire.ForgeNext{}, Invalid("%s: folder is required", method)
	case level != "" && level != "epic":
		return wire.ForgeNext{}, Invalid("%s: level is epic, or not said", method)
	case level == "epic" && r.Epic != nil:
		return wire.ForgeNext{}, Invalid("%s: level epic gives the open epics; it takes no epic", method)
	}
	if !slices.Contains(d.folderPaths(), r.Folder) {
		return wire.ForgeNext{}, Invalid("%s: %s is not a folder on this machine", method, r.Folder)
	}
	out := wire.ForgeNext{Rows: []wire.ForgeNextRow{}, ReadAt: wire.DateOf(nowFunc())}
	epics := level == "epic"
	taken := d.takenIssues()
	keep := func(i wire.ForgeItem) bool {
		if i.Node.Kind != lineage.KindIssue || i.State != "open" || len(i.Assignees) > 0 || taken[strings.ToLower(i.Node.Ref)] || slices.ContainsFunc(forgeWorkRefs(i), func(ref wire.SessionRefInput) bool {
			return taken[refNode(ref).Ref]
		}) {
			return false
		}
		isEpic := deref(i.Level) == "epic" || hasLabel(i, "epic")
		return isEpic == epics && !d.prTakes(i.Node)
	}

	tree, err := d.forgeNextEpicTree(ctx, method, r.Folder, &out)
	if err != nil {
		return wire.ForgeNext{}, err
	}
	var items []wire.ForgeItem
	var lanes map[wire.LineageNode]nextLane
	if r.Epic != nil {
		items, err = d.forgeNextEpicChildren(ctx, method, *r.Epic, keep, tree)
		if err == nil {
			lanes = d.nextIssueOrder(items)
		}
	} else {
		items, lanes, err = d.forgeNextFolderItems(ctx, method, r.Folder, epics, keep, tree, &out)
	}
	if err != nil {
		return wire.ForgeNext{}, err
	}
	items = items[:min(len(items), nextMost)]
	for n, i := range items {
		lane := lanes[i.Node]
		aged := (lane.ref == "" || lane.filter.forgeNext) && n+1 < len(items) &&
			lanes[items[n+1].Node].ref == lane.ref && nextKeys(i, items[n+1]) == 0
		reasons := nextReasons(i, aged)
		if tree.heldByEpic[i.Node] {
			reasons[0] = "epic on hold"
		}
		if lane.ref != "" {
			order := "least recently updated first"
			if lane.filter.forgeNext {
				order = "Work Next order"
			} else if lane.filter.newestFirst {
				order = "most recently updated first"
			}
			reasons = append(reasons, lane.title+" ("+order+")")
		}
		out.Rows = append(out.Rows, wire.ForgeNextRow{Item: i, Place: int64(n + 1), Reasons: reasons, OnHold: onHold(i)})
	}
	return out, nil
}

// nextEpicTree is the folder's open epics, read once (#7035): an issue under an epic on hold,
// at any depth, is on hold, and one under an epic with an open blocker is not ready.
type nextEpicTree struct {
	all     []wire.ForgeItem
	epics   map[wire.LineageNode]wire.ForgeItem
	blocked map[wire.LineageNode]bool
	// heldByEpic are the items that are on hold only because an epic above them is.
	heldByEpic map[wire.LineageNode]bool
}

// forgeNextEpicTree reads the folder's open epics, as many pages as a plan reads, and their
// blockers, a page at a time.
func (d *Daemon) forgeNextEpicTree(ctx context.Context, method, folder string, out *wire.ForgeNext) (nextEpicTree, error) {
	tree := nextEpicTree{epics: map[wire.LineageNode]wire.ForgeItem{}, blocked: map[wire.LineageNode]bool{},
		heldByEpic: map[wire.LineageNode]bool{}}
	all, err := d.forgeNextReadOpen(ctx, method, folder, true, func(i wire.ForgeItem) bool {
		return i.Node.Kind == lineage.KindIssue && i.State == "open" && (deref(i.Level) == "epic" || hasLabel(i, "epic"))
	}, out)
	if err != nil {
		return tree, err
	}
	tree.all = all
	for _, e := range all {
		tree.epics[e.Node] = e
	}
	for len(all) > 0 {
		page := all[:min(len(all), forgeListMost)]
		all = all[len(page):]
		blocked, err := d.openBlockers(ctx, method, page)
		if err != nil {
			return tree, err
		}
		maps.Copy(tree.blocked, blocked)
	}
	return tree, nil
}

// from says whether the open epic at node, or an open epic above it, is on hold, and whether one
// has an open blocker. It ends at a node that is not an open epic of the folder, and at a loop.
func (t nextEpicTree) from(node *wire.LineageNode) (held, blocked bool) {
	seen := map[wire.LineageNode]bool{}
	for node != nil && !seen[*node] {
		e, ok := t.epics[*node]
		if !ok {
			break
		}
		seen[*node] = true
		held = held || onHold(e)
		blocked = blocked || t.blocked[*node]
		node = e.Parent
	}
	return held, blocked
}

// apply keeps the items that no epic above blocks, and puts on hold those under an epic on hold;
// held and blocked are what the epic above them all says, when they share one.
func (t nextEpicTree) apply(items []wire.ForgeItem, above func(wire.ForgeItem) (held, blocked bool)) []wire.ForgeItem {
	var out []wire.ForgeItem
	for _, i := range items {
		held, blocked := above(i)
		if blocked {
			continue
		}
		if held && !onHold(i) {
			i.OnHold = new(true)
			t.heldByEpic[i.Node] = true
		}
		out = append(out, i)
	}
	return out
}

// forgeNextEpicChildren is one epic's children that keep keeps and that have
// no open blocker: its plan, with their blockers, as forge/plan reads it. They are in the one order.
// The epic on hold, or one above it, puts them all on hold; an open blocker of the epic, or of
// one above it, leaves none ready (#7035).
func (d *Daemon) forgeNextEpicChildren(ctx context.Context, method string, epic wire.LineageNode, keep func(wire.ForgeItem) bool, tree nextEpicTree) ([]wire.ForgeItem, error) {
	var items []wire.ForgeItem
	e, children, _, err := d.forgePlanRead(ctx, method, epic)
	if err != nil {
		return nil, err
	}
	held, blocked := tree.from(&e.Node)
	held = held || onHold(e)
	if blocked {
		return nil, nil
	}
	for _, c := range children {
		if keep(c.item) && !slices.ContainsFunc(c.blockedBy, func(b planRef) bool { return b.open }) {
			items = append(items, c.item)
		}
	}
	items = tree.apply(items, func(i wire.ForgeItem) (bool, bool) {
		h, b := tree.from(i.Parent)
		return held || h, b
	})
	return items, nil
}

// forgeNextFolderItems is the folder's open issues or epics that keep keeps, as many pages as
// a plan reads, then their blockers in order, a page at a time, only until the rows are full.
// It adds the errors of the forges to out.
// An epic above an item that is on hold puts it on hold, and one with an open blocker leaves it
// out (#7035); the epics and their own blockers are the tree's, not read again.
func (d *Daemon) forgeNextFolderItems(ctx context.Context, method, folder string, epics bool, keep func(wire.ForgeItem) bool, tree nextEpicTree, out *wire.ForgeNext) ([]wire.ForgeItem, map[wire.LineageNode]nextLane, error) {
	var err error
	var all []wire.ForgeItem
	if epics {
		all = slices.DeleteFunc(slices.Clone(tree.all), func(i wire.ForgeItem) bool { return !keep(i) })
	} else if all, err = d.forgeNextReadOpen(ctx, method, folder, false, keep, out); err != nil {
		return nil, nil, err
	}
	all = tree.apply(all, func(i wire.ForgeItem) (bool, bool) { return tree.from(i.Parent) })
	var lanes map[wire.LineageNode]nextLane
	if epics {
		nextOrder(all)
	} else {
		lanes = d.nextIssueOrder(all)
	}
	var items []wire.ForgeItem
	for len(all) > 0 && len(items) < nextMost {
		page := all[:min(len(all), forgeListMost)]
		all = all[len(page):]
		blocked := tree.blocked
		if !epics {
			if blocked, err = d.openBlockers(ctx, method, page); err != nil {
				return nil, nil, err
			}
		}
		for _, i := range page {
			if !blocked[i.Node] {
				items = append(items, i)
			}
		}
	}
	return items, lanes, nil
}

// forgeNextReadOpen reads the folder's open issues (or epics) that keep keeps, as many pages
// as a plan reads. It adds each new error of the forges to out.
func (d *Daemon) forgeNextReadOpen(ctx context.Context, method, folder string, epics bool, keep func(wire.ForgeItem) bool, out *wire.ForgeNext) ([]wire.ForgeItem, error) {
	q := wire.ForgeListRequest{Folder: &folder, State: new("open"), Limit: new(int64(forgeListMost))}
	if epics {
		q.Label = new("epic")
	}
	var all []wire.ForgeItem
	for range featureEpicPages {
		page, err := d.forgeList(ctx, false, q)
		if err != nil {
			return nil, Invalid("%s: %v", method, strings.TrimPrefix(err.Error(), "forge/issues: "))
		}
		for _, e := range page.Errors {
			if !slices.Contains(out.Errors, e) {
				out.Errors = append(out.Errors, e)
			}
		}
		for _, i := range page.Items {
			if keep(i) {
				all = append(all, i)
			}
		}
		if page.Cursor == nil {
			break
		}
		q.Cursor = page.Cursor
	}
	d.forgeNextParents(ctx, method, all, out)
	return all, nil
}

// forgeNextParents sets the parent of each GitLab issue of items that has none (#7343): GitLab's
// REST list does not say it, so the epics above it would not count. It is one GraphQL read for
// each project, a page of standingParentsMost at a time, not one read per issue. A project that
// cannot be read adds its error to out, and its issues keep no parent. Forgejo's issues keep
// none: an epic's children there are the issues it depends on, which are its blockers too.
func (d *Daemon) forgeNextParents(ctx context.Context, method string, items []wire.ForgeItem, out *wire.ForgeNext) {
	var repos []forgeRepo
	at := map[forgeRepo][]int{}
	for n, i := range items {
		repo, _, ok := nodeOfRepo(i.Node)
		if i.Parent != nil || i.Node.Kind != lineage.KindIssue || !ok || repo.forge != "gitlab" {
			continue
		}
		if at[repo] == nil {
			repos = append(repos, repo)
		}
		at[repo] = append(at[repo], n)
	}
	for _, repo := range repos {
		gl, project, _, err := d.gitlabOf(ctx, method, repo)
		for left := at[repo]; err == nil && len(left) > 0; {
			page := left[:min(len(left), standingParentsMost)]
			left = left[len(page):]
			numbers := make([]int, len(page))
			for n, i := range page {
				numbers[n] = refNumber(items[i].Node.Ref)
			}
			var parents map[int]gitlabmcp.Ref
			if parents, err = gl.Parents(ctx, project, numbers); err != nil {
				break
			}
			for n, i := range page {
				if p, ok := parents[numbers[n]]; ok {
					items[i].Parent = new(forgeRepo{"gitlab", strings.ToLower(p.Project)}.issue(p.Number))
				}
			}
		}
		if err != nil {
			if e := forgeListError("gitlab", err); !slices.Contains(out.Errors, e) {
				out.Errors = append(out.Errors, e)
			}
		}
	}
}

// takenIssues indexes current work refs and compatible legacy issue and PR links.
func (d *Daemon) takenIssues() map[string]bool {
	out := map[string]bool{}
	for _, a := range d.Store.Agents() {
		if a.State == wire.AgentStateArchived {
			continue
		}
		for _, ref := range a.WorksOn {
			if ref.Ref.Key.ItemKind == "issue" {
				out[refNode(ref.Ref).Ref] = true
			}
		}
		for _, n := range d.labelIssues(a) {
			out[strings.ToLower(n.Ref)] = true
		}
	}
	return out
}

// prTakes says an open pull request fixes or closes the issue: lineage has its link from the PR's
// body, and the link ends when the PR closes without a merge.
func (d *Daemon) prTakes(issue wire.LineageNode) bool {
	return slices.ContainsFunc(d.lineage().Links(issue).Links, func(l wire.LineageLink) bool {
		return l.To == issue && l.From.Kind == lineage.KindPR && l.EndedAt == nil &&
			(l.Rel == lineage.RelFixes || l.Rel == lineage.RelCloses)
	})
}

// openBlockers says which of items have an open blocker: one read on each forge they are on, as
// a standing epic's children are read (#4200). A forge that keeps no blockers blocks none.
func (d *Daemon) openBlockers(ctx context.Context, method string, items []wire.ForgeItem) (map[wire.LineageNode]bool, error) {
	type group struct {
		f     Forge
		refs  []forgeRef
		nodes []wire.LineageNode
	}
	var names []string
	groups := map[string]*group{}
	for _, i := range items {
		f, ref, ok := d.forgeOwning(i.Node)
		if !ok {
			continue
		}
		name := f.Name()
		g := groups[name]
		if g == nil {
			g = &group{f: f}
			groups[name] = g
			names = append(names, name)
		}
		g.refs = append(g.refs, ref)
		g.nodes = append(g.nodes, i.Node)
	}
	out := map[wire.LineageNode]bool{}
	for _, name := range names {
		g := groups[name]
		by, err := g.f.Blockers(ctx, g.refs)
		if c := (*forgeCannot)(nil); errors.As(err, &c) {
			continue
		}
		if err != nil {
			return nil, forgeCannotErr(method, g.f, err)
		}
		for n, ref := range g.refs {
			if slices.ContainsFunc(by[ref], func(b planRef) bool { return b.open }) {
				out[g.nodes[n]] = true
			}
		}
	}
	return out, nil
}

// onHold says the item is on hold (#5747).
func onHold(i wire.ForgeItem) bool { return i.OnHold != nil && *i.OnHold }
