package agentsd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/forgenext"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// forge/next (#5689): the work that is ready, in one order, with the reason for each place, so
// Autopilot and Work take the same next item (#10152). The order is one for every folder (Alex,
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

// nextCompare is the one order (#5689, #7034): not on hold first; priority urgent, high, medium,
// none, low, lowest; size XS, S, M, L, XL, none last; the oldest first (createdAt, none last),
// then the lowest number, then the ref, so the order is total. forgenext.Compare is proved
// (#9311); the ref is the last tie-break, outside the proof.
func nextCompare(a, b wire.ForgeItem) int { //nolint:gocritic // hugeParam: the function is used as a value of this type
	hasA, ageA, hasB, ageB := dateKeys(a.CreatedAt, b.CreatedAt)
	return cmp.Or(forgenext.Compare(
		boolRank(onHold(&a)), itemPriorityRank(&a), sizeRank(&a), hasA, ageA, refNumber(a.Node.Ref),
		boolRank(onHold(&b)), itemPriorityRank(&b), sizeRank(&b), hasB, ageB, refNumber(b.Node.Ref)),
		cmp.Compare(a.Node.Ref, b.Node.Ref))
}

// nextKeys compares on hold, priority and size: the keys before the age.
func nextKeys(a, b wire.ForgeItem) int { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	return cmp.Or(cmp.Compare(boolRank(onHold(&a)), boolRank(onHold(&b))),
		cmp.Compare(itemPriorityRank(&a), itemPriorityRank(&b)), cmp.Compare(sizeRank(&a), sizeRank(&b)))
}

// nextSizes are the sizes of the points rubric (#4532), the smallest first.
var nextSizes = []string{"XS", "S", "M", "L", "XL"}

