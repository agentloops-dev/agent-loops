package agentsd

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestWorkGoalStripUsesCurrentGraphAndResolvesMissingIssue(t *testing.T) {
	d, c, _, _ := forgeDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	var folder string
	for _, f := range d.folderPaths() {
		if d.folderRepo(f) == repo {
			folder = f
			break
		}
	}
	if folder == "" {
		t.Fatal("fixture folder missing")
	}
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o700))
	must(t, os.WriteFile(filepath.Join(folder, folderConfig), []byte(`{"project":"p1"}`), 0o600))
	// A project that has not moved its records to docs/goals (#8021) still has a strip.
	goalsDir := filepath.Join(folder, "planning", "goals", "delivery")
	must(t, os.MkdirAll(goalsDir, 0o700))
	must(t, os.WriteFile(filepath.Join(goalsDir, "ship.md"), []byte(planningGoalFixture), 0o600))
	now := time.Now()
	d.pollPlanningDocs(t.Context(), now)

	goal := repo.node(lineage.KindGoal, lineage.KindGoal, "ship")
	open, closed, missing, removed, blocker := repo.issue(10), repo.issue(11), repo.issue(12), repo.issue(13), repo.issue(14)
	st := d.lineage()
	for node, state := range map[wire.LineageNode]string{open: lineage.SnapshotOpen, closed: lineage.SnapshotClosed, blocker: lineage.SnapshotOpen} {
		must(t, st.PutSnapshot(lineage.Snapshot{Ref: node.Ref, Type: node.Kind, State: state, UpdatedAt: wire.DateOf(now)}))
	}
	for _, issue := range []wire.LineageNode{open, closed, missing, removed} {
		_, err := st.Link(wire.LineageLinkRequest{From: issue, To: goal, Rel: lineage.RelReferences, Source: lineage.SourceForge}, now)
		must(t, err)
	}
	_, err := st.End(wire.LineageEndRequest{From: removed, To: goal, Rel: lineage.RelReferences}, now.Add(time.Second))
	must(t, err)
	_, err = st.Link(wire.LineageLinkRequest{From: open, To: blocker, Rel: lineage.RelBlockedBy, Source: lineage.SourceForge}, now)
	must(t, err)

	allowLookup := make(chan struct{})
	started := make(chan int, 8)
	d.resolveMu.Lock()
	d.resolveLookup = func(ctx context.Context, _ string, _ forgeRepo, _ string, number int) (wire.LineageResolved, error) {
		started <- number
		select {
		case <-allowLookup:
			return wire.LineageResolved{State: new(lineage.SnapshotClosed)}, nil
		case <-ctx.Done():
			return wire.LineageResolved{}, ctx.Err()
		}
	}
	d.resolveMu.Unlock()
	lookupReleased := false
	defer func() {
		if !lookupReleased {
			close(allowLookup)
		}
	}()
	read := func(project string) wire.WorkGoalStrip {
		t.Helper()
		var got wire.WorkGoalStrip
		mustUnmarshal(t, c.call(t, 40, "work/goal-strip", wire.WorkGoalStripRequest{Project: project}), &got)
		return got
	}
	if other := read("other"); len(other.Goals) != 0 || other.Resolving {
		t.Fatalf("wrong project: %+v", other)
	}
	want := wire.WorkGoalSummary{Ref: goal.Ref, Title: "Ship work", Done: 1, Total: 3, Open: 1, Blocked: 1,
		Unresolved: 1, IssueRefs: []string{open.Ref, closed.Ref, missing.Ref}, Status: wire.WorkGoalStatusBlocked,
		Description: new("People can deliver work."), Document: new("## Success criteria\n\n- Someone can trace a release to its issue."),
		// Docs' name for the document, so a relative link in it opens the document it names (#8175).
		DocRef: new("github:doc:alexec/agents#planning/goals/delivery/ship.md"),
		Issues: []wire.WorkLaneIssue{{Ref: open.Ref, Blockers: []wire.WorkLaneBlocker{}, Blocked: new(true)}}}
	got := read("p1")
	if !got.Resolving || len(got.Goals) != 1 || !reflect.DeepEqual(got.Goals[0], want) {
		t.Fatalf("strip before forge responds = %+v, want %+v with resolving", got, want)
	}
	select {
	case number := <-started:
		if number != 12 {
			t.Fatalf("resolved issue %d, want only 12", number)
		}
	case <-afterLimit(t):
		t.Fatal("did not ask the forge for the missing issue")
	}
	close(allowLookup)
	lookupReleased = true
	d.resolveSettle(5 * time.Second)
	want.Done, want.Unresolved, want.ReadyCount = 2, 0, new(int64(0))
	got = read("p1")
	if got.Resolving || len(got.Goals) != 1 || !reflect.DeepEqual(got.Goals[0], want) || len(started) != 0 {
		t.Fatalf("strip after forge responds = %+v, want %+v with no more lookups", got, want)
	}

	must(t, st.PutSnapshot(lineage.Snapshot{Ref: blocker.Ref, Type: blocker.Kind, State: lineage.SnapshotClosed, UpdatedAt: wire.DateOf(now.Add(time.Second))}))
	want.Blocked, want.Status = 0, wire.WorkGoalStatusInProgress
	want.ReadyCount = new(int64(1))
	want.Issues[0].Blocked = nil // Its blocker closed (#8027).
	if got = read("p1"); len(got.Goals) != 1 || !reflect.DeepEqual(got.Goals[0], want) {
		t.Fatalf("strip after closing the blocker = %+v, want %+v", got, want)
	}
}

