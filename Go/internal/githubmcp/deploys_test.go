package githubmcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// #3587: the waiting runs are read with their pending deployments; an environment with only a
// wait timer is no gate a person answers; teams are org/team; and an answer names the
// environments and the state, as the person; and what a tag ships is read by its tags and a compare.
func TestWaitingDeploysAndTheirAnswer(t *testing.T) {
	var mu sync.Mutex
	var got []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/o/r/actions/runs"):
			if r.URL.Query().Get("status") != "waiting" {
				t.Errorf("listed %q", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"workflow_runs":[
				{"id":1,"run_attempt":1,"name":"Release","path":".github/workflows/release.yml","event":"push","status":"waiting",
				 "head_branch":"v0.17.0","head_sha":"abc","html_url":"https://github.com/o/r/actions/runs/1","updated_at":"2026-11-05T10:00:00Z",
				 "actor":{"login":"alexec","type":"User"}},
				{"id":2,"run_attempt":1,"name":"Nightly","path":".github/workflows/nightly.yml","event":"schedule","status":"waiting",
				 "head_branch":"main","head_sha":"def","html_url":"https://github.com/o/r/actions/runs/2","updated_at":"2026-11-05T10:00:00Z",
				 "actor":{"login":"alexec","type":"User"}}]}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/runs/1/pending_deployments"):
			_, _ = io.WriteString(w, `[
				{"environment":{"id":11,"name":"production","html_url":"https://github.com/o/r/deployments/activity_log?environments_filter=production"},
				 "current_user_can_approve":true,"reviewers":[{"type":"User","reviewer":{"login":"alexec"}},{"type":"Team","reviewer":{"slug":"release"}}]},
				{"environment":{"id":12,"name":"soak"},"current_user_can_approve":false,"reviewers":[]}]`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/runs/2/pending_deployments"):
			_, _ = io.WriteString(w, `[{"environment":{"id":13,"name":"soak"},"current_user_can_approve":false,"reviewers":[]}]`)
		case strings.HasSuffix(r.URL.Path, "/o/r/tags"):
			_, _ = io.WriteString(w, `[{"name":"v0.17.0"},{"name":"v0.16.0"}]`)
		case strings.HasSuffix(r.URL.Path, "/o/r/compare/v0.16.0...v0.17.0"):
			_, _ = io.WriteString(w, `{"commits":[{"sha":"a1","commit":{"message":"One (#1)"}}]}`)
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	ctx := context.Background()
	waiting, err := g.WaitingDeploys(ctx, "o/r", "", "")
	if err != nil || len(waiting) != 1 {
		t.Fatalf("waiting: %+v %v", waiting, err)
	}
	w := waiting[0]
	if w.Run.Run.ID != 1 || w.Run.Workflow != "release.yml" || w.Run.Run.Branch != "v0.17.0" || !w.Run.Trusted || !w.CanApprove ||
		w.EnvironmentNames() != "production" || !slices.Equal(w.EnvironmentIDs(), []int64{11}) ||
		!slices.Equal(w.Reviewers, []string{"alexec", "o/release"}) {
		t.Fatalf("deploy: %+v", w)
	}
	if only, _ := g.WaitingDeploys(ctx, "o/r", "nightly.yml", ""); len(only) != 0 {
		t.Fatalf("by workflow: %+v", only)
	}
	if err := g.ReviewDeployments(ctx, "o/r", 1, []int64{11}, true, "Approved in Dragon Rider"); err != nil {
		t.Fatal(err)
	}
	if err := g.ReviewDeployments(ctx, "o/r", 1, []int64{11}, false, "Rejected in Dragon Rider"); err != nil {
		t.Fatal(err)
	}
	if err := g.ReviewDeployments(ctx, "o/r", 1, nil, true, ""); err == nil {
		t.Fatal("an answer with no environments")
	}
	if tags, err := g.Tags(ctx, "o/r"); err != nil || !slices.Equal(tags, []string{"v0.17.0", "v0.16.0"}) {
		t.Fatalf("tags: %q %v", tags, err)
	}
	if commits, err := g.Compare(ctx, "o/r", "v0.16.0", "v0.17.0"); err != nil || len(commits) != 1 || commits[0] != (Commit{"a1", "One (#1)"}) {
		t.Fatalf("compare: %+v %v", commits, err)
	}
	mu.Lock()
	defer mu.Unlock()
	posts := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return !strings.HasPrefix(s, "POST") })
	if !slices.Equal(posts, []string{
		`POST /repos/o/r/actions/runs/1/pending_deployments {"comment":"Approved in Dragon Rider","environment_ids":[11],"state":"approved"}`,
		`POST /repos/o/r/actions/runs/1/pending_deployments {"comment":"Rejected in Dragon Rider","environment_ids":[11],"state":"rejected"}`,
	}) {
		t.Fatalf("posts: %q", posts)
	}
}

