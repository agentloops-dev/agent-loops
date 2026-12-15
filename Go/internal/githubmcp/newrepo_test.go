package githubmcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// #5563: GitHub refuses the GitHub App's user token a new repository (no Administration
// permission), so MakePublicRepository says the person must make it, with GitHub's own error inside.
func TestMakePublicRepositoryRefusedIsThePersonsStep(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			reply(t, w, `{"login":"someone","id":42}`)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusForbidden)
			reply(t, w, `{"message":"Resource not accessible by integration"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	_, made, err := g.MakePublicRepository(context.Background(), "", "tidelog", "", false)
	var cannot *CannotMakeError
	var ge *GitHubError
	if made || !errors.As(err, &cannot) || cannot.FullName != "someone/tidelog" || !errors.As(err, &ge) || !ge.Refused {
		t.Fatalf("%v %v", made, err)
	}
}

// #4921: a public repository is made with private false, and as a template when asked; one
// that is there is only read, and says whether it is private.
func TestMakePublicRepository(t *testing.T) {
	var made map[string]any
	posts := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/user":
			reply(t, w, `{"login":"someone","id":42}`)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/someone/old":
			reply(t, w, `{"full_name":"someone/old","clone_url":"https://github.com/someone/old.git","private":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/user/repos":
			posts++
			unmarshal(t, body, &made)
			w.WriteHeader(http.StatusCreated)
			reply(t, w, `{"full_name":"someone/`+made["name"].(string)+`","clone_url":"https://github.com/someone/x.git","private":false}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	g := NewRealGitHub(s.URL, func() string { return "t" }, nil)
	ctx := context.Background()

	r, isNew, err := g.MakePublicRepository(ctx, "", "starter", "A starter", true)
	if err != nil || !isNew || r.Private || r.FullName != "someone/starter" {
		t.Fatalf("%+v %v %v", r, isNew, err)
	}
	if made["private"] != false || made["is_template"] != true || made["auto_init"] != false || made["description"] != "A starter" {
		t.Errorf("made %v", made)
	}
	if r, isNew, err := g.MakePublicRepository(ctx, "someone", "old", "", false); err != nil || isNew || !r.Private || posts != 1 {
		t.Fatalf("there: %+v %v %v, %d posts", r, isNew, err, posts)
	}
}
