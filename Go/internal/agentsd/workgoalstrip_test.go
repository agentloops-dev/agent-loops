package agentsd

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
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
		Unresolved: 1, IssueRefs: []string{open.Ref, closed.Ref, missing.Ref}, Status: wire.WorkGoalStatusBlocked}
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
	want.Done, want.Unresolved = 2, 0
	got = read("p1")
	if got.Resolving || len(got.Goals) != 1 || !reflect.DeepEqual(got.Goals[0], want) || len(started) != 0 {
		t.Fatalf("strip after forge responds = %+v, want %+v with no more lookups", got, want)
	}

	must(t, st.PutSnapshot(lineage.Snapshot{Ref: blocker.Ref, Type: blocker.Kind, State: lineage.SnapshotClosed, UpdatedAt: wire.DateOf(now.Add(time.Second))}))
	want.Blocked, want.Status = 0, wire.WorkGoalStatusInProgress
	if got = read("p1"); len(got.Goals) != 1 || !reflect.DeepEqual(got.Goals[0], want) {
		t.Fatalf("strip after closing the blocker = %+v, want %+v", got, want)
	}
}
