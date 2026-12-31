package githubmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// #10756: with the Project GitHub App's installation token, GitHub says CONTRIBUTOR or NONE
// for a member whose organisation membership is private. Every read that works out trust
// from author_association asks for such an author's permission, once per author.

// appPerson is an author on every item the fake gives, in this order.
type appPerson struct {
	login, typ, association string
	trusted                 bool
}

var appPeople = []appPerson{
	{"member", "User", "CONTRIBUTOR", true},        // a private member with write
	{"reader", "User", "CONTRIBUTOR", false},       // read only
	{"stranger", "User", "NONE", false},            // 404
	{"renovate[bot]", "Bot", "CONTRIBUTOR", false}, // a bot is never asked
	{"broken", "User", "CONTRIBUTOR", false},       // GitHub answers 500: refused
	{"alexec", "User", "OWNER", true},              // the association says so: not asked
}

const appAt = "2026-12-30T10:00:00Z"

// appRoutes is one fake repository whose every item is by each of appPeople.
func appRoutes() map[string]string {
	routes := map[string]string{}
	n := len(appPeople)
	pulls, issues, events := make([]string, 0, n), make([]string, 0, n), make([]string, 0, n)
	nodes, rabbit, comments := make([]string, 0, n), make([]string, 0, n), make([]string, 0, 2*n)
	for i, p := range appPeople {
		n := i + 1
		u := fmt.Sprintf(`{"login": %q, "type": %q}`, p.login, p.typ)
		pull := fmt.Sprintf(`{"id": %d, "number": %d, "title": "P%d", "created_at": %q, "updated_at": %q, "merged_at": %q,
			"user": %s, "author_association": %q, "head": {"ref": "b%d", "repo": {"id": 6, "full_name": %q}}, "base": {"repo": {"id": 6}}}`,
			n, n, n, appAt, appAt, appAt, u, p.association, n, repo)
		pulls = append(pulls, pull)
		routes[fmt.Sprintf("repos/%s/pulls/%d", repo, n)] = pull
		routes[fmt.Sprintf("repos/%s/issues/%d", repo, n)] = fmt.Sprintf(`{"number": %d, "pull_request": {"url": "x"}}`, n)
		issues = append(issues, fmt.Sprintf(`{"number": %d, "created_at": %q, "user": %s, "author_association": %q}`,
			100+n, appAt, u, p.association))
		// A comment on the plain issue 100 and one on the pull request n.
		comments = append(comments,
			fmt.Sprintf(`{"id": %d, "issue_url": "https://api.github.com/repos/%s/issues/100", "user": %s, "author_association": %q, "created_at": %q}`,
				200+n, repo, u, p.association, appAt),
			fmt.Sprintf(`{"id": %d, "issue_url": "https://api.github.com/repos/%s/issues/%d", "user": %s, "author_association": %q, "created_at": %q}`,
				300+n, repo, n, u, p.association, appAt))
		// The author closes their own issue.
		events = append(events, fmt.Sprintf(`{"id": %d, "event": "closed", "actor": %s, "created_at": %q,
			"issue": {"number": %d, "user": %s, "author_association": %q}}`, 400+n, u, appAt, 100+n, u, p.association))
		nodes = append(nodes, fmt.Sprintf(`{"number": %d, "headRefName": "b%d", "headRefOid": "h%d", "mergeable": "MERGEABLE",
			"authorAssociation": %q, "author": {"login": %q, "__typename": %q},
			"reviews": {"nodes": [{"author": {"login": %q, "__typename": %q}, "authorAssociation": %q, "state": "APPROVED",
				"databaseId": %d, "submittedAt": %q}]}, "commits": {"nodes": []}}`,
			n, n, n, p.association, p.login, p.typ, p.login, p.typ, p.association, 500+n, appAt))
		rabbit = append(rabbit, fmt.Sprintf(`{"id": %d, "user": {"login": "coderabbitai[bot]", "type": "Bot"}, "path": "a.go", "line": 1,
			"pull_request_url": "https://api.github.com/repos/%s/pulls/%d", "created_at": %q, "body": "b"}`, 600+n, repo, n, appAt))
	}
	routes["repos/"+repo+"/pulls"] = "[" + strings.Join(pulls, ",") + "]"
	routes["repos/"+repo+"/issues"] = "[" + strings.Join(issues, ",") + "]"
	routes["repos/"+repo+"/issues/100"] = `{"number": 100, "title": "An issue"}`
	routes["repos/"+repo+"/issues/comments"] = "[" + strings.Join(comments, ",") + "]"
	routes["repos/"+repo+"/issues/events"] = "[" + strings.Join(events, ",") + "]"
	routes["repos/"+repo+"/pulls/comments"] = "[" + strings.Join(rabbit, ",") + "]"
	routes["graphql"] = `{"data": {"repository": {"pullRequests": {"nodes": [` + strings.Join(nodes, ",") + `]}}}}`
	return routes
}

// appFakeGitHub serves routes and the permission check for repository 6; asks counts the
// permission checks by login.
type appFakeGitHub struct {
	mu   sync.Mutex
	asks map[string]int
	url  string
}

