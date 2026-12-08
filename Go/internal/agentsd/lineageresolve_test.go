package agentsd

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeResolves is the forge's issues and pull requests, by ref, and how often each was asked.
type fakeResolves struct {
	mu    sync.Mutex
	of    map[string]wire.LineageResolved
	asked map[string]int
}

func (f *fakeResolves) lookup(_ context.Context, _ string, repo forgeRepo, kind string, n int) (wire.LineageResolved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ref := repo.issue(n).Ref
	if kind == "pr" {
		ref = repo.pr(n).Ref
	}
	f.asked[ref]++
	r, ok := f.of[ref]
	if !ok {
		return wire.LineageResolved{}, errNoForgeInTests
	}
	return r, nil
}

func (f *fakeResolves) times(ref string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[ref]
}

// #3089: lineage/walk resolves a GitHub issue's and pull request's title, state and labels
// from the forge, cached so a second walk within resolveRecheck does not ask again.
func TestLineageWalkResolvesForgeNodes(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	issue := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#12"}
	pr := wire.LineageNode{Kind: "pr", Ref: "github:pr:alexec/agents#13"}
	fake := &fakeResolves{asked: map[string]int{}, of: map[string]wire.LineageResolved{
		issue.Ref: {Title: "Resolve a node's title", Labels: []string{"area:lineage"}},
		pr.Ref:    {Title: "Resolve it", Labels: []string{}},
	}}
	d.resolveLookup = fake.lookup

	a := seeded(t, d, folder, func(a *wire.Agent) {
		a.Labels = []wire.SessionLabel{{Value: "#12", Owner: wire.SessionLabelOwnerPerson}}
	})
	s := sessionNode(a.ID)
	c.call(t, 1, "lineage/link", wire.LineageLinkRequest{From: s, To: issue, Rel: "works-on", Source: "start"})
	c.call(t, 2, "lineage/link", wire.LineageLinkRequest{From: s, To: pr, Rel: "opens", Source: "agent"})

	// The first walk answers at once and resolves in the background (#3102).
	var g wire.LineageGraph
	mustUnmarshal(t, c.call(t, 3, "lineage/walk", wire.LineageNodeRequest{Node: issue}), &g)
	if g.Resolving == nil || !*g.Resolving {
		t.Fatalf("first walk: want resolving, got %+v", g)
	}
	d.resolveSettle(5 * time.Second)
	g = wire.LineageGraph{}
	mustUnmarshal(t, c.call(t, 30, "lineage/walk", wire.LineageNodeRequest{Node: issue}), &g)
	if g.Resolving != nil {
		t.Fatalf("settled walk: want nothing resolving, got %+v", g)
	}
	if r, ok := g.Resolved[issue.Ref]; !ok || r.Title != "Resolve a node's title" || len(r.Labels) != 1 || r.Labels[0] != "area:lineage" {
		t.Fatalf("issue resolved: %+v", g.Resolved[issue.Ref])
	}
	if r, ok := g.Resolved[pr.Ref]; !ok || r.Title != "Resolve it" {
		t.Fatalf("pr resolved: %+v", g.Resolved[pr.Ref])
	}
	if r := g.Resolved[s.Ref]; r.Title != "" {
		t.Fatalf("a session node was resolved: %+v", r)
	}

	// Asked once; a second walk within resolveRecheck uses the cache.
	mustUnmarshal(t, c.call(t, 4, "lineage/walk", wire.LineageNodeRequest{Node: issue}), &g)
	d.resolveSettle(5 * time.Second)
	if n := fake.times(issue.Ref); n != 1 {
		t.Fatalf("%s was asked %d times, want 1", issue.Ref, n)
	}
}

// A node with no folder signed in to its repo is not resolved: nothing is asked, and the
// walk still answers.
func TestLineageWalkSkipsResolvingWithNoFolder(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	issue := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#12"}
	c.call(t, 1, "lineage/link", wire.LineageLinkRequest{
		From: wire.LineageNode{Kind: "session", Ref: "agents:session:#00000000-0000-0000-0000-000000000001"},
		To:   issue, Rel: "works-on", Source: "start",
	})
	var g wire.LineageGraph
	mustUnmarshal(t, c.call(t, 2, "lineage/walk", wire.LineageNodeRequest{Node: issue}), &g)
	d.resolveSettle(5 * time.Second)
	g = wire.LineageGraph{}
	mustUnmarshal(t, c.call(t, 3, "lineage/walk", wire.LineageNodeRequest{Node: issue}), &g)
	if len(g.Resolved) != 0 || g.Resolving != nil {
		t.Fatalf("resolved with no folder signed in: %+v", g.Resolved)
	}
}

