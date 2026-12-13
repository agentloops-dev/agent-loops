package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestLineagePollCopiesChangesAndDeletion(t *testing.T) {
	d, _, forge := syncDaemon(t)
	item := githubmcp.Item{Repo: "alexec/agents", Number: 4, State: "open",
		Title: strings.Repeat("é", 120), UpdatedAt: at(1), ParentRepo: "alexec/agents", ParentNumber: 8}
	forge.put(&item)
	forge.fakeForgeGitHub.mu.Lock()
	forge.bodies = map[int]string{4: "See [the fix](https://github.com/alexec/agents/pull/9) and agents:goal:alexec/agents#speed. Lane: github:lane:alexec/agents#planning."}
	forge.blockers = map[int][]githubmcp.Ref{4: {{Repo: "alexec/agents", Number: 10}}}
	forge.fakeForgeGitHub.mu.Unlock()

	now := dateOf(at(2)).Time()
	source := wire.ForgeSource{Source: "github:alexec/agents", Forge: "github", Kinds: []string{"issue"}}
	poll := func(high wire.Date) wire.Date {
		t.Helper()
		next, err := d.pollLineageChanges(t.Context(), source, high, now)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	logBytes := func() []byte {
		t.Helper()
		b, err := os.ReadFile(d.lineagePath())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	repo := forgeRepo{"github", "alexec/agents"}
	node := repo.issue(4)
	st := d.lineage()
	high := poll(*dateOf(at(0)))
	got, ok := st.Snapshot(node.Ref)
	if !ok || got.Title != strings.Repeat("é", 100) || got.State != "open" || high != *dateOf(at(1)) {
		t.Fatalf("first snapshot = %+v, high water = %v", got, high)
	}
	for _, ref := range []wire.LineageNode{repo.issue(8), repo.issue(10), repo.pr(9)} {
		if _, ok := st.Snapshot(ref.Ref); ok {
			t.Fatalf("edge target %s has a snapshot", ref.Ref)
		}
	}
	if got := st.ActiveFrom(node, lineage.RelReferences); len(got) != 3 {
		t.Fatalf("references = %+v", got)
	}
	lane := repo.node(lineage.KindLane, lineage.KindLane, "planning")
	if got := st.Links(lane).Links; len(got) != 1 || got[0].From != node || got[0].EndedAt != nil {
		t.Fatalf("incoming lane reference = %+v", got)
	}
	var lookedUp []int
	d.resolveMu.Lock()
	d.resolveLookup = func(_ context.Context, _ string, _ forgeRepo, _ string, n int) (wire.LineageResolved, error) {
		lookedUp = append(lookedUp, n)
		return wire.LineageResolved{Title: "Parent from the forge"}, nil
	}
	d.resolveMu.Unlock()
	walk := wire.LineageGraph{Nodes: []wire.LineageNode{node, repo.issue(8)}}
	if graph := d.resolvedGraph(walk); graph.Resolved[node.Ref].Title != got.Title || graph.Resolving == nil {
		t.Fatalf("first walk = %+v", graph)
	}
	d.resolveMu.Lock()
	idle := d.resolveIdle
	d.resolveMu.Unlock()
	if idle != nil {
		select {
		case <-idle:
		case <-afterLimit(t):
			t.Fatal("on-demand lookup did not finish")
		}
	}
	if graph := d.resolvedGraph(walk); len(lookedUp) != 1 || lookedUp[0] != 8 ||
		graph.Resolved[repo.issue(8).Ref].Title != "Parent from the forge" {
		t.Fatalf("walk after resolving = %+v, looked up %v", graph, lookedUp)
	}
	first := logBytes()
	_, readBefore := forge.fakeForgeGitHub.asked()
	poll(high)
	_, readAfter := forge.fakeForgeGitHub.asked()
	if !bytes.Equal(first, logBytes()) || readBefore != readAfter {
		t.Fatal("poll appended a duplicate or read its details again")
	}

	item.State, item.UpdatedAt, item.ParentNumber, item.ParentRepo = "closed", at(2), 0, ""
	forge.put(&item)
	high = poll(high)
	if got, _ := st.Snapshot(node.Ref); got.State != "closed" || len(st.ActiveFrom(node, lineage.RelPartOf)) != 0 {
		t.Fatalf("updated snapshot = %+v, parent = %+v", got, st.ActiveFrom(node, lineage.RelPartOf))
	}
	checkLineageInventory(t, d, source, node, now.Add(time.Minute))
	forge.mu.Lock()
	forge.store = nil
	forge.mu.Unlock()
	deleted := logBytes()
	poll(high)
	if !bytes.HasPrefix(deleted, first) || !bytes.Equal(deleted, logBytes()) {
		t.Fatal("the poll rewrote the log or restored a deleted version")
	}

	reopened := lineage.Open(d.lineagePath(), func() time.Time { return now })
	t.Cleanup(func() { _ = reopened.Close() })
	if got, _ := reopened.Snapshot(node.Ref); got.State != lineage.SnapshotDeleted ||
		len(reopened.ActiveFrom(node, lineage.RelBlockedBy)) > 0 || len(reopened.ActiveFrom(node, lineage.RelReferences)) > 0 {
		t.Fatalf("reopened deleted node = %+v, links = %+v", got, reopened.Links(node))
	}
}

func checkLineageInventory(t *testing.T, d *Daemon, source wire.ForgeSource, node wire.LineageNode, now time.Time) {
	t.Helper()
	previous := d.newForgeGitHub
	defer func() { d.newForgeGitHub = previous }()
	st := d.lineage()
	for _, complete := range []bool{false, true} {
		srv := lineageInventoryServer(t, complete)
		d.newForgeGitHub = func(string) forgeGitHub { return githubmcp.NewRealGitHub(srv.URL, func() string { return "t" }, nil) }
		err := d.pollLineageIDs(t.Context(), source, st.Snapshots(), now)
		srv.Close()
		if complete && err != nil {
			t.Fatal(err)
		}
		if !complete {
			if got, _ := st.Snapshot(node.Ref); err == nil || got.State != "closed" {
				t.Fatalf("incomplete inventory: %v, snapshot = %+v", err, got)
			}
		}
	}
}

func lineageInventoryServer(t *testing.T, complete bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string
			Variables struct{ After *string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !strings.Contains(req.Query, "nodes { number }") {
			t.Errorf("inventory query: %+v, %v", req, err)
		}
		switch {
		case req.Variables.After == nil:
			_, _ = io.WriteString(w, `{"data":{"repository":{"items":{"nodes":[{"number":5}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}}}`)
		case complete:
			_, _ = io.WriteString(w, `{"data":{"repository":{"items":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`)
		default:
			_, _ = io.WriteString(w, `{"data":{"repository":{"items":{"nodes":[null],"pageInfo":{"hasNextPage":false}}}}}`)
		}
	}))
}
