package agentsd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/verified/forgenext"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// nextRows are a forge/next answer's rows as "number: reason; reason", in order.
func nextRows(t *testing.T, next wire.ForgeNext) []string {
	t.Helper()
	out := make([]string, 0, len(next.Rows))
	for n := range next.Rows {
		r := &next.Rows[n]
		if r.Place != int64(n+1) || r.OnHold != onHold(&r.Item) {
			t.Errorf("row %d: %+v", n, *r)
		}
		out = append(out, fmt.Sprintf("%d: %s", refNumber(r.Item.Node.Ref), strings.Join(r.Reasons, "; ")))
	}
	return out
}

func agentsFolder(t *testing.T, d *Daemon) string {
	t.Helper()
	for _, f := range d.folderPaths() {
		if d.folderRepo(f) == (forgeRepo{"github", "alexec/agents"}) {
			return f
		}
	}
	t.Fatal("no folder on alexec/agents")
	return ""
}

// #5689, #7034: the one order. On hold last; then priority high, medium, none, low; then size
// XS, S, M, L, XL, none last; then the oldest, then the lowest number. A milestone's due date
// changes no place.
func TestNextCompare(t *testing.T) {
	t.Parallel()

	at := func(s string) *wire.Date {
		return new(wire.DateOf(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, len(s))))
	}
	sized := func(sizes ...string) []wire.ForgeLabel {
		out := make([]wire.ForgeLabel, 0, len(sizes))
		for _, s := range sizes {
			out = append(out, wire.ForgeLabel{Name: s})
		}
		return out
	}
	item := func(n int, edit func(*wire.ForgeItem)) wire.ForgeItem {
		i := wire.ForgeItem{Node: wire.LineageNode{Kind: "issue", Ref: fmt.Sprintf("github:issue:a/b#%d", n)}, State: "open"}
		if edit != nil {
			edit(&i)
		}
		return i
	}
	items := []wire.ForgeItem{
		item(1, func(i *wire.ForgeItem) { i.Priority, i.OnHold, i.Labels = new("high"), new(true), sized("size:XS") }),
		item(2, func(i *wire.ForgeItem) { i.Priority, i.Labels = new("low"), sized("size:XS") }),
		item(3, func(i *wire.ForgeItem) { i.Labels = sized("size:XL") }),
		item(4, func(i *wire.ForgeItem) { i.Priority = new("medium") }),
		item(5, func(i *wire.ForgeItem) { i.Priority, i.Labels = new("high"), sized("Size:m") }),
		item(6, func(i *wire.ForgeItem) { i.Priority, i.Labels = new("high"), sized("size:S", "size:L") }),
		item(7, func(i *wire.ForgeItem) { i.Priority, i.CreatedAt, i.Labels = new("high"), at("xx"), sized("size:XS") }),
		item(8, func(i *wire.ForgeItem) { i.Priority, i.CreatedAt, i.Labels = new("high"), at("x"), sized("size:XS") }),
		item(9, func(i *wire.ForgeItem) { i.Priority, i.MilestoneDue = new("high"), at("") }),
		item(10, func(i *wire.ForgeItem) { i.Priority, i.Labels = new("high"), sized("size: S ") }),
		item(11, func(i *wire.ForgeItem) { i.OnHold = new(true) }),
		item(12, func(i *wire.ForgeItem) { i.Labels = sized("size:XS") }),
	}
	nextOrder(items)
	got := make([]string, 0, len(items))
	for _, i := range items {
		got = append(got, strconv.Itoa(refNumber(i.Node.Ref)))
	}
	if strings.Join(got, " ") != "8 7 10 5 6 9 4 12 3 2 1 11" {
		t.Fatalf("order: %v", got)
	}
	due := wire.DateOf(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))
	i := wire.ForgeItem{Milestone: new("Work"), MilestoneDue: &due, Priority: new("high"), OnHold: new(true),
		Labels: sized("size:S")}
	if r := strings.Join(nextReasons(&i, true), "; "); r != "on hold; priority high; size S; oldest" {
		t.Errorf("reasons: %q", r)
	}
	if r := strings.Join(nextReasons(&wire.ForgeItem{Milestone: new("Later"), Labels: sized("size:huge")}, false), "; "); r != "no priority; no size" {
		t.Errorf("reasons: %q", r)
	}
}

