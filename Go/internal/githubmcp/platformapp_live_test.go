//go:build live

package githubmcp

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/go-github/v92/github"
)

// The Project GitHub App on a real organisation (#10531), run by hand, never by CI:
//
//	AGENTS_LIVE_GITHUB_TOKEN=$(gh auth token) \
//	AGENTS_LIVE_GITHUB_APP_ID=<the App's ID> \
//	AGENTS_LIVE_GITHUB_APP_KEY_FILE=~/.agents/secrets/github-platform-live.pem \
//	AGENTS_LIVE_GITHUB_APP_REPO=agentloops-dev/platform-events-live \
//	go test -tags live -run LiveGitHubPlatform -v ./internal/githubmcp/
//
// The App is the one Connectors ▸ Platform connectors ▸ Create GitHub App… made in the
// organisation, installed on AGENTS_LIVE_GITHUB_APP_REPO. The token opens a pull request
// there (as the agents' bot, an own author), the test waits for GitHub's record of the
// pull_request delivery, and checks that the delivery and the poll give one occurrence (T014).
//
// With AGENTS_LIVE_GITHUB_WEBHOOK_URL (the App's webhook URL, a scratch control plane's
// /v1/platform/github/<hook> behind a tunnel), it also checks what the control plane said:
// 202 for the delivery, 403 for one with a bad signature, and, with
// AGENTS_LIVE_GITHUB_APP_OTHER_REPO (installed, never registered in a project), 403 for a
// delivery from that repository. The pull requests are closed and their branches deleted.

type liveApp struct {
	id    int64
	key   any
	token string
	repo  string
	api   string
}

func livePlatformApp(t *testing.T) *liveApp {
	t.Helper()
	token, id, file, repo := os.Getenv("AGENTS_LIVE_GITHUB_TOKEN"), os.Getenv("AGENTS_LIVE_GITHUB_APP_ID"),
		os.Getenv("AGENTS_LIVE_GITHUB_APP_KEY_FILE"), os.Getenv("AGENTS_LIVE_GITHUB_APP_REPO")
	if token == "" || id == "" || file == "" || repo == "" {
		t.Skip("AGENTS_LIVE_GITHUB_TOKEN, _APP_ID, _APP_KEY_FILE and _APP_REPO are not all set")
	}
	app, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("AGENTS_LIVE_GITHUB_APP_ID: %v", err)
	}
	if strings.HasPrefix(file, "~/") {
		home, _ := os.UserHomeDir()
		file = home + file[1:]
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the App's key: %v", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatal("the App's key file holds no PEM block")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, err8 := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err8 != nil {
			t.Fatalf("the App's key: %v", err)
		}
		return &liveApp{id: app, key: parsed, token: token, repo: repo, api: "https://api.github.com"}
	}
	return &liveApp{id: app, key: key, token: token, repo: repo, api: "https://api.github.com"}
}

