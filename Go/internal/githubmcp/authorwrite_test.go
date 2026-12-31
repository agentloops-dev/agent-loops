package githubmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-github/v92/github"
)

// fakeGitHubPermissions answers GET /repositories/6/collaborators/{login}/permission.
func fakeGitHubPermissions(t *testing.T, permissions map[string]string, calls *atomic.Int32) *RealGitHub {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer installation-token" {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/repositories/6/collaborators/")
		login, permissionPath := strings.CutSuffix(rest, "/permission")
		if !ok || !permissionPath {
			http.NotFound(w, r)
			return
		}
		permission, ok := permissions[login]
		switch {
		case permission == "error":
			http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
		case !ok:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"permission": permission})
		}
	}))
	t.Cleanup(server.Close)
	client := NewRealGitHub(server.URL, func() string { return "installation-token" }, nil)
	client.sharing = 0
	return client
}

func pullRequestDelivery(t *testing.T, id int, login, typ, association string) *github.PullRequestEvent {
	t.Helper()
	payload := fmt.Sprintf(`{"action":"opened","repository":{"id":6},"pull_request":{"id":%d,"number":%d,"draft":false,
		"created_at":"2026-12-27T16:51:00Z","head":{"repo":{"id":6}},"author_association":%q,"user":{"login":%q,"type":%q}}}`,
		id, id, association, login, typ)
	var event github.PullRequestEvent
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		t.Fatal(err)
	}
	return &event
}

func TestProjectPullRequestOpenedAsksGitHubAboutAnUntrustedAuthor(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := fakeGitHubPermissions(t, map[string]string{
		"private-member": "write", "maintainer": "write", "admin": "admin", "reader": "read", "broken": "error",
	}, &calls)
	cache := NewAuthorWriteCache()
	canWrite := cache.With(client.CanWrite)
	opened := func(login, typ, association string) (bool, error) {
		t.Helper()
		_, ok, err := ProjectPullRequestOpened(t.Context(), pullRequestDelivery(t, 7, login, typ, association), canWrite)
		return ok, err
	}
	cases := []struct {
		name, login, typ, association string
		want                          bool
		error                         bool
		asks                          int32
	}{
		{"MEMBER in the payload", "public-member", "User", "MEMBER", true, false, 0},
		{"a private member with write", "private-member", "User", "CONTRIBUTOR", true, false, 1},
		{"the same author again, kept", "Private-Member", "User", "CONTRIBUTOR", true, false, 0},
		{"a private admin with NONE", "admin", "User", "NONE", true, false, 1},
		{"a stranger GitHub does not know here", "stranger", "User", "CONTRIBUTOR", false, false, 1},
		{"a reader", "reader", "User", "CONTRIBUTOR", false, false, 1},
		{"a bot is never asked about", "someone[bot]", "Bot", "NONE", false, false, 0},
		{"GitHub fails", "broken", "User", "NONE", false, true, 1},
		{"a failure is not kept", "broken", "User", "NONE", false, true, 1},
	}
	for _, c := range cases {
		before := calls.Load()
		ok, err := opened(c.login, c.typ, c.association)
		if ok != c.want || (err != nil) != c.error || calls.Load()-before != c.asks {
			t.Errorf("%s: ok %t, error %v, asked GitHub %d times; want ok %t, error %t, %d asks",
				c.name, ok, err, calls.Load()-before, c.want, c.error, c.asks)
		}
	}
	if _, ok, err := ProjectPullRequestOpened(t.Context(), pullRequestDelivery(t, 7, "private-member", "User", "CONTRIBUTOR"), nil); ok || err != nil {
		t.Errorf("with no way to ask, an untrusted author was taken: %t, %v", ok, err)
	}
}

func TestAuthorWriteCacheAsksOnceForABurstAndForgets(t *testing.T) {
	t.Parallel()

	cache := NewAuthorWriteCache()
	now := time.Date(2026, 12, 27, 16, 51, 0, 0, time.UTC)
	var mu sync.Mutex
	cache.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	var asks atomic.Int32
	release := make(chan struct{})
	slow := func(context.Context, int64, string) (bool, error) {
		asks.Add(1)
		<-release
		return true, nil
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if write, err := cache.CanWrite(t.Context(), 6, "private-member", slow); !write || err != nil {
				t.Errorf("burst: %t, %v", write, err)
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if asks.Load() != 1 {
		t.Fatalf("a burst of 8 asked %d times, want 1", asks.Load())
	}
	mu.Lock()
	now = now.Add(authorWriteFor)
	mu.Unlock()
	if _, err := cache.CanWrite(t.Context(), 6, "private-member", slow); err != nil || asks.Load() != 2 {
		t.Fatalf("an old answer was used: %d asks, %v", asks.Load(), err)
	}

	no := func(context.Context, int64, string) (bool, error) { return false, nil }
	for i := range authorWriteMost + 10 {
		if _, err := cache.CanWrite(t.Context(), 6, "author-"+strconv.Itoa(i), no); err != nil {
			t.Fatal(err)
		}
	}
	cache.mu.Lock()
	kept := len(cache.kept)
	cache.mu.Unlock()
	if kept > authorWriteMost {
		t.Fatalf("the cache keeps %d answers, at most %d", kept, authorWriteMost)
	}
}
