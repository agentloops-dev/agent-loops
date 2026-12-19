package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	controlstore "github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestWorkLaneBoardUsesDocumentFiltersAndCurrentBlockers(t *testing.T) {
	d, c, _, _ := forgeDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	var folder string
	for _, path := range d.folderPaths() {
		if d.folderRepo(path) == repo {
			folder = path
			break
		}
	}
	if folder == "" {
		t.Fatal("fixture folder missing")
	}
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(folder, folderConfig), []byte(`{"project":"p1"}`), 0o600))
	dir := filepath.Join(folder, "docs", "lanes")
	must(t, os.MkdirAll(dir, 0o700))
	doc := func(name, title, query, order string) {
		t.Helper()
		body := "---\ntype: lane\nref: " + name + "\nforge: github\nquery: '" + query + "'\norder: " + order +
			"\n---\n# " + title + "\n\n## Rationale\nSort the known issues.\n"
		must(t, os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o600))
	}
	const scope = "repo:alexec/agents is:issue is:open"
	doc("delivery", "Delivery", scope+` label:"core work" label:ready`, "updated-asc")
	doc("quality", "Quality", scope+" label:bug", "updated-desc")
	now := time.Now()
	d.pollPlanningDocs(t.Context(), now)

	st := d.lineage()
	put := func(n int, state string, at time.Time, labels ...string) {
		t.Helper()
		issue := repo.issue(n)
		must(t, st.PutSnapshot(lineage.Snapshot{Ref: issue.Ref, Type: issue.Kind, State: state, UpdatedAt: wire.DateOf(at), Labels: labels,
			CreatedAt: new(wire.DateOf(now)), OnHold: slices.Contains(labels, "on hold")}))
	}
	put(10, "open", now, "Core Work", "ready")
	put(11, "open", now.Add(-time.Minute), "core work", "ready", "bug")
	put(12, "open", now, "core work", "ready", "on hold")
	put(13, "open", now, "bug")
	put(14, "closed", now, "core work", "ready")
	put(15, "deleted", now, "bug")
	labels := make([]string, lineage.SnapshotLabelsMost)
	for i := range labels {
		labels[i] = string(rune('a' + i))
	}
	put(16, "open", now, labels...)
	link := func(from, to wire.LineageNode, rel string) {
		t.Helper()
		_, err := st.Link(wire.LineageLinkRequest{From: from, To: to, Rel: rel, Source: lineage.SourceForge}, now)
		must(t, err)
	}
	link(repo.issue(11), repo.issue(13), lineage.RelBlockedBy)
	link(repo.issue(13), repo.node(lineage.KindLane, lineage.KindLane, "delivery"), lineage.RelReferences)
	read := func(project string) wire.WorkLaneBoard {
		t.Helper()
		var board wire.WorkLaneBoard
		mustUnmarshal(t, c.call(t, 40, "work/lane-board", wire.WorkLaneBoardRequest{Project: project}), &board)
		return board
	}
	if board := read("elsewhere"); len(board.Lanes) != 0 {
		t.Fatalf("lanes outside project: %+v", board)
	}
	board := read("p1")
	if len(board.Lanes) != 2 {
		t.Fatalf("want two lanes, got %+v", board)
	}
	assertOrder := func(lane wire.WorkLaneColumn, numbers ...int) {
		t.Helper()
		want := make([]string, 0, len(numbers))
		for _, n := range numbers {
			want = append(want, repo.issue(n).Ref)
		}
		got := make([]string, 0, len(lane.Issues))
		for _, issue := range lane.Issues {
			got = append(got, issue.Ref)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: order %v, want %v", lane.Title, got, want)
		}
	}
	// The forge's order, whatever the lane's own (#8027): no priority or age here, so the lowest number first.
	assertOrder(board.Lanes[0], 10, 11, 12)
	assertOrder(board.Lanes[1], 11, 13)
	if lane := board.Lanes[0]; deref(lane.Description) != "Sort the known issues." || lane.Document != nil ||
		deref(lane.DocRef) != "github:doc:alexec/agents#docs/lanes/delivery.md" {
		t.Fatalf("lane text: description %q, document %v, doc ref %q", deref(lane.Description), lane.Document, deref(lane.DocRef))
	}
	blockers := board.Lanes[0].Issues[1].Blockers
	if len(blockers) != 1 || len(blockers[0].Lanes) != 1 || blockers[0].Lanes[0].Title != "Quality" ||
		len(board.Lanes[1].Issues[0].Blockers) != 0 {
		t.Fatalf("want a cross-lane tag only in Delivery, got %+v", board)
	}
	// #11 waits for #13, which is open: blocked in both lanes; #10 is not (#8027).
	isTrue := func(b *bool) bool { return b != nil && *b }
	if !isTrue(board.Lanes[0].Issues[1].Blocked) || !isTrue(board.Lanes[1].Issues[0].Blocked) ||
		board.Lanes[0].Issues[0].Blocked != nil {
		t.Fatalf("blocked: %+v", board)
	}
	if !board.Lanes[0].Incomplete || !board.Lanes[1].Incomplete || board.Lanes[0].ReadyCount != nil || board.Lanes[1].ReadyCount != nil {
		t.Fatalf("capped labels should mark the lanes incomplete: %+v", board)
	}

	put(13, "closed", now.Add(time.Second), "bug")
	put(16, "deleted", now.Add(time.Second))
	doc("delivery", "Delivery", `repo:alexec/agents is:issue label:"core work" label:ready`, "updated-desc")
	d.pollPlanningDocs(t.Context(), now.Add(time.Second))
	board = read("p1")
	assertOrder(board.Lanes[0], 10, 11, 14, 12)
	assertOrder(board.Lanes[1], 11)
	for i, want := range []int64{2, 1} {
		if count := board.Lanes[i].ReadyCount; count == nil || *count != want {
			t.Fatalf("%s: ready count %v, want %d", board.Lanes[i].Title, count, want)
		}
	}
	if len(board.Lanes[0].Issues[1].Blockers) > 0 || board.Lanes[0].Issues[1].Blocked != nil {
		t.Fatalf("closed blocker still shown: %+v", board.Lanes[0])
	}
}