// #3102: a walk never waits on the forge. Its slow lookups run in the background, at most
// resolveWorkers at once, at most resolvePerWalk sent by one walk, and each node once however
// many walks want it.
func TestLineageWalkResolvesOffTheRequestPath(t *testing.T) {
	flaky.UnderLoad(t, "#8877")
	t.Parallel()

	d, _ := start(t, t.TempDir())
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	seeded(t, d, folder, nil)
	var mu sync.Mutex
	asked := map[int]int{}
	running, most := 0, 0
	started := make(chan struct{})
	markStarted := sync.OnceFunc(func() { close(started) })
	release := make(chan struct{})
	releaseLookups := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseLookups) // Release the lookups before start's shutdown cleanup.
	d.resolveLookup = func(_ context.Context, _ string, _ forgeRepo, _ string, n int) (wire.LineageResolved, error) {
		mu.Lock()
		asked[n]++
		running++
		most = max(most, running)
		mu.Unlock()
		markStarted()
		<-release
		mu.Lock()
		running--
		mu.Unlock()
		return wire.LineageResolved{Title: fmt.Sprintf("Issue %d", n)}, nil
	}
	var g wire.LineageGraph
	for i := 1; i <= resolvePerWalk+10; i++ {
		g.Nodes = append(g.Nodes, wire.LineageNode{Kind: "issue", Ref: fmt.Sprintf("github:issue:alexec/agents#%d", i)})
	}

	// Both walks must return before the test lets any lookup finish.
	first := d.resolvedGraph(g)
	d.resolveMu.Lock()
	sent := len(d.resolveAsking)
	idle := d.resolveIdle
	d.resolveMu.Unlock()
	if sent != resolvePerWalk {
		t.Fatalf("one walk sent %d nodes, want %d", sent, resolvePerWalk)
	}
	// Start the second walk with a lookup in progress. It sends only the ten the first left.
	<-started
	second := d.resolvedGraph(g)
	for _, w := range []wire.LineageGraph{first, second} {
		if w.Resolving == nil || !*w.Resolving || len(w.Resolved) != 0 {
			t.Fatalf("cold walk: want resolving and nothing resolved, got %+v", w)
		}
	}
	releaseLookups()
	<-idle
	mu.Lock()
	if most > resolveWorkers {
		t.Errorf("%d lookups at once, want at most %d", most, resolveWorkers)
	}
	if len(asked) != len(g.Nodes) {
		t.Errorf("%d nodes asked, want %d", len(asked), len(g.Nodes))
	}
	for n, times := range asked {
		if times != 1 {
			t.Errorf("node %d asked %d times", n, times)
		}
	}
	mu.Unlock()
	if last := d.resolvedGraph(g); len(last.Resolved) != len(g.Nodes) || last.Resolving != nil {
		t.Fatalf("warm walk: %d resolved, resolving %v", len(last.Resolved), last.Resolving)
	}
}

func TestNodeOfRepo(t *testing.T) {
	t.Parallel()

	for ref, kind := range map[string]string{
		"github:issue:alexec/agents#12": "issue",
		"github:issue:alexec/agents#13": "pr",
		"gitlab:issue:group/project#4":  "issue",
		"gitlab:mr:group/project#5":     "pr",
	} {
		repo, n, ok := nodeOfRepo(wire.LineageNode{Kind: kind, Ref: ref})
		if !ok || n <= 0 || repo.forge == "" {
			t.Errorf("%s: got %+v, %d, %v", ref, repo, n, ok)
		}
	}
	for ref, kind := range map[string]string{
		"agents:session:#00000000-0000-0000-0000-000000000001": "session",
		"linear:issue:eng#ENG-4":                               "issue",
		"github:issue:alexec/agents#0":                         "issue",
		"github:no-number":                                     "issue",
		"github:milestone:alexec/agents#3":                     "milestone",
	} {
		if _, _, ok := nodeOfRepo(wire.LineageNode{Kind: kind, Ref: ref}); ok {
			t.Errorf("%s: want not resolvable", ref)
		}
	}
}

func TestResolvedOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		kind, body, title, state string
		labels                   []string
	}{
		{"issue", `{"title":"Fix it","state":"open","labels":[{"name":"bug"},{"name":"area:lineage"}]}`,
			"Fix it", "open", []string{"bug", "area:lineage"}},
		{"pr", `{"title":"Fix it","state":"closed","merged_at":"2026-10-30T00:00:00Z"}`, "Fix it", "merged", nil},
		{"pr", `{"title":"Fix it","state":"closed"}`, "Fix it", "closed", nil},
		{"issue", `{"title":"Fix it","state":"opened","labels":["bug","area:lineage"]}`,
			"Fix it", "open", []string{"bug", "area:lineage"}},
	}
	for _, c := range cases {
		got, err := resolvedOf(c.kind, []byte(c.body))
		if err != nil {
			t.Errorf("%s: %v", c.body, err)
			continue
		}
		state := ""
		if got.State != nil {
			state = *got.State
		}
		if got.Title != c.title || state != c.state || !sameStrings(got.Labels, c.labels) {
			t.Errorf("%s: got %+v", c.body, got)
		}
	}
	// #4552: when it was made, a bug's filing.
	filed, err := resolvedOf("issue", []byte(`{"title":"Crash","state":"open","created_at":"2026-11-02T10:00:00Z"}`))
	if want := wire.DateOf(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)); err != nil || filed.CreatedAt == nil || *filed.CreatedAt != want {
		t.Errorf("created_at: got %+v, %v", filed, err)
	}
	if _, err := resolvedOf("issue", []byte(`{"state":"open"}`)); err == nil {
		t.Error("no title: want an error")
	}
	if _, err := resolvedOf("issue", []byte("not json")); err == nil {
		t.Error("not json: want an error")
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// #5806: a failed ask does not replace an answer that came while it was asked (a list read
// the node then), and replaces one from before it was asked.
func TestAFailedAskKeepsANewerAnswer(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	seeded(t, d, folder, nil)
	issue := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#12"}
	put := func(at time.Time) {
		d.resolveMu.Lock()
		d.resolveCache = map[wire.LineageNode]resolvedEntry{issue: {
			resolved: wire.LineageResolved{Title: "Fix it"}, ok: true, at: at}}
		d.resolveMu.Unlock()
	}
	d.resolveLookup = func(context.Context, string, forgeRepo, string, int) (wire.LineageResolved, error) {
		put(time.Now())
		return wire.LineageResolved{}, errNoForgeInTests
	}
	d.resolveNode(context.Background(), issue)
	d.resolveMu.Lock()
	e := d.resolveCache[issue]
	d.resolveMu.Unlock()
	if !e.ok || e.resolved.Title != "Fix it" {
		t.Fatalf("the newer answer went: %+v", e)
	}

	put(time.Now().Add(-time.Hour))
	d.resolveLookup = func(context.Context, string, forgeRepo, string, int) (wire.LineageResolved, error) {
		return wire.LineageResolved{}, errNoForgeInTests
	}
	d.resolveNode(context.Background(), issue)
	d.resolveMu.Lock()
	e = d.resolveCache[issue]
	d.resolveMu.Unlock()
	if e.ok {
		t.Fatalf("an answer from before the ask stayed: %+v", e)
	}
}

// The forge's lookups are paced (#8027): past the limiter's burst, each starts one interval
// after the one before, however many a page sends at once.
func TestResolveLookupsArePaced(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	seeded(t, d, folder, nil) // A session there makes the folder one the lookups ask in.
	var mu sync.Mutex
	var at []time.Time
	const every = 100 * time.Millisecond
	// The limiter first and the lookup second, under the lock the resolver reads them with: a lookup between the two
	// would run unpaced (#8175's CI saw 4 lookups in 165 ms).
	d.resolveMu.Lock()
	d.resolvePace = rate.NewLimiter(rate.Every(every), 1)
	d.resolveLookup = func(_ context.Context, _ string, _ forgeRepo, _ string, n int) (wire.LineageResolved, error) {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()
		return wire.LineageResolved{Title: fmt.Sprint("Issue ", n)}, nil
	}
	d.resolveMu.Unlock()

	g := wire.LineageGraph{}
	for n := 1; n <= 4; n++ {
		g.Nodes = append(g.Nodes, wire.LineageNode{Kind: "issue", Ref: fmt.Sprintf("github:issue:alexec/agents#%d", n)})
	}
	asked := time.Now()
	d.resolvedGraph(g)
	d.resolveSettle(5 * time.Second)

	mu.Lock()
	defer mu.Unlock()
	if len(at) != 4 {
		t.Fatalf("asked %d nodes, want 4", len(at))
	}
	slices.SortFunc(at, func(a, b time.Time) int { return a.Compare(b) })
	// The first is the burst; three more wait an interval each, so the last starts at least three intervals after
	// the asks. Measured from the asks, not from the first lookup, which a busy runner can start late (#8175's CI).
	if last := at[3].Sub(asked); last < 3*every-every/10 {
		t.Fatalf("the 4th lookup started %v after the asks, want at least %v", last, 3*every)
	}
}