func newAppFakeGitHub(t *testing.T, routes map[string]string) *appFakeGitHub {
	t.Helper()
	f := &appFakeGitHub{asks: map[string]int{}}
	permissions := map[string]string{"member": "write", "reader": "read", "broken": "error"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		if rest, ok := strings.CutPrefix(path, "repositories/6/collaborators/"); ok {
			login := strings.TrimSuffix(rest, "/permission")
			f.mu.Lock()
			f.asks[login]++
			f.mu.Unlock()
			switch permission, ok := permissions[login]; {
			case !ok:
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			case permission == "error":
				http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
			default:
				_ = json.NewEncoder(w).Encode(map[string]string{"permission": permission})
			}
			return
		}
		body, ok := routes[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

func (f *appFakeGitHub) github(cache *AuthorWriteCache) *RealGitHub {
	g := NewRealGitHub(f.url, func() string { return "installation-token" }, nil)
	g.sharing = 0
	if cache != nil {
		g.TrustWriters(repo, 6, cache)
	}
	return g
}

func (f *appFakeGitHub) asked() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for k, v := range f.asks {
		out[k] = v
	}
	return out
}

// trustOf is each item's Trusted.
func trustOf[T any](items []T, trusted func(T) bool) []bool {
	out := make([]bool, 0, len(items))
	for _, item := range items {
		out = append(out, trusted(item))
	}
	return out
}

func TestAppTokenReadsTrustAPrivateMemberWhoCanWrite(t *testing.T) {
	ctx := context.Background()
	fake := newAppFakeGitHub(t, appRoutes())
	g := fake.github(NewAuthorWriteCache())
	since := "2026-12-30T09:00:00Z"
	want := make([]bool, len(appPeople))
	for i, p := range appPeople {
		want[i] = p.trusted
	}
	check := func(name string, got []bool, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		equal(t, got, want, name)
	}

	open, err := g.OpenPRs(ctx, repo)
	got := trustOf(open, func(p OpenPR) bool { return p.Trusted })
	check("OpenPRs", got, err)
	if open[0].ProjectOccurrence == nil || open[2].ProjectOccurrence != nil {
		t.Fatalf("the poll's pr.opened occurrence: the member's, not the stranger's: %+v", open)
	}

	merged, _, _, err := g.ClosedPRs(ctx, repo, since)
	got = trustOf(merged, func(p MergedPR) bool { return p.Trusted })
	check("ClosedPRs", got, err)

	conflicts, err := g.ConflictPRs(ctx, repo)
	got = trustOf(conflicts, func(p ConflictPR) bool { return p.Trusted })
	check("ConflictPRs", got, err)

	blocked, err := g.BlockedPRs(ctx, repo)
	got = trustOf(blocked, func(p BlockedPR) bool { return p.Trusted })
	check("BlockedPRs", got, err)

	reviewed, err := g.CodeRabbitPRs(ctx, repo)
	got = trustOf(reviewed, func(p ReviewedPR) bool { return p.Trusted })
	check("CodeRabbitPRs", got, err)

	rabbit, _, err := g.CodeRabbitComments(ctx, repo, since)
	got = trustOf(rabbit, func(c CodeRabbitComment) bool { return c.Trusted })
	check("CodeRabbitComments (the pull request's author)", got, err)

	reviews, err := g.PRReviews(ctx, repo, since, 0)
	got = trustOf(reviews, func(r PRReview) bool { return r.Trusted })
	check("PRReviews", got, err)

	opened, _, err := g.IssueActivity(ctx, repo, IssueOpened, since)
	got = trustOf(opened, func(a IssueActivity) bool { return a.Trusted })
	check("issue.opened", got, err)

	commented, _, err := g.IssueActivity(ctx, repo, IssueCommented, since)
	got = trustOf(commented, func(a IssueActivity) bool { return a.Trusted })
	check("issue.commented", got, err)

	closed, _, err := g.IssueActivity(ctx, repo, IssueClosed, since)
	got = trustOf(closed, func(a IssueActivity) bool { return a.Trusted })
	check("issue.closed by its author", got, err)

	prComments, _, err := g.PRComments(ctx, repo, since, 0)
	got = trustOf(slices.DeleteFunc(prComments, func(c PRComment) bool { return c.Other }), func(c PRComment) bool { return c.Trusted })
	check("PRComments", got, err)

	// Eleven reads ask once for each author the association does not trust; never for a bot
	// or the owner. An error is not kept, so the broken one is asked again.
	asked := fake.asked()
	equal(t, [4]int{asked["member"], asked["reader"], asked["stranger"], asked["renovate[bot]"] + asked["alexec"]},
		[4]int{1, 1, 1, 0}, "one ask per author")
	if asked["broken"] < 2 {
		t.Fatalf("an error is kept: %v", asked)
	}
}

func TestAPersonalTokenOrAnotherRepoAsksNoPermission(t *testing.T) {
	ctx := context.Background()
	fake := newAppFakeGitHub(t, appRoutes())
	// A personal token sees a member as MEMBER, so the association is enough.
	open, err := fake.github(nil).OpenPRs(ctx, repo)
	if err != nil || len(open) != len(appPeople) || open[0].Trusted {
		t.Fatalf("a personal token's CONTRIBUTOR is not trusted: %+v, %v", open, err)
	}
	// The token is for repository 6 (repo) only: another repository is never asked about.
	g := fake.github(nil)
	g.TrustWriters("someone/else", 6, NewAuthorWriteCache())
	open, err = g.OpenPRs(ctx, repo)
	if err != nil || open[0].Trusted {
		t.Fatalf("another repository's writers: %+v, %v", open, err)
	}
	equal(t, len(fake.asked()), 0, "no permission checks")
}
