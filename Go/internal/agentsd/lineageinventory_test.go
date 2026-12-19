package agentsd

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// inventoryCall marks a context as the test's own inventory call (#7898). The daemon's
// background loops (the lineage forge poll after lineagePollFirst of real time, review polls,
// request sweeps) reach the fixture too, outside the test's clock and goroutine; only the
// test's calls are counted and failed, so the counts are the test's and nothing races.
type inventoryCall struct{}

func inventoryCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, inventoryCall{}, true)
}

type inventoryFixture struct {
	*syncGitHub
	calls []time.Time
	fail  error
}

func (f *inventoryFixture) request(ctx context.Context) error {
	f.calls = append(f.calls, time.Now())
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if len(f.calls)%20 == 0 {
		return f.fail
	}
	return nil
}

func (f *inventoryFixture) Search(ctx context.Context, repos []string, filter githubmcp.SearchFilter, cursor string, limit int) (githubmcp.SearchPage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	// The daemon's background polls run outside the test clock: keep them out of the
	// inventory request counts and injected failures (#7898).
	if ctx.Value(inventoryCall{}) == nil {
		return githubmcp.SearchPage{}, nil
	}
	if err := f.request(ctx); err != nil {
		return githubmcp.SearchPage{}, err
	}
	return f.syncGitHub.Search(ctx, repos, filter, cursor, limit)
}

func TestGitHubLineageInventoryRequestRate(t *testing.T) {
	d, _, g := syncDaemon(t)
	fixture := &inventoryFixture{syncGitHub: g, fail: errors.New("page failed")}
	d.newForgeGitHub = func(string) forgeGitHub { return fixture }
	repo := forgeRepo{"github", "alexec/agents"}
	source := wire.ForgeSource{Source: "github:alexec/agents", Forge: "github", Kinds: []string{lineage.KindIssue}}
	for n := 1; n <= 3000; n++ {
		g.store = append(g.store, githubmcp.Item{Repo: repo.path, Number: n, State: "open",
			UpdatedAt: time.Unix(int64(n), 0).UTC().Format(time.RFC3339)})
	}
	for _, n := range []int{3000, 3001} {
		if err := d.lineage().PutSnapshot(lineage.Snapshot{Ref: repo.issue(n).Ref, Type: lineage.KindIssue,
			Title: "Issue", State: lineage.SnapshotOpen, UpdatedAt: wire.DateOf(time.Now())}); err != nil {
			t.Fatal(err)
		}
	}
	st := d.lineage()
	synctest.Test(t, func(t *testing.T) {
		const window = 10 * time.Minute
		start := time.Now()
		for time.Since(start) < window {
			tick := time.Now()
			ctx, cancel := context.WithTimeout(inventoryCtx(t.Context()), 2*time.Minute)
			err := d.pollLineageIDs(ctx, source, st.Snapshots(), tick)
			cancel()
			if err == nil {
				t.Fatal("baseline inventory should fail")
			}
			time.Sleep(time.Until(tick.Add(2 * time.Minute))) //nolint:forbidigo // Advance synctest time to the old poll's next tick.
		}
		before := len(fixture.calls)
		beforePeak := inventoryPeakMinute(fixture.calls)
		fixture.calls = nil

		schedule := map[string]lineageInventorySchedule{}
		var inventory githubLineageInventory
		start = time.Now()
		for time.Since(start) < window {
			d.scanDueGitHubInventories(inventoryCtx(t.Context()), schedule, &inventory)
			time.Sleep(time.Minute) //nolint:forbidigo // Advance synctest time to the inventory loop's next tick.
		}
		after := len(fixture.calls)
		afterPeak := inventoryPeakMinute(fixture.calls)
		t.Logf("3,000 issues, one repository with candidates, 1s per page, failure on page 20, 10m window: before %d requests (peak %d/min), after %d (peak %d/min)", before, beforePeak, after, afterPeak)
		if before != 100 || beforePeak != 20 || after != 20 || afterPeak != 10 {
			t.Fatal("unexpected request counts")
		}
		if got, _ := st.Snapshot(repo.issue(3001).Ref); got.State != lineage.SnapshotOpen {
			t.Fatal("partial inventory marked an issue deleted")
		}
		due := schedule[repo.path].due
		want := fixture.calls[after-1].Add(time.Second + lineageInventoryRetry)
		if !due.Equal(want) {
			t.Fatalf("first retry at %v, want %v", due, want)
		}
		time.Sleep(time.Until(due)) //nolint:forbidigo // Advance synctest time to the scheduled retry.
		fixture.fail = nil
		d.scanDueGitHubInventories(inventoryCtx(t.Context()), schedule, &inventory)
		if len(fixture.calls) < after+30 || !fixture.calls[after].Equal(due) {
			t.Fatal("retry did not scan the full inventory at the scheduled time")
		}
		if got, _ := st.Snapshot(repo.issue(3000).Ref); got.State != lineage.SnapshotOpen {
			t.Fatal("inventory deleted an issue found on the last page")
		}
		if got, _ := st.Snapshot(repo.issue(3001).Ref); got.State != lineage.SnapshotDeleted {
			t.Fatal("complete inventory did not mark the missing issue deleted")
		}
		if want := time.Now().Add(lineageInventoryEvery); !schedule[repo.path].due.Equal(want) {
			t.Fatalf("next scan should be due at %v", want)
		}
	})
}

func inventoryPeakMinute(calls []time.Time) int {
	peak := 0
	for start, at := range calls {
		end := start
		for end < len(calls) && calls[end].Sub(at) < time.Minute {
			end++
		}
		peak = max(peak, end-start)
	}
	return peak
}

func TestGitHubLineageInventoryHonorsReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := &inventoryFixture{syncGitHub: &syncGitHub{store: make([]githubmcp.Item, 3000)},
			fail: &githubmcp.GitHubError{Kind: githubmcp.RateLimited, RetryAfterMs: 20 * 60_000}}
		var inventory githubLineageInventory
		for page := range 21 {
			if err := inventory.wait(t.Context()); err != nil {
				t.Fatal(err)
			}
			err := fixture.request(t.Context())
			inventory.pageFinished(err)
			if (err != nil) != (page == 19) {
				t.Fatalf("page %d: %v", page+1, err)
			}
		}
		for n, at := range fixture.calls[:20] {
			if n > 0 && at.Sub(fixture.calls[n-1]) != 6*time.Second {
				t.Fatalf("page %d was not spaced by 5s after the last response", n+1)
			}
		}
		if got := fixture.calls[20].Sub(fixture.calls[19]); got != 20*time.Minute+time.Second {
			t.Fatalf("next request after rate limit: %s", got)
		}
	})
}