// #5564: a Deployment of the task deploy:approval whose newest status is pending waits for an
// approval in Dragon Rider; one answered, of another task or with no workflow does not. Approve
// sets it queued and dispatches its workflow at its ref; a refused dispatch sets it pending
// again; Reject sets it inactive.
func TestApprovalDeploysAndTheirAnswer(t *testing.T) {
	var mu sync.Mutex
	var got []string
	refuse := false
	now := time.Now().UTC().Format(time.RFC3339)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/o/r/deployments"):
			if r.URL.Query().Get("task") != ApprovalTask {
				t.Errorf("listed %q", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[
				{"id":7,"sha":"abc","ref":"v0.1.0","environment":"production","task":"deploy:approval","created_at":"`+now+`","updated_at":"`+now+`",
				 "payload":"{\"workflow\":\"deploy.yml\",\"actor\":\"alexec\"}"},
				{"id":8,"sha":"abc","ref":"v0.0.9","environment":"production","task":"deploy:approval","created_at":"`+now+`","updated_at":"`+now+`",
				 "payload":{"workflow":"deploy.yml","actor":"alexec"}},
				{"id":9,"sha":"abc","ref":"v0.0.8","environment":"production","task":"deploy:approval","created_at":"`+now+`","updated_at":"`+now+`",
				 "payload":{"workflow":"../evil"}},
				{"id":10,"sha":"abc","ref":"v0.0.7","environment":"production","task":"deploy:approval","created_at":"2020-01-01T00:00:00Z","updated_at":"2020-01-01T00:00:00Z",
				 "payload":{"workflow":"deploy.yml"}}]`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/o/r/actions/runs"):
			_, _ = io.WriteString(w, `{"workflow_runs":[]}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deployments/7/statuses"):
			_, _ = io.WriteString(w, `[{"id":70,"state":"pending","created_at":"`+now+`","log_url":"https://github.com/o/r/actions/runs/3"}]`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deployments/8/statuses"):
			_, _ = io.WriteString(w, `[{"id":81,"state":"inactive","created_at":"`+now+`"},{"id":80,"state":"pending","created_at":"`+now+`"}]`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dispatches") && refuse:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"Resource not accessible by integration"}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `[]`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	ctx := context.Background()
	waiting, err := g.WaitingDeploys(ctx, "o/r", "", "")
	if err != nil || len(waiting) != 1 || waiting[0].Approval == nil {
		t.Fatalf("waiting: %+v %v", waiting, err)
	}
	w := waiting[0]
	if w.Approval.Deployment.ID != 7 || w.Approval.Workflow != "deploy.yml" || w.Run.Run.Branch != "v0.1.0" || !w.Run.Trusted ||
		w.Run.Run.URL != "https://github.com/o/r/actions/runs/3" || w.EnvironmentNames() != "production" || w.key() != "deployment:7" {
		t.Fatalf("approval: %+v", w)
	}
	if data := w.data(); data["approval"] == nil {
		t.Fatalf("data: %+v", data)
	}
	if only, _ := g.WaitingDeploys(ctx, "o/r", "release.yml", ""); len(only) != 0 {
		t.Fatalf("by workflow: %+v", only)
	}
	mu.Lock()
	got = nil
	mu.Unlock()
	if err := g.AnswerApproval(ctx, "o/r", *w.Approval, true, "Approved in Dragon Rider"); err != nil {
		t.Fatal(err)
	}
	if err := g.AnswerApproval(ctx, "o/r", *w.Approval, false, "Rejected in Dragon Rider"); err != nil {
		t.Fatal(err)
	}
	refuse = true
	if err := g.AnswerApproval(ctx, "o/r", *w.Approval, true, "Approved in Dragon Rider"); err == nil {
		t.Fatal("a refused dispatch")
	}
	want := []string{
		`POST /repos/o/r/deployments/7/statuses {"auto_inactive":false,"description":"Approved in Dragon Rider","state":"queued"}`,
		`POST /repos/o/r/actions/workflows/deploy.yml/dispatches {"inputs":{"deployment":"7"},"ref":"v0.1.0"}`,
		`POST /repos/o/r/deployments/7/statuses {"auto_inactive":false,"description":"Rejected in Dragon Rider","state":"inactive"}`,
		`POST /repos/o/r/deployments/7/statuses {"auto_inactive":false,"description":"Approved in Dragon Rider","state":"queued"}`,
		`POST /repos/o/r/actions/workflows/deploy.yml/dispatches {"inputs":{"deployment":"7"},"ref":"v0.1.0"}`,
		`POST /repos/o/r/deployments/7/statuses {"auto_inactive":false,"description":"Not started: deploy.yml could not be dispatched","state":"pending"}`,
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Fatalf("writes:\n%s", strings.Join(got, "\n"))
	}
}