// call sends a request as the App (bearer "") or with the token, and reads the answer.
func (a *liveApp) call(ctx context.Context, t *testing.T, asApp bool, method, path string, body, into any) int {
	t.Helper()
	bearer := a.token
	if asApp {
		now := time.Now()
		signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.id, 10),
		}).SignedString(a.key)
		if err != nil {
			t.Fatalf("the App's token: %v", err)
		}
		bearer = signed
	}
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequestWithContext(ctx, method, a.api+path, reader)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+bearer)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode/100 != 2 {
		t.Fatalf("%s %s: %s: %s", method, path, res.Status, data)
	}
	if into != nil && len(data) > 0 {
		if err := json.Unmarshal(data, into); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

type liveDelivery struct {
	ID           int64  `json:"id"`
	GUID         string `json:"guid"`
	Event        string `json:"event"`
	Action       string `json:"action"`
	StatusCode   int    `json:"status_code"`
	Repository   int64  `json:"repository_id"`
	Installation int64  `json:"installation_id"`
	Request      struct {
		Headers map[string]string `json:"headers"`
		Payload json.RawMessage   `json:"payload"`
	} `json:"request"`
}

// openLivePR opens a pull request with one new file on a new branch, as the token, and
// closes it and deletes its branch when the test ends.
func (a *liveApp) openLivePR(ctx context.Context, t *testing.T, repo string) (number int, id int64) {
	t.Helper()
	stamp := time.Now().UTC().Format("20060102-150405")
	branch := "live-10531/" + stamp
	var head struct {
		Object struct{ SHA string } `json:"object"`
	}
	a.call(ctx, t, false, http.MethodGet, "/repos/"+repo+"/git/ref/heads/main", nil, &head)
	a.call(ctx, t, false, http.MethodPost, "/repos/"+repo+"/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": head.Object.SHA}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		a.call(ctx, t, false, http.MethodDelete, "/repos/"+repo+"/git/refs/heads/"+branch, nil, nil)
	})
	a.call(ctx, t, false, http.MethodPut, "/repos/"+repo+"/contents/live/10531-"+stamp+".md", map[string]string{
		"message": "Live #10531: a file for a pull request", "branch": branch,
		"content": base64.StdEncoding.EncodeToString([]byte("Written by the platform App's live test (#10531).\n")),
	}, nil)
	var pr struct {
		Number int   `json:"number"`
		ID     int64 `json:"id"`
	}
	a.call(ctx, t, false, http.MethodPost, "/repos/"+repo+"/pulls", map[string]string{
		"title": "Live #10531: a pull request (" + stamp + ")", "head": branch, "base": "main",
		"body": "Opened and closed by the platform App's live test (#10531).",
	}, &pr)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		a.call(ctx, t, false, http.MethodPatch, fmt.Sprintf("/repos/%s/pulls/%d", repo, pr.Number), map[string]string{"state": "closed"}, nil)
	})
	t.Logf("opened %s#%d", repo, pr.Number)
	return pr.Number, pr.ID
}

