package githubmcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const planAnswer = `{"data":{"repository":{"issue":{"number":3265,"title":"Epic","url":"u","issueState":"OPEN","updatedAt":"2026-11-02T10:00:00Z",
 "author":{"login":"alexec","__typename":"User"},"repository":{"nameWithOwner":"alexec/Agents"},"labels":{"nodes":[{"name":"epic","color":"5319e7"}]},
 "assignees":{"nodes":[]},"milestone":{"title":"0.16"},"commentCount":{"totalCount":0},"parent":null,"subIssuesSummary":{"total":2,"completed":1},
 "subIssues":{"nodes":[
  {"number":3267,"title":"Wire","url":"u1","issueState":"CLOSED","updatedAt":"2026-11-02T09:00:00Z","author":null,"repository":{"nameWithOwner":"alexec/Agents"},
   "labels":{"nodes":[{"name":"task"}]},"assignees":{"nodes":[]},"milestone":null,"commentCount":{"totalCount":1},
   "parent":{"number":3265,"repository":{"nameWithOwner":"alexec/Agents"}},"subIssuesSummary":{"total":0,"completed":0},"blockedBy":{"nodes":[]}},
  {"number":3268,"title":"Plan section","url":"u2","issueState":"OPEN","updatedAt":"2026-11-02T08:00:00Z","author":null,"repository":{"nameWithOwner":"alexec/Agents"},
   "labels":{"nodes":[]},"assignees":{"nodes":[]},"milestone":null,"commentCount":{"totalCount":0},
   "parent":{"number":3265,"repository":{"nameWithOwner":"alexec/Agents"}},"subIssuesSummary":{"total":0,"completed":0},
   "blockedBy":{"nodes":[{"number":3267,"state":"CLOSED","repository":{"nameWithOwner":"alexec/Agents"}},{"number":9,"state":"OPEN","repository":{"nameWithOwner":"alexec/web"}},{}]}},
  {}]}}}}}`

// #3267: one query reads an epic, its sub-issues in GitHub's order, each with its parent and
// blockers; an empty node is left out; a missing issue is NotFound.
func TestPlanReadsSubIssuesAndBlockers(t *testing.T) {
	var query string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		body, _ := io.ReadAll(r.Body)
		unmarshal(t, body, &req)
		query = req.Query
		if req.Variables["number"] == float64(404) {
			reply(t, w, `{"data":{"repository":{"issue":null}}}`)
			return
		}
		reply(t, w, planAnswer)
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	p, err := g.Plan(context.Background(), "alexec/Agents", 3265)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"subIssues(first: 100)", "blockedBy(first: 50)", "subIssuesSummary { total completed }", "parent { number"} {
		if !strings.Contains(query, want) {
			t.Fatalf("query has no %s: %s", want, query)
		}
	}
	if p.Epic.Number != 3265 || p.Epic.SubTotal != 2 || p.Epic.SubDone != 1 || p.Epic.ParentRepo != "" || len(p.Children) != 2 {
		t.Fatalf("plan: %+v", p)
	}
	first, second := p.Children[0], p.Children[1]
	if first.Number != 3267 || first.State != "closed" || first.ParentNumber != 3265 || first.ParentRepo != "alexec/Agents" || len(first.BlockedBy) != 0 {
		t.Fatalf("first: %+v", first)
	}
	if len(second.BlockedBy) != 2 || second.BlockedBy[0] != (Ref{"alexec/Agents", 3267, false}) || second.BlockedBy[1] != (Ref{"alexec/web", 9, true}) {
		t.Fatalf("second's blockers: %+v", second.BlockedBy)
	}
	if _, err := g.Plan(context.Background(), "alexec/Agents", 404); err == nil || err.(*GitHubError).Kind != NotFound {
		t.Fatalf("a missing issue: %v", err)
	}
}

// #3267: a feature narrows a search to its label, with any other label.
func TestSearchQueryFeature(t *testing.T) {
	q := SearchQuery([]string{"o/r"}, SearchFilter{Label: "bug", Feature: "work"})
	if !strings.Contains(q, `label:"bug" label:"feature:work"`) {
		t.Fatalf("query: %s", q)
	}
}

// #4200: one query asks for each number's blockers by an alias; a number that is not an issue
// has none; no numbers ask nothing.
func TestBlockersReadsManyIssuesInOneQuery(t *testing.T) {
	var queries []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		body, _ := io.ReadAll(r.Body)
		unmarshal(t, body, &req)
		queries = append(queries, req.Query)
		reply(t, w, `{"data":{"repository":{"i7":{"blockedBy":{"nodes":[{"number":8,"state":"OPEN","repository":{"nameWithOwner":"o/r"}},{}]}},
 "i9":{"blockedBy":{"nodes":[]}},"i12":null}}}`)
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	by, err := g.Blockers(context.Background(), "o/r", []int{7, 9, 12})
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 1 || !strings.Contains(queries[0], "i7: issue(number: 7) { blockedBy(first: 50)") || !strings.Contains(queries[0], "i12: issue(number: 12)") {
		t.Fatalf("queries: %q", queries)
	}
	if len(by) != 2 || len(by[7]) != 1 || by[7][0] != (Ref{"o/r", 8, true}) || by[9] == nil || len(by[9]) != 0 {
		t.Fatalf("blockers: %+v", by)
	}
	if by, err := g.Blockers(context.Background(), "o/r", nil); err != nil || len(by) != 0 || len(queries) != 1 {
		t.Fatalf("none: %v %+v %d", err, by, len(queries))
	}
}

// #6645: one query reads the bodies of many issues and pull requests by an alias each; a
// number GitHub does not give is left out; no numbers ask nothing.
func TestBodiesReadsManyItemsInOneQuery(t *testing.T) {
	var queries []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		body, _ := io.ReadAll(r.Body)
		unmarshal(t, body, &req)
		queries = append(queries, req.Query)
		reply(t, w, `{"data":{"repository":{"i5":{"body":"## What Alex does"},"i12":{"body":""},"i13":null}}}`)
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	bodies, err := g.Bodies(context.Background(), "o/r", []int{5, 12, 13})
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 1 || !strings.Contains(queries[0], "i5: issueOrPullRequest(number: 5) { ... on Issue { body } ... on PullRequest { body } }") ||
		!strings.Contains(queries[0], "i13: issueOrPullRequest(number: 13)") {
		t.Fatalf("queries: %q", queries)
	}
	if len(bodies) != 2 || bodies[5] != "## What Alex does" || bodies[12] != "" {
		t.Fatalf("bodies: %+v", bodies)
	}
	if bodies, err := g.Bodies(context.Background(), "o/r", nil); err != nil || len(bodies) != 0 || len(queries) != 1 {
		t.Fatalf("none: %v %+v %d", err, bodies, len(queries))
	}
}