// #5689: forge/next of a folder gives its open issues that are ready, in the one order, with
// reasons: not an epic, not assigned, not blocked by an open issue, not labelled on a session
// that is not archived, not fixed by an open pull request; on hold ones come last, marked.
func TestForgeNextOfAFolder(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	year := time.Now().UTC().Year()
	issue := func(n int, created string, labels ...string) githubmcp.Item {
		i := planIssue(n, "open", labels...)
		i.CreatedAt = created
		return i
	}
	dated := issue(23, "2026-11-01T00:00:00Z", "priority:high")
	dated.Milestone, dated.MilestoneDue = "Work", fmt.Sprintf("%d-11-20T00:00:00Z", year)
	small := issue(33, "2026-11-02T00:00:00Z", "priority:high", "size:S")
	assigned := issue(22, "", "priority:high")
	assigned.Assignees = []string{"alexec"}
	gh.open = []githubmcp.Item{
		issue(34, "", "priority:urgent"),
		issue(35, "", "priority:lowest"),
		issue(20, "2026-01-01T00:00:00Z", "priority:low"),
		issue(21, "2026-01-01T00:00:00Z"),
		assigned, dated,
		issue(25, "2026-10-02T00:00:00Z", "priority:high"),
		issue(24, "2026-10-01T00:00:00Z", "priority:high"),
		issue(26, "", "epic", "priority:high"),
		issue(27, "", "priority:high"),
		issue(28, "", "priority:high", "On Hold"),
		issue(30, "", "priority:medium"),
		issue(31, "2026-09-01T00:00:00Z"),
		issue(32, "", "priority:high"),
		small,
	}
	gh.blockers = map[int][]githubmcp.Ref{27: {{Repo: "alexec/agents", Number: 99, Open: true}},
		32: {{Repo: "alexec/agents", Number: 98, Open: false}}}
	seeded(t, d, folder, func(a *wire.Agent) { withRefs(a, "github", "alexec/agents", "#21"); a.State = wire.AgentStateFinished })
	seeded(t, d, folder, func(a *wire.Agent) {
		withRefs(a, "github", "alexec/agents", "#20")
		a.State, a.ArchivedReason = wire.AgentStateArchived, new(wire.AgentArchivedReasonByUser)
	})
	repo := forgeRepo{"github", "alexec/agents"}
	d.lineageDo(func() { d.link(repo.pr(40), repo.issue(30), lineage.RelFixes, lineage.SourcePRBody) })
	d.lineageSettle(2 * time.Second)

	var next wire.ForgeNext
	if err := json.Unmarshal(c.call(t, 1, "forge/next", wire.ForgeNextRequest{Folder: folder}), &next); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"34: priority urgent; no size",
		"33: priority high; size S",
		"24: priority high; no size; oldest",
		"25: priority high; no size; oldest",
		"23: priority high; no size; oldest",
		"32: priority high; no size",
		"31: no priority; no size",
		"20: priority low; no size",
		"35: priority lowest; no size",
		"28: on hold; priority high; no size",
	}
	if got := nextRows(t, next); strings.Join(got, "\n") != strings.Join(want, "\n") || next.ReadAt == 0 || !next.Rows[len(want)-1].OnHold {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}

	for _, bad := range []wire.ForgeNextRequest{{}, {Folder: "/nowhere"}} {
		if _, err := d.forgeNext(t.Context(), bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

// Epics are gone (#10152): an issue's parent puts it neither on hold nor behind a blocker, an
// issue labelled epic is a group and not work, and a call that still sends level or epic gets no
// rows.
func TestForgeNextHasNoEpics(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	under := func(i githubmcp.Item, parent int) githubmcp.Item {
		i.ParentRepo, i.ParentNumber = "alexec/agents", parent
		return i
	}
	gh.epics = []githubmcp.Item{planIssue(50, "open", "epic", "on hold"), planIssue(52, "open", "epic")}
	gh.open = []githubmcp.Item{
		under(planIssue(60, "open", "priority:high"), 50),
		under(planIssue(63, "open", "priority:medium"), 52),
		planIssue(64, "open"),
		planIssue(66, "open", "epic", "priority:high"),
		under(planIssue(65, "open", "on hold"), 50),
	}
	gh.blockers = map[int][]githubmcp.Ref{52: {{Repo: "alexec/agents", Number: 99, Open: true}}}
	call := func(id int, r wire.ForgeNextRequest) string {
		t.Helper()
		var next wire.ForgeNext
		if err := json.Unmarshal(c.call(t, id, "forge/next", r), &next); err != nil {
			t.Fatal(err)
		}
		return strings.Join(nextRows(t, next), "\n")
	}
	if got := call(1, wire.ForgeNextRequest{Folder: folder}); got != strings.Join([]string{
		"60: priority high; no size",
		"63: priority medium; no size",
		"64: no priority; no size",
		"65: on hold; no priority; no size",
	}, "\n") {
		t.Fatalf("issues:\n%s", got)
	}
	if got := call(2, wire.ForgeNextRequest{Folder: folder, Level: new("epic")}); got != "" {
		t.Fatalf("level epic:\n%s", got)
	}
	if got := call(3, wire.ForgeNextRequest{Folder: folder, Epic: &wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#52"}}); got != "" {
		t.Fatalf("an epic's children:\n%s", got)
	}
}

// folderOn is the folder whose remote is repo.
func folderOn(t *testing.T, d *Daemon, repo forgeRepo) string {
	t.Helper()
	for _, f := range d.folderPaths() {
		if got := d.folderRepo(f); got.forge == repo.forge && strings.EqualFold(got.path, repo.path) {
			return f
		}
	}
	t.Fatalf("no folder on %v", repo)
	return ""
}

// #7343: GitLab's list does not say an issue's parent, so forge/next reads the parents of the
// issues in one read. The parent changes no row: an epic on hold puts nothing on hold (#10152).
func TestForgeNextReadsGitLabParentsOnce(t *testing.T) {
	t.Parallel()

	d, c, _, gl, _, _ := allForgesDaemon(t)
	folder := folderOn(t, d, forgeRepo{"gitlab", "group/app"})
	gl.epics = []gitlabmcp.Item{{Project: "Group/App", Number: 5, State: "open", Title: "Held epic", Labels: []string{"epic", "on hold"},
		UpdatedAt: "2026-11-01T08:00:00Z"}}
	gl.parents = map[int]gitlabmcp.Ref{4: {Project: "Group/App", Number: 5, Open: true}}
	gl.blockers = map[int][]gitlabmcp.Ref{}

	var next wire.ForgeNext
	if err := json.Unmarshal(c.call(t, 1, "forge/next", wire.ForgeNextRequest{Folder: folder}), &next); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(nextRows(t, next), "\n"); got != "3: no priority; no size; oldest\n4: no priority; no size" {
		t.Errorf("rows:\n%s", got)
	}
	gl.mu.Lock()
	defer gl.mu.Unlock()
	if fmt.Sprint(gl.parented) != "[Group/App[4 3]]" {
		t.Errorf("parents asked %q", gl.parented)
	}
}

// #7343: Forgejo's issues keep no parent in forge/next, as an epic's children there are the
// issues it depends on, which are its blockers too; their parents are not read.
func TestForgeNextReadsNoForgejoParents(t *testing.T) {
	t.Parallel()

	d, c, fj, _ := forgejoDaemon(t)
	folder := folderOn(t, d, forgeRepo{"forgejo", "walkalex/app"})
	c.call(t, 1, "forge/next", wire.ForgeNextRequest{Folder: folder})
	fj.mu.Lock()
	defer fj.mu.Unlock()
	if len(fj.parented) != 0 {
		t.Errorf("parents asked %q", fj.parented)
	}
}

// Two forge/next calls at once read each issue's blockers once (#8271), and an issue with an
// open blocker is left out.
func TestForgeNextReadsEachIssuesBlockersOnceAcrossCalls(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	for n := 50; n < 85; n++ {
		gh.open = append(gh.open, planIssue(n, "open"))
	}
	gh.blockers = map[int][]githubmcp.Ref{52: {{Repo: "alexec/agents", Number: 99, Open: true}}}

	var first, second wire.ForgeNext
	var firstErr, secondErr error
	var wg sync.WaitGroup
	wg.Go(func() { first, firstErr = d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder}) })
	wg.Go(func() { second, secondErr = d.forgeNext(t.Context(), wire.ForgeNextRequest{Folder: folder}) })
	wg.Wait()
	must(t, firstErr)
	must(t, secondErr)
	for _, next := range []wire.ForgeNext{first, second} {
		if got := nextRows(t, next); len(got) != 34 || slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, "52:") }) {
			t.Errorf("%d rows, with 52 left out: %v", len(got), got)
		}
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	sent := map[int]int{}
	for _, batch := range gh.blocked {
		for _, n := range batch {
			sent[n]++
		}
	}
	for n, times := range sent {
		if times != 1 {
			t.Errorf("#%d's blockers sent %d times: %v", n, times, gh.blocked)
		}
	}
}