func TestStandingLaneMembershipAndOrder(t *testing.T) {
	d, _, _, _ := forgeDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	st := d.lineage()
	now := time.Now()
	filter, err := compileLaneFilter("github", "repo:alexec/agents is:issue is:open no:parent-issue -label:bug -label:epic", "forge-next")
	must(t, err)
	lane := boardLane{filter: filter}
	makeIssue := func(n int, priority, size string, age int, labels ...string) lineage.Snapshot {
		return lineage.Snapshot{Ref: repo.issue(n).Ref, Type: lineage.KindIssue, State: lineage.SnapshotOpen,
			CreatedAt: new(wire.DateOf(now.AddDate(0, 0, -age))), Priority: priority, Size: size, Labels: labels}
	}
	held := makeIssue(7, "high", "XS", 30)
	held.OnHold = true
	_, err = st.Link(wire.LineageLinkRequest{From: repo.issue(5), To: repo.issue(9),
		Rel: lineage.RelPartOf, Source: lineage.SourceForge}, now)
	must(t, err)
	lane.collectIssues(st, []lineage.Snapshot{
		makeIssue(1, "medium", "XS", 30),
		makeIssue(2, "high", "S", 10),
		makeIssue(3, "high", "XS", 1),
		makeIssue(8, "high", "XS", 2),
		makeIssue(4, "high", "XS", 20, "Bug"),
		makeIssue(5, "high", "XS", 20),
		makeIssue(6, "high", "XS", 20, "epic"),
		held,
	}, map[string][]wire.WorkLaneName{})
	got := make([]string, 0, len(lane.Issues))
	for _, item := range lane.Issues {
		got = append(got, item.Ref)
	}
	want := []string{repo.issue(8).Ref, repo.issue(3).Ref, repo.issue(2).Ref, repo.issue(1).Ref, held.Ref}
	if !slices.Equal(got, want) {
		t.Fatalf("standing lane contains %v, want %v", got, want)
	}
}

