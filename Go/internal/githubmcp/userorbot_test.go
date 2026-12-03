package githubmcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// #8238: with no user token the bot's is sent; a poll that had no credential recovers once
// one is good again, and the user's token still comes first.
func TestUserOrBotFallsBackAndRecovers(t *testing.T) {
	t.Parallel()

	user, bot := "", ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer s.Close()
	g := NewRealGitHub(s.URL, UserOrBot(func() string { return user }, func() string { return bot }), nil)

	if _, _, err := g.request(context.Background(), http.MethodGet, "user", nil); err == nil {
		t.Fatal("a request with no credential at all went out")
	} else if e := new(GitHubError); !errors.As(err, &e) || e.Kind != NotSignedIn {
		t.Fatal(err)
	}
	bot = "bot-token"
	req, _, err := g.request(context.Background(), http.MethodGet, "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	if h := req.Header.Get("Authorization"); h != "Bearer bot-token" {
		t.Fatal(h)
	}
	user = "user-token"
	req, _, err = g.request(context.Background(), http.MethodGet, "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	if h := req.Header.Get("Authorization"); h != "Bearer user-token" {
		t.Fatal(h)
	}
}