// itemSize is the size of an item's size: label (#4532), in any case, as XS to XL: the larger of
// two, and "" for none.
func itemSize(i *wire.ForgeItem) string {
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
func sizeRank(i *wire.ForgeItem) int { return forgenext.SizeRank(slices.Index(nextSizes, itemSize(i))) }

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// dateKeys are the age keys of forgenext.Compare for two dates: whether each has a date, and,
// when both have one, an age for a that is the order of the dates (-1, 0 or 1) against 0 for b,
// so the comparison is that of the dates themselves, with no rounding of a float to an int.
func dateKeys(a, b *wire.Date) (hasA bool, ageA int, hasB bool, ageB int) {
	if a == nil || b == nil {
		return a != nil, 0, b != nil, 0
	}
	return true, cmp.Compare(*a, *b), true, 0
}

// nextOrder sorts items in the one order.
func nextOrder(items []wire.ForgeItem) { slices.SortStableFunc(items, nextCompare) }

// nextReasons are the short words for the keys that put i where it is; aged says its age
// put it above the next row, which ties with it on every key before the age.
func nextReasons(i *wire.ForgeItem, aged bool) []string {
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

// forgeNext is forge/next: the folder's open issues that are ready, and those on hold that are
// otherwise ready, in the one order. Epics are gone (#10152): an issue labelled epic is a group in
// the forge, not work, and is left out; a call that still sends level or epic gets no rows.
func (d *Daemon) forgeNext(ctx context.Context, r wire.ForgeNextRequest) (wire.ForgeNext, error) {
	return d.forgeNextWithRanks(ctx, r, nil)
}

// forgeNextWithRanks optionally gives Autopilot the effective priority of each ready row.
func (d *Daemon) forgeNextWithRanks(ctx context.Context, r wire.ForgeNextRequest, ranks map[wire.LineageNode]int) (wire.ForgeNext, error) {
	const method = "forge/next"
	if strings.TrimSpace(r.Folder) == "" {
		return wire.ForgeNext{}, Invalid("%s: folder is required", method)
	}
	if !slices.Contains(d.folderPaths(), r.Folder) {
		return wire.ForgeNext{}, Invalid("%s: %s is not a folder on this machine", method, r.Folder)
	}
	out := wire.ForgeNext{Rows: []wire.ForgeNextRow{}, ReadAt: wire.DateOf(nowFunc())}
	if strings.TrimSpace(deref(r.Level)) != "" || r.Epic != nil {
		return out, nil
	}
	taken := d.takenIssues()
	keep := func(i wire.ForgeItem) bool {
		if i.Node.Kind != lineage.KindIssue || i.State != "open" || len(i.Assignees) > 0 || taken[strings.ToLower(i.Node.Ref)] || slices.ContainsFunc(forgeWorkRefs(&i), func(ref wire.SessionRefInput) bool {
			return taken[refNode(&ref).Ref]
		}) {
			return false
		}
		return deref(i.Level) != "epic" && !hasLabel(&i, "epic") && !d.prTakes(i.Node)
	}
	candidates, err := d.forgeNextReadOpen(ctx, method, r.Folder, keep, &out)
	if err != nil {
		return wire.ForgeNext{}, err
	}
	if r.Blocked != nil && *r.Blocked {
		return d.forgeNextBlocked(ctx, method, candidates, out)
	}
	ready := d.nextReady(candidates)
	items := nextReadyItems(ready)
	blocked, err := d.openBlockers(ctx, method, items)
	if err != nil {
		return wire.ForgeNext{}, err
	}
	items = slices.DeleteFunc(items, func(i wire.ForgeItem) bool { return !forgenext.Keep(true, blocked[i.Node]) })
	collectNextRanks(ranks, ready, blocked)
	for n := range items {
		i := &items[n]
		aged := n+1 < len(items) && nextKeys(*i, items[n+1]) == 0
		out.Rows = append(out.Rows, wire.ForgeNextRow{Item: *i, Place: int64(n + 1), Reasons: nextReasons(i, aged), OnHold: onHold(i),
			Ready: true, WaitsFor: []wire.ForgeNextWait{}, OwnKey: nextReasons(i, false)})
	}
	return out, nil
}

func collectNextRanks(ranks map[wire.LineageNode]int, ready []*nextVertex, blocked map[wire.LineageNode]bool) {
	if ranks == nil {
		return
	}
	for _, v := range ready {
		if !blocked[v.item.Node] {
			ranks[v.item.Node] = v.effective.key.priority
		}
	}
}

func nextReadyItems(vertices []*nextVertex) []wire.ForgeItem {
	items := make([]wire.ForgeItem, 0, len(vertices))
	for _, v := range vertices {
		items = append(items, v.item)
	}
	return items
}

func (d *Daemon) forgeNextBlocked(ctx context.Context, method string, candidates []wire.ForgeItem, out wire.ForgeNext) (wire.ForgeNext, error) {
	verticesReady := d.nextReady(candidates)
	ready := nextReadyItems(verticesReady)
	confirmed, err := d.openBlockers(ctx, method, ready)
	if err != nil {
		return wire.ForgeNext{}, err
	}
	ready = slices.DeleteFunc(ready, func(i wire.ForgeItem) bool { return !forgenext.Keep(true, confirmed[i.Node]) })
	vertices := d.nextGraph(candidates)
	// A blocker the forge says, that lineage has no link for yet, still makes the row wait (#8276).
	for _, v := range vertices {
		v.outside = v.outside || confirmed[v.item.Node]
	}
	nextEffectiveKeys(vertices)
	order := nextBlockedOrder(vertices, ready, nextMost)
	cyclic := nextCycleVertices(vertices)
	// The index's copy of a blocker can be stale or missing; the forge says whether it is open now.
	items := make([]wire.ForgeItem, len(order))
	for n, vertex := range order {
		items[n] = vertex.item
	}
	live, err := d.forgeBlockers(ctx, method, items)
	if err != nil {
		return wire.ForgeNext{}, err
	}
	for n, vertex := range order {
		out.Rows = append(out.Rows, d.nextBlockedRow(vertex, cyclic, n+1, live[vertex.item.Node]))
	}
	return out, nil
}

func (d *Daemon) nextBlockedRow(v *nextVertex, cyclic map[wire.LineageNode]bool, place int, live []planRef) wire.ForgeNextRow {
	waits := d.nextWaitsFor(v, cyclic)
	outside := v.outside
	if live != nil {
		outside = slices.ContainsFunc(live, func(b planRef) bool { return b.open })
		st := d.lineage()
		closed := map[wire.LineageNode]bool{}
		for _, b := range live {
			if !b.open {
				closed[st.Canon(b.node)] = true
			}
		}
		waits = slices.DeleteFunc(waits, func(w wire.ForgeNextWait) bool {
			return slices.ContainsFunc(v.blockers, func(n wire.LineageNode) bool { return n.Ref == w.Ref && closed[st.Canon(n)] })
		})
	}
	reasons := nextReasons(&v.item, false)
	for _, wait := range waits {
		reasons = append(reasons, nextWaitReasons(wait)...)
	}
	if v.effective != nil && v.effective != v && v.effective.key.compare(v.key) < 0 {
		reasons = append([]string{fmt.Sprintf("first because it blocks #%d (%s)", refNumber(v.effective.item.Node.Ref), strings.Join(nextReasons(&v.effective.item, false), ", "))}, reasons...)
	}
	return wire.ForgeNextRow{Item: v.item, Place: int64(place), Reasons: reasons, OnHold: onHold(&v.item), Ready: len(waits) == 0 && !outside,
		WaitsFor: waits, OwnKey: nextReasons(&v.item, false)}
}

func nextWaitReasons(wait wire.ForgeNextWait) []string {
	base := fmt.Sprintf("waits for #%d", refNumber(wait.Ref))
	if wait.Why == "onHold" {
		base += ", which is on hold"
	}
	out := []string{base}
	for _, worker := range wait.WorkedOn {
		if worker.Kind == "pr" {
			out = append(out, fmt.Sprintf("waits for #%d, PR #%d is open", refNumber(wait.Ref), refNumber(worker.Ref)))
		} else {
			out = append(out, fmt.Sprintf("waits for #%d, worked on by %s", refNumber(wait.Ref), worker.Name))
		}
	}
	return out
}

// nextPages is how many pages of open issues forge/next reads.
const nextPages = 5

// forgeNextReadOpen reads the folder's open issues that keep keeps, at most nextPages pages. It
// adds each new error of the forges to out.
func (d *Daemon) forgeNextReadOpen(ctx context.Context, method, folder string, keep func(wire.ForgeItem) bool, out *wire.ForgeNext) ([]wire.ForgeItem, error) {
	q := wire.ForgeListRequest{Folder: &folder, State: new("open"), Limit: new(int64(forgeListMost))}
	var all []wire.ForgeItem
	for range nextPages {
		page, err := d.forgeList(ctx, false, &q)
		if err != nil {
			return nil, Invalid("%s: %v", method, strings.TrimPrefix(err.Error(), "forge/issues: "))
		}
		for _, e := range page.Errors {
			if !slices.Contains(out.Errors, e) {
				out.Errors = append(out.Errors, e)
			}
		}
		for j := range page.Items {
			i := &page.Items[j]
			if keep(*i) {
				all = append(all, *i)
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
	for n := range items {
		i := &items[n]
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
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.State == wire.AgentStateArchived {
			continue
		}
		for i := range a.WorksOn {
			ref := &a.WorksOn[i]
			if ref.Ref.Key.ItemKind == "issue" {
				out[refNode(&ref.Ref).Ref] = true
			}
		}
		for _, n := range d.refIssues(a) {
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
	by, err := d.forgeBlockers(ctx, method, items)
	if err != nil {
		return nil, err
	}
	out := map[wire.LineageNode]bool{}
	for node, refs := range by {
		if slices.ContainsFunc(refs, func(b planRef) bool { return b.open }) {
			out[node] = true
		}
	}
	return out, nil
}

// forgeBlockers reads the blockers of items, each with whether the forge says it is open now: one
// read on each forge they are on. An item on a forge that keeps no blockers is left out.
func (d *Daemon) forgeBlockers(ctx context.Context, method string, items []wire.ForgeItem) (map[wire.LineageNode][]planRef, error) {
	type group struct {
		f     Forge
		refs  []forgeRef
		nodes []wire.LineageNode
	}
	var names []string
	groups := map[string]*group{}
	for j := range items {
		i := &items[j]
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
	out := map[wire.LineageNode][]planRef{}
	for _, name := range names {
		g := groups[name]
		by, err := d.joinedBlockers(ctx, g.f, g.refs)
		if c := (*forgeCannot)(nil); errors.As(err, &c) {
			continue
		}
		if err != nil {
			return nil, forgeCannotErr(method, g.f, err)
		}
		for n, ref := range g.refs {
			out[g.nodes[n]] = by[ref]
		}
	}
	return out, nil
}

// blockersKeep is how long a finished blocker read answers the same refs (#8271). One refresh of
// Work Next asks for its rows and the Epic menu at once, and both check the open epics' blockers;
// the second check can start just after the first ends. It is short beside the list cache under it.
const blockersKeep = 10 * time.Second

type blockerKey struct {
	forge string
	ref   forgeRef
}

// blockerRead is one read of a forge's blockers: in flight until done closes, then kept for
// blockersKeep from ended.
type blockerRead struct {
	done  chan struct{}
	by    map[forgeRef][]planRef
	err   error
	ended time.Time
}

// blockerBook joins blocker reads per ref (#8271): a ref that another forge/next is reading, or read
// in the last blockersKeep, is not sent again. It holds only the refs of the last blockersKeep.
type blockerBook struct {
	mu    sync.Mutex
	reads map[blockerKey]*blockerRead
}

// joinedBlockers is f.Blockers(refs), with each ref read once across the forge/next calls in flight.
// It sends one batch of the refs that no read has or is getting, and waits for the others.
func (d *Daemon) joinedBlockers(ctx context.Context, f Forge, refs []forgeRef) (map[forgeRef][]planRef, error) {
	name := f.Name()
	own := &blockerRead{done: make(chan struct{})}
	var mine []forgeRef
	others := map[forgeRef]*blockerRead{}
	b := &d.blockers
	b.mu.Lock()
	if b.reads == nil {
		b.reads = map[blockerKey]*blockerRead{}
	}
	now := time.Now()
	maps.DeleteFunc(b.reads, func(_ blockerKey, r *blockerRead) bool {
		return !r.ended.IsZero() && now.Sub(r.ended) > blockersKeep
	})
	for _, ref := range refs {
		key := blockerKey{name, ref}
		if r, ok := b.reads[key]; ok {
			others[ref] = r
			continue
		}
		b.reads[key] = own
		mine = append(mine, ref)
	}
	b.mu.Unlock()
	out := map[forgeRef][]planRef{}
	if len(mine) > 0 {
		// The read is shared, so a caller that goes away does not cancel it for the others.
		by, err := f.Blockers(context.WithoutCancel(ctx), mine)
		b.mu.Lock()
		own.by, own.err, own.ended = by, err, time.Now()
		if err != nil {
			for _, ref := range mine {
				delete(b.reads, blockerKey{name, ref})
			}
		}
		b.mu.Unlock()
		close(own.done)
		if err != nil {
			return nil, err
		}
		for _, ref := range mine {
			out[ref] = by[ref]
		}
	}
	for ref, r := range others {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.done:
		}
		if r.err != nil {
			return nil, r.err
		}
		out[ref] = r.by[ref]
	}
	return out, nil
}

// onHold says the item is on hold (#5747).
func onHold(i *wire.ForgeItem) bool { return i.OnHold != nil && *i.OnHold }