// #9474: one GitHub Blockers read keeps githubmcp.BlockersMost numbers, so 150 issues are read in
// chunks, and the blocker of the last issue is still found.
func TestGitHubBlockersReadsEveryIssueInChunks(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	f := githubForge{d: d}
	var refs []forgeRef
	for n := 1000; n < 1150; n++ {
		ref, ok := f.Owns(forgeRepo{"github", "alexec/agents"}.issue(n))
		if !ok {
			t.Fatalf("#%d is not on GitHub", n)
		}
		refs = append(refs, ref)
	}
	gh.blockers = map[int][]githubmcp.Ref{1149: {{Repo: "alexec/agents", Number: 99, Open: true}}}

	by, err := f.Blockers(t.Context(), refs)
	must(t, err)
	if got := by[refs[149]]; len(got) != 1 || !got[0].open || got[0].node != (forgeRepo{"github", "alexec/agents"}.issue(99)) {
		t.Fatalf("issue 150's blockers = %+v", got)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	sent := 0
	for _, batch := range gh.blocked {
		if len(batch) > githubmcp.BlockersMost {
			t.Errorf("a read of %d numbers, more than %d", len(batch), githubmcp.BlockersMost)
		}
		sent += len(batch)
	}
	if len(gh.blocked) != 2 || sent != 150 {
		t.Fatalf("reads = %d of %d numbers, want 2 of 150", len(gh.blocked), sent)
	}
}

// The proved size rank (#9311) puts no size after the sizes of nextSizes.
func TestNextSizesAreTheProvedSizes(t *testing.T) {
	t.Parallel()
	if len(nextSizes) != forgenext.SizeCount {
		t.Fatalf("nextSizes has %d sizes, forgenext.SizeCount is %d", len(nextSizes), forgenext.SizeCount)
	}
}

// A blocker the forge says, that lineage has no link for, still leaves the issue out (#8276).
func TestForgeNextForgeBlockerAbsentFromLineage(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	folder := agentsFolder(t, d)
	gh.open = []githubmcp.Item{planIssue(9311, "open", "task"), planIssue(9312, "open", "task", "priority:high")}
	gh.blockers = map[int][]githubmcp.Ref{9312: {{Repo: "alexec/agents", Number: 9999, Open: true}}}
	st := d.lineage()
	blocker := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#9999"}
	if _, ok := st.Snapshot(blocker.Ref); ok {
		t.Fatal("lineage knows the blocker")
	}
	child := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#9312"}
	if links := st.ActiveFrom(st.Canon(child), lineage.RelBlockedBy); len(links) != 0 {
		t.Fatalf("lineage has the issue's blockers: %v", links)
	}
	var next wire.ForgeNext
	if err := json.Unmarshal(c.call(t, 1, "forge/next", wire.ForgeNextRequest{Folder: folder}), &next); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(nextRows(t, next), "\n"); got != "9311: no priority; no size" {
		t.Fatalf("issues:\n%s", got)
	}
}