// A lane board read for one lane, a page at a time, with the leads of the lane and of each
// member on the page (#8106): the page starts again from 1 when the members change, and a read
// that asks for none of it is as before.
func TestWorkLaneBoardPagesAndLeads(t *testing.T) {
	d, c, _, _ := forgeDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	var folder string
	for _, path := range d.folderPaths() {
		if d.folderRepo(path) == repo {
			folder = path
			break
		}
	}
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(folder, folderConfig), []byte(`{"project":"p1"}`), 0o600))
	dir := filepath.Join(folder, "docs", "lanes")
	must(t, os.MkdirAll(dir, 0o700))
	for _, name := range []string{"delivery", "quality"} {
		body := "---\ntype: lane\nref: " + name + "\nforge: github\nquery: 'repo:alexec/agents is:issue is:open label:" + name +
			"'\norder: updated-asc\n---\n# " + name + "\n\n## Rationale\nShip it.\n"
		must(t, os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o600))
	}
	now := time.Now()
	d.pollPlanningDocs(t.Context(), now)
	st := d.lineage()
	put := func(n int, labels ...string) {
		t.Helper()
		issue := repo.issue(n)
		must(t, st.PutSnapshot(lineage.Snapshot{Ref: issue.Ref, Type: issue.Kind, State: "open", UpdatedAt: wire.DateOf(now),
			Labels: labels, CreatedAt: new(wire.DateOf(now))}))
	}
	for n := 1; n <= 5; n++ {
		put(n, "delivery")
	}
	lane := repo.node(lineage.KindLane, lineage.KindLane, "delivery").Ref
	scope := d.admissionScope(folder)
	// The first read brings the old leads in and cuts the scope over (#8108), so a start is not deferred.
	if got := readLead(t, d, folder, wire.LeadTarget{Kind: leadtargets.KindLane, Ref: lane}); got != nil {
		t.Fatalf("a lead before any start: %+v", got)
	}
	reserve := func(kind, ref string) {
		t.Helper()
		answer, err := d.leadCall(scope, leadtargets.Request{Operation: leadtargets.OpReserve,
			Target: leadtargets.Target{Kind: kind, Ref: ref}, Session: string(store.NewUUID()), Request: string(store.NewUUID())})
		if err != nil || answer.Refusal != "" {
			t.Fatalf("reserve %s: %+v, %v", ref, answer, err)
		}
	}
	reserve(leadtargets.KindLane, lane)
	reserve(leadtargets.KindIssue, repo.issue(2).Ref)
	read := func(r wire.WorkLaneBoardRequest) wire.WorkLaneBoard {
		t.Helper()
		var board wire.WorkLaneBoard
		mustUnmarshal(t, c.call(t, 41, "work/lane-board", r), &board)
		return board
	}

	old := read(wire.WorkLaneBoardRequest{Project: "p1"})
	if len(old.Lanes) != 2 || len(old.Lanes[0].Issues) != 5 || old.Lanes[0].Page != nil || old.Lanes[0].Lead != nil || old.Lanes[0].Folder != nil {
		t.Fatalf("an old caller's board changed: %+v", old)
	}

	board := read(wire.WorkLaneBoardRequest{Project: "p1", Lane: &lane, Page: new(int64(1)), PageSize: new(int64(2)), Leads: new(true)})
	if len(board.Lanes) != 1 || board.Lanes[0].Ref != lane || board.LeadsUnavailable != nil {
		t.Fatalf("want only the delivery lane: %+v", board)
	}
	col := board.Lanes[0]
	if col.Page == nil || col.Page.Total != 5 || col.Page.PageSize != 2 || len(col.Issues) != 2 ||
		col.Issues[0].Ref != repo.issue(1).Ref || col.Issues[1].Ref != repo.issue(2).Ref {
		t.Fatalf("page 1: %+v %+v", col.Page, col.Issues)
	}
	if col.Lead == nil || col.Lead.Target.Ref != lane || col.Lead.State != wire.WorkLeadStatePending ||
		col.Folder == nil || *col.Folder != store.FolderURL(folder) {
		t.Fatalf("lane lead and folder: %+v %v", col.Lead, col.Folder)
	}
	if col.Issues[0].Lead != nil || col.Issues[1].Lead == nil || col.Issues[1].Lead.Target.Ref != repo.issue(2).Ref {
		t.Fatalf("issue leads: %+v", col.Issues)
	}
	membership := col.Page.Membership

	next := read(wire.WorkLaneBoardRequest{Project: "p1", Lane: &lane, Page: new(int64(3)), PageSize: new(int64(2)), Membership: &membership})
	if p := next.Lanes[0].Page; p.Page != 3 || p.Restarted != nil || len(next.Lanes[0].Issues) != 1 || next.Lanes[0].Issues[0].Ref != repo.issue(5).Ref {
		t.Fatalf("page 3: %+v %+v", p, next.Lanes[0].Issues)
	}

	// Issue 6 joins the lane: the next page starts again from page 1.
	put(6, "delivery")
	again := read(wire.WorkLaneBoardRequest{Project: "p1", Lane: &lane, Page: new(int64(2)), PageSize: new(int64(2)), Membership: &membership})
	if p := again.Lanes[0].Page; p.Page != 1 || p.Restarted == nil || p.Total != 6 || p.Membership == membership {
		t.Fatalf("membership change: %+v", p)
	}

	// A checked issue beyond page 1 still belongs to the lane.
	check := wire.WorkLaneBoardRequest{Project: "p1", Page: new(int64(1)), PageSize: new(int64(2)),
		CheckMembers: map[string][]string{lane: {repo.issue(2).Ref, repo.issue(5).Ref}}}
	if missing := read(check).Lanes[0].MissingMembers; missing == nil || len(missing) != 0 {
		t.Fatalf("both issues still match the lane: %v", missing)
	}
	put(2, "other")
	if missing := read(check).Lanes[0].MissingMembers; len(missing) != 1 || missing[0] != repo.issue(2).Ref {
		t.Fatalf("only issue 2 left the lane: %v", missing)
	}
	if got := readLead(t, d, folder, wire.LeadTarget{Kind: leadtargets.KindIssue, Ref: repo.issue(2).Ref}); got == nil {
		t.Fatal("the issue lead should stay after issue 2 leaves the lane")
	}

	if e := c.callError(t, 42, "work/lane-board", wire.WorkLaneBoardRequest{Project: "p1", PageSize: new(int64(101)), Page: new(int64(1))}); e == nil {
		t.Fatal("a page of 101 should be refused")
	}
}

