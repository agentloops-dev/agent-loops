package agentsd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
)

func TestOrphanIssueSweepReadsEveryPage(t *testing.T) {
	d, _, _ := planningIssueDaemon(t)
	repo := forgeRepo{"github", "alexec/agents"}
	putPlanningDoc(d.lineage(), lineage.Snapshot{
		Ref: "github:lane:alexec/agents#second", Type: lineage.KindLane, State: lineage.SnapshotOpen,
		Forge: "github", Query: "repo:alexec/agents is:issue is:open label:bug", Order: "updated-asc",
	}, time.Now())

	const total = 1503
	type row struct {
		Number int                 `json:"number"`
		State  string              `json:"state"`
		Title  string              `json:"title"`
		Body   string              `json:"body"`
		Labels []map[string]string `json:"labels"`
		PR     *struct{}           `json:"pull_request,omitempty"`
	}
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		page, pageErr := strconv.Atoi(q.Get("page"))
		size, sizeErr := strconv.Atoi(q.Get("per_page"))
		if r.URL.Path != "/repos/alexec/agents/issues" || q.Get("state") != "all" ||
			q.Get("sort") != "created" || q.Get("direction") != "asc" ||
			pageErr != nil || page <= 0 || sizeErr != nil || size <= 0 || size > 100 {
			t.Errorf("unexpected request %s", r.URL)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		pages++
		rows := []row{}
		for n := (page-1)*size + 1; n <= min(page*size, total); n++ {
			item := row{Number: n, State: "open", Title: "Fix the work queue",
				Body:   "## What\n\nKeep ready issues in order when a blocker closes.\n",
				Labels: []map[string]string{{"name": "Feature:Work"}, {"name": "bug"}}}
			switch n {
			case 1, 1001:
				item.Labels = nil
			case 1002:
				item.Labels, item.PR = nil, &struct{}{}
			case 1003:
				item.Labels, item.Body = nil, planningIssueStamp
			case 1004:
				item.Labels, item.Body = nil, "Lane: github:lane:alexec/agents#removed"
			case total:
				item.State = "closed"
			}
			rows = append(rows, item)
		}
		if err := json.NewEncoder(w).Encode(rows); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	gh := githubmcp.NewRealGitHub(server.URL, func() string { return "test-token" }, nil)
	var got []int
	start := time.Now()
	must(t, d.sweepRepoOrphans(t.Context(), gh, repo, func(number int) { got = append(got, number) }))
	t.Logf("Scanned %d repository rows in %d pages in %s", total, pages, time.Since(start).Round(time.Millisecond))
	if want := []int{1, 1001, 1004, total}; !slices.Equal(got, want) {
		t.Fatalf("orphan issues = %v, want %v", got, want)
	}
}