// waitDelivery waits for GitHub's record of the pull_request "opened" delivery of the
// pull request with this ID, and reads it whole.
func (a *liveApp) waitDelivery(ctx context.Context, t *testing.T, pr int64) liveDelivery {
	t.Helper()
	seen := map[int64]bool{}
	for ctx.Err() == nil {
		var list []liveDelivery
		a.call(ctx, t, true, http.MethodGet, "/app/hook/deliveries?per_page=50", nil, &list)
		for _, d := range list {
			if d.Event != "pull_request" || d.Action != "opened" || seen[d.ID] {
				continue
			}
			seen[d.ID] = true
			var full liveDelivery
			a.call(ctx, t, true, http.MethodGet, "/app/hook/deliveries/"+strconv.FormatInt(d.ID, 10), nil, &full)
			var payload struct {
				PullRequest struct {
					ID int64 `json:"id"`
				} `json:"pull_request"`
			}
			if json.Unmarshal(full.Request.Payload, &payload) == nil && payload.PullRequest.ID == pr {
				return full
			}
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatalf("GitHub recorded no pull_request delivery for pull request %d", pr)
	return liveDelivery{}
}

func TestLiveGitHubPlatformApp(t *testing.T) {
	a := livePlatformApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	// The App is installed on the repository, in the organisation that owns the App.
	var app struct {
		Slug  string `json:"slug"`
		Owner struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"owner"`
		Events []string `json:"events"`
	}
	a.call(ctx, t, true, http.MethodGet, "/app", nil, &app)
	owner, _, _ := strings.Cut(a.repo, "/")
	if app.Owner.Type != "Organization" || !strings.EqualFold(app.Owner.Login, owner) {
		t.Fatalf("the App %s is owned by %s %s, not the organisation %s", app.Slug, app.Owner.Type, app.Owner.Login, owner)
	}
	var installation struct {
		ID int64 `json:"id"`
	}
	a.call(ctx, t, true, http.MethodGet, "/repos/"+a.repo+"/installation", nil, &installation)
	t.Logf("App %s, installation %d on %s", app.Slug, installation.ID, a.repo)

	number, id := a.openLivePR(ctx, t, a.repo)
	delivery := a.waitDelivery(ctx, t, id)
	t.Logf("delivery %s: status %d", delivery.GUID, delivery.StatusCode)
	if !strings.HasPrefix(delivery.Request.Headers["X-Hub-Signature-256"], "sha256=") {
		t.Fatalf("the delivery is not signed: %v", delivery.Request.Headers)
	}
	if delivery.Installation != installation.ID {
		t.Fatalf("the delivery's installation is %d, want %d", delivery.Installation, installation.ID)
	}

	// The webhook's occurrence.
	var event github.PullRequestEvent
	if err := json.Unmarshal(delivery.Request.Payload, &event); err != nil {
		t.Fatalf("the delivery's payload: %v", err)
	}
	if event.GetOrganization().GetID() != app.Owner.ID {
		t.Fatalf("the delivery's organisation is %d, want %d", event.GetOrganization().GetID(), app.Owner.ID)
	}
	// The App sees a private member as CONTRIBUTOR (#10701): ask GitHub with an
	// installation token, as the executor machine does.
	var access struct {
		Token string `json:"token"`
	}
	a.call(ctx, t, true, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installation.ID),
		map[string]any{"repository_ids": []int64{event.GetRepo().GetID()}}, &access)
	installed := NewRealGitHub("", func() string { return access.Token }, nil)
	webhook, ok, err := ProjectPullRequestOpened(ctx, &event, installed.CanWrite)
	if err != nil || !ok {
		t.Fatalf("the delivery of #%d gave no pr.opened occurrence: author %s (%s): %v", number,
			event.GetPullRequest().GetUser().GetLogin(), event.GetPullRequest().GetAuthorAssociation(), err)
	}
	t.Logf("author %s, association %s in the delivery", event.GetPullRequest().GetUser().GetLogin(), event.GetPullRequest().GetAuthorAssociation())

	// The poll's occurrence of the same pull request, read with the installation token as
	// the executor does (#10756): the App sees a private member as CONTRIBUTOR there too.
	g := NewRealGitHub("", func() string { return access.Token }, nil)
	g.TrustWriters(a.repo, event.GetRepo().GetID(), NewAuthorWriteCache())
	open, err := g.OpenPRs(ctx, a.repo)
	if err != nil {
		t.Fatalf("the open pull requests: %v", err)
	}
	var polled *OpenPR
	for i := range open {
		if open[i].PR.Number == number {
			polled = &open[i]
		}
	}
	if polled == nil || polled.ProjectOccurrence == nil {
		t.Fatalf("the poll has no occurrence for #%d: %+v", number, polled)
	}
	if !reflect.DeepEqual(*polled.ProjectOccurrence, webhook) {
		t.Fatalf("poll and webhook differ:\npoll    %+v\nwebhook %+v", *polled.ProjectOccurrence, webhook)
	}
	t.Logf("one occurrence: %s", webhook.EventId)

	hook := os.Getenv("AGENTS_LIVE_GITHUB_WEBHOOK_URL")
	if hook == "" {
		return
	}
	// The control plane took the signed delivery for the registered repository.
	if delivery.StatusCode != http.StatusAccepted {
		t.Errorf("the control plane answered %d to the signed delivery, want 202", delivery.StatusCode)
	}
	// A delivery with a bad signature is refused.
	body := []byte(delivery.Request.Payload)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-GitHub-Delivery", "live-10531-bad-signature")
	req.Header.Set("X-Hub-Signature-256", "sha256="+strings.Repeat("0", 64))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the bad-signature delivery: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("the control plane answered %d to a bad signature, want 403", res.StatusCode)
	}
	// A delivery from a repository the App is installed on but no project registered.
	other := os.Getenv("AGENTS_LIVE_GITHUB_APP_OTHER_REPO")
	if other == "" {
		return
	}
	_, otherID := a.openLivePR(ctx, t, other)
	refused := a.waitDelivery(ctx, t, otherID)
	if refused.StatusCode != http.StatusForbidden {
		t.Errorf("the control plane answered %d to %s's delivery, want 403", refused.StatusCode, other)
	}
}