func TestWorkGoalIssuesFollowTheWorkOrder(t *testing.T) {
	st := lineage.Open(filepath.Join(t.TempDir(), "lineage"), time.Now)
	repo := forgeRepo{"github", "alexec/agents"}
	created := wire.DateOf(time.Now())
	put := func(n int, priority, size string) wire.LineageNode {
		issue := repo.issue(n)
		must(t, st.PutSnapshot(lineage.Snapshot{Ref: issue.Ref, Type: issue.Kind, State: lineage.SnapshotOpen, Title: "Issue",
			UpdatedAt: created, CreatedAt: &created, Priority: priority, Size: size}))
		return issue
	}
	low, high, small, plain := put(1, "low", ""), put(2, "high", ""), put(3, "", "S"), put(4, "", "")
	closed := repo.issue(5)
	open := lineage.SnapshotOpen
	resolved := map[string]wire.LineageResolved{}
	for _, n := range []wire.LineageNode{low, high, small, plain} {
		resolved[n.Ref] = wire.LineageResolved{Title: "Issue", State: &open}
	}
	resolved[closed.Ref] = wire.LineageResolved{State: new(lineage.SnapshotClosed)}
	// Plain waits for High, which is open; Small waits only for a closed issue (#8027).
	blockers := map[wire.LineageNode][]wire.LineageNode{plain: {high}, small: {closed}}
	rows := goalIssues(st, []wire.LineageNode{low, plain, closed, small, high, low}, blockers, resolved)
	got := make([]string, 0, len(rows))
	for _, issue := range rows {
		got = append(got, issue.Ref)
	}
	want := []string{high.Ref, small.Ref, plain.Ref, low.Ref}
	if !slices.Equal(got, want) {
		t.Fatalf("goal issues %v, want %v", got, want)
	}
	// Each row says its priority and whether it is blocked (#8027).
	if deref(rows[0].Priority) != "high" || rows[1].Priority != nil || deref(rows[3].Priority) != "low" {
		t.Fatalf("priorities %+v", rows)
	}
	if rows[2].Blocked == nil || !*rows[2].Blocked || rows[1].Blocked != nil || rows[0].OnHold != nil {
		t.Fatalf("blocked and on hold %+v", rows)
	}
}

// An issue's row names the sessions that are not archived and are labelled with it (#8027).
func TestPlanningRowsNameTheirOpenSessions(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	working := seeded(t, d, folder, func(a *wire.Agent) {
		a.Title = new("Fix the crash")
		a.State = wire.AgentStateRunning
		a.Labels = []wire.SessionLabel{{Value: "#12", Owner: wire.SessionLabelOwnerAgent}}
	})
	seeded(t, d, folder, func(a *wire.Agent) {
		a.Title = new("Old try")
		a.State = wire.AgentStateArchived
		a.ArchivedReason = new(wire.AgentArchivedReasonByUser)
		a.Labels = []wire.SessionLabel{{Value: "#12", Owner: wire.SessionLabelOwnerAgent}}
	})

	rows := withSessions([]wire.WorkLaneIssue{
		{Ref: "github:issue:alexec/agents#12", Title: "Crash"},
		{Ref: "github:issue:alexec/agents#13", Title: "Other"},
	}, d.issueSessions())
	want := []wire.WorkLaneSession{{ID: string(working.ID), Title: "Fix the crash", State: wire.AgentStateRunning}}
	if !reflect.DeepEqual(rows[0].Sessions, want) || rows[1].Sessions != nil {
		t.Fatalf("sessions %+v, %+v; want %+v and none", rows[0].Sessions, rows[1].Sessions, want)
	}
}