// A board's leads are one read of the scope's record (#8442): one call to the control plane for
// a page that fits a lookup-many, and one snapshot for a board of more targets than that, where
// the old join read the whole record once per MaxLookup targets.
func TestWorkLaneBoardReadsEachScopeOnce(t *testing.T) {
	d, c, _, _ := forgeDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	var folder string
	for _, path := range d.folderPaths() {
		if d.folderRepo(path) == repo {
			folder = path
			break
		}
	}
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(folder, folderConfig), []byte(`{"project":"p1"}`), 0o600))
	dir := filepath.Join(folder, "docs", "lanes")
	must(t, os.MkdirAll(dir, 0o700))
	body := "---\ntype: lane\nref: delivery\nforge: github\nquery: 'repo:alexec/agents is:issue is:open label:delivery'\n" +
		"order: updated-asc\n---\n# delivery\n\n## Rationale\nShip it.\n"
	must(t, os.WriteFile(filepath.Join(dir, "delivery.md"), []byte(body), 0o600))
	now := time.Now()
	d.pollPlanningDocs(t.Context(), now)
	st := d.lineage()
	const members = leadtargets.MaxLookup + 44
	for n := 1; n <= members; n++ {
		issue := repo.issue(n)
		must(t, st.PutSnapshot(lineage.Snapshot{Ref: issue.Ref, Type: issue.Kind, State: "open", UpdatedAt: wire.DateOf(now),
			Labels: []string{"delivery"}, CreatedAt: new(wire.DateOf(now))}))
	}
	lane := repo.node(lineage.KindLane, lineage.KindLane, "delivery").Ref

	// The project's authority is the control plane: a ledger that counts the calls and the reads
	// of its record.
	ctx := t.Context()
	reads := 0
	ledger := leadtargets.Ledger{Store: readCountingStore{Store: controlstore.NewFolder(t.TempDir()), gets: &reads}, Key: "scope.json"}
	if cutover, _, err := ledger.MarkImported(ctx, "h"); err != nil || !cutover {
		t.Fatalf("cutover: %v, %v", cutover, err)
	}
	for _, target := range []leadtargets.Target{{Kind: leadtargets.KindLane, Ref: lane}, {Kind: leadtargets.KindIssue, Ref: repo.issue(members).Ref}} {
		if _, made, err := ledger.Reserve(ctx, "h", target, string(store.NewUUID()), string(store.NewUUID())); err != nil || !made {
			t.Fatalf("reserve %s: %v, %v", target.Ref, made, err)
		}
	}
	calls := 0
	ask := askControl(func(ctx context.Context, method string, request any) (json.RawMessage, error) {
		if method != wire.CallMachineLeadTargets.Name {
			return nil, fmt.Errorf("unexpected %s", method)
		}
		calls++
		req := request.(leadtargets.Request)
		answer, err := ledger.Apply(ctx, "h", &req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(answer)
	})
	d.askControl.Store(&ask)
	d.joinedControl.Store(true)
	t.Cleanup(func() { d.joinedControl.Store(false); d.askControl.Store(nil) })

	read := func(r wire.WorkLaneBoardRequest) wire.WorkLaneBoard {
		t.Helper()
		calls, reads = 0, 0
		var board wire.WorkLaneBoard
		mustUnmarshal(t, c.call(t, 43, "work/lane-board", r), &board)
		if calls != 1 || reads != 1 || board.LeadsUnavailable != nil || len(board.Lanes) != 1 {
			t.Fatalf("one call and one read of the record for a board, got %d calls and %d reads: %+v", calls, reads, board.LeadsUnavailable)
		}
		return board
	}
	// Every member: more targets than one lookup-many takes.
	all := read(wire.WorkLaneBoardRequest{Project: "p1", Leads: new(true)}).Lanes[0]
	if len(all.Issues) != members || all.Lead == nil || all.Lead.Target.Ref != lane {
		t.Fatalf("the whole lane and its lead: %d members, %+v", len(all.Issues), all.Lead)
	}
	for i, issue := range all.Issues {
		if (issue.Ref == repo.issue(members).Ref) != (issue.Lead != nil) {
			t.Fatalf("member %d (%s) lead: %+v", i, issue.Ref, issue.Lead)
		}
	}
	// A page of 100: a lookup-many.
	page := read(wire.WorkLaneBoardRequest{Project: "p1", Page: new(int64(1)), PageSize: new(int64(100)), Leads: new(true)}).Lanes[0]
	if len(page.Issues) != 100 || page.Lead == nil {
		t.Fatalf("page 1 and the lane lead: %d members, %+v", len(page.Issues), page.Lead)
	}
}

// readCountingStore counts the reads of a record.
type readCountingStore struct {
	controlstore.Store
	gets *int
}

func (s readCountingStore) Get(ctx context.Context, key string) (*controlstore.Object, error) {
	*s.gets++
	return s.Store.Get(ctx, key)
}
