package githubmcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/google/go-github/v92/github"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestGitHubProjectPollAndWebhookAgreeOnOpenedOccurrence(t *testing.T) {
	t.Parallel()

	var ready atomic.Bool
	const opened = "2026-12-21T10:00:00Z"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/example/repo/pulls" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `[{"id":7,"number":8,"draft":%t,"created_at":%q,"title":"Private title","body":"Private body",
			"author_association":"MEMBER","user":{"login":"octocat","type":"User"},
			"base":{"repo":{"id":6,"full_name":"example/repo"}},"head":{"repo":{"id":6,"full_name":"example/repo"}}}]`, !ready.Load(), opened)
	}))
	defer server.Close()
	client := NewRealGitHub(server.URL, func() string { return "test" }, nil)
	client.sharing = 0
	events := &Events{GitHub: client}
	params := map[string]any{"name": "pr.opened", "arguments": map[string]any{"repo": "example/repo"}}
	poll := func() map[string]any {
		t.Helper()
		raw, _ := json.Marshal(params)
		got, err := events.pollBeta(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := poll()
	if len(first["events"].([]any)) != 0 {
		t.Fatalf("draft was reported: %+v", first)
	}
	ready.Store(true)
	params["cursor"] = first["cursor"]
	next := poll()
	items := next["events"].([]any)
	if len(items) != 1 {
		t.Fatalf("ready pull request not reported: %v", next)
	}
	got := items[0].(*wire.MCPOccurrence)
	const webhook = `{"action":"ready_for_review","repository":{"id":6},"pull_request":{
		"id":7,"number":8,"draft":false,"created_at":"2026-12-21T10:00:00Z","body":"Private body",
		"head":{"repo":{"id":6}},"author_association":"MEMBER","user":{"login":"octocat","type":"User"}}}`
	var delivery github.PullRequestEvent
	if err := json.Unmarshal([]byte(webhook), &delivery); err != nil {
		t.Fatal(err)
	}
	want, ok, err := ProjectPullRequestOpened(t.Context(), &delivery, nil)
	if err != nil || !ok || !reflect.DeepEqual(*got, want) || len(got.Data) != 3 {
		t.Fatalf("poll: %+v, webhook: %+v", got, want)
	}
	params["cursor"] = next["cursor"]
	if repeated := poll(); len(repeated["events"].([]any)) != 0 {
		t.Fatalf("poll replayed the open pull request: %v", repeated)
	}
}
