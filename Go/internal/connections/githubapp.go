package connections

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/go-github/v92/github"
)

// The organisation's GitHub App (#4929): an App that an organisation owns, made with GitHub's
// manifest flow. The machine that the person's client asked turns the manifest's code into the
// App's id and private key and keeps them in this store, as it keeps a sign-in. The key never
// goes to a client or the control plane.

// GitHubPlatform is the local credential for an organisation-owned GitHub App.
const GitHubPlatform = "github-platform"

// AppNameMost is GitHub's longest App name.
const AppNameMost = 34

// AppName is the App's name for an account: <login>-agents, cut to GitHub's 34 characters.
func AppName(login string) string {
	const suffix = "-agents"
	if len(login) > AppNameMost-len(suffix) {
		login = login[:AppNameMost-len(suffix)]
	}
	return login + suffix
}

// AppManifest is the App manifest GitHub's "new App" page is given.
type AppManifest struct {
	Name                  string                `json:"name"`
	URL                   string                `json:"url"`
	Description           string                `json:"description"`
	RedirectURL           string                `json:"redirect_url"`
	Public                bool                  `json:"public"`
	DefaultPermissions    map[string]string     `json:"default_permissions"`
	DefaultEvents         []string              `json:"default_events"`
	RequestOAuthOnInstall bool                  `json:"request_oauth_on_install"`
	HookAttributes        *GitHubHookAttributes `json:"hook_attributes,omitempty"`
}

type GitHubHookAttributes struct {
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// AppStart is what a client is given to start the setup: the page it posts Manifest to (as the
// form field "manifest"), with State in the address. State comes back with the code.
type AppStart struct {
	Action, Manifest, State string
}

// ErrCodeUsed is a manifest code that GitHub says is used or gone: someone else may have
// turned it into the App's key. The person deletes the App and makes it again.
var ErrCodeUsed = errors.New("GitHub has already given this App's key to someone, or the code ended: the key may be stolen. Delete the App on GitHub, then make it again")

// AppClient is the GitHub API for the App: the manifest's conversion and installation tokens.
type AppClient struct {
	// API is GitHub's REST root; a test gives a fake's.
	API  string
	HTTP *http.Client
	Now  func() time.Time
}

// AppAPIEnv names another GitHub API for the App, a fake GitHub's on a walk's scratch host.
const AppAPIEnv = "AGENTS_GITHUB_APP_API"

// NewAppClient is the client for api.github.com, or for AppAPIEnv's.
func NewAppClient() *AppClient {
	api := "https://api.github.com"
	if v := strings.TrimRight(os.Getenv(AppAPIEnv), "/"); v != "" {
		api = v
	}
	return &AppClient{API: api, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (c *AppClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type gitHubManifestApp struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	PEM           string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
	Owner         struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"owner"`
}

func (c *AppClient) convertManifest(ctx context.Context, code string) (gitHubManifestApp, error) {
	var app gitHubManifestApp
	if code == "" || strings.ContainsAny(code, "/?#") {
		return app, errors.New("GitHub gave back no code")
	}
	status, err := c.call(ctx, http.MethodPost, "/app-manifests/"+url.PathEscape(code)+"/conversions", "", &app)
	if err != nil {
		return gitHubManifestApp{}, err
	}
	switch {
	case status == http.StatusNotFound || status == http.StatusUnprocessableEntity:
		return gitHubManifestApp{}, ErrCodeUsed
	case status != http.StatusCreated && status != http.StatusOK:
		return gitHubManifestApp{}, fmt.Errorf("GitHub answered %d when asked for the App", status)
	case app.ID == 0 || app.Slug == "" || app.PEM == "":
		return gitHubManifestApp{}, errors.New("GitHub's answer had no App")
	}
	if _, err := parseKey(app.PEM); err != nil {
		return gitHubManifestApp{}, err
	}
	return app, nil
}

// NewPlatformGitHubStart prepares a private GitHub App owned by the organisation
// selected for the project.
func NewPlatformGitHubStart(organisation, origin, webhook string) (AppStart, error) {
	if !plainWord(organisation) {
		return AppStart{}, errors.New("that is not a GitHub organisation name")
	}
	p, err := NewPKCE(origin)
	if err != nil {
		return AppStart{}, err
	}
	hook, err := url.Parse(webhook)
	if err != nil || hook.Scheme != "https" || hook.Hostname() == "" || hook.User != nil {
		return AppStart{}, errors.New("the control plane needs an HTTPS webhook address")
	}
	manifest := AppManifest{
		Name: AppName(organisation), URL: "https://agentloops.dev",
		Description: "Deliver GitHub pull request events to Dragon Rider projects.",
		RedirectURL: HandBackURL, HookAttributes: &GitHubHookAttributes{URL: webhook, Active: true},
		DefaultEvents: []string{"pull_request"},
		DefaultPermissions: map[string]string{
			"pull_requests": "write", "issues": "read", "checks": "read", "actions": "read", "contents": "read",
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return AppStart{}, err
	}
	action := "https://github.com/organizations/" + url.PathEscape(organisation) + "/settings/apps/new?state=" + url.QueryEscape(p.State)
	return AppStart{Action: action, Manifest: string(raw), State: p.State}, nil
}

// ConvertPlatformGitHub returns a credential for the host's secure store. Access
// holds the PEM and Refresh holds the inbound signing secret until registration.
func (c *AppClient) ConvertPlatformGitHub(ctx context.Context, code, organisation, hook string) (Connection, error) {
	app, err := c.convertManifest(ctx, code)
	if err != nil {
		return Connection{}, err
	}
	if app.Owner.ID <= 0 || app.Owner.Type != "Organization" ||
		!strings.EqualFold(app.Owner.Login, organisation) || app.WebhookSecret == "" {
		return Connection{}, errors.New("GitHub did not return a webhook App owned by the selected organisation")
	}
	return Connection{Provider: GitHubPlatform, Login: app.Slug, Workspace: app.Owner.Login, URL: hook,
		Resource: strconv.FormatInt(app.ID, 10), User: strconv.FormatInt(app.Owner.ID, 10),
		Access: app.PEM, Refresh: app.WebhookSecret, ConnectedAt: c.now()}, nil
}

// PlatformGitHubRepository verifies that the organisation's App installation
// can read the selected repository. The installation token stays on this machine.
func (c *AppClient) PlatformGitHubRepository(ctx context.Context, connection *Connection, repository string) (appID, installationID, ownerID, repoID int64, err error) {
	owner, repo, ok := strings.Cut(repository, "/")
	if !ok || !plainWord(owner) || !plainWord(repo) || !strings.EqualFold(owner, connection.Workspace) {
		return 0, 0, 0, 0, errors.New("give a repository in the App's GitHub organisation")
	}
	appID, _ = strconv.ParseInt(connection.Resource, 10, 64)
	ownerID, _ = strconv.ParseInt(connection.User, 10, 64)
	if connection.Provider != GitHubPlatform || appID <= 0 || ownerID <= 0 {
		return 0, 0, 0, 0, errors.New("the GitHub App is not registered on this machine")
	}
	key := appKey{AppID: appID, PrivateKey: connection.Access}
	installations, err := c.Installations(ctx, &key)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	for _, installation := range installations {
		if installation.Org && installation.AccountID == ownerID && strings.EqualFold(installation.Account, owner) {
			installationID = installation.ID
			break
		}
	}
	if installationID <= 0 {
		return 0, 0, 0, 0, errors.New("install the GitHub App in the selected organisation")
	}
	token, _, err := c.InstallationToken(ctx, &key, installationID)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	var result struct {
		ID    int64 `json:"id"`
		Owner struct {
			ID int64 `json:"id"`
		} `json:"owner"`
	}
	status, err := c.call(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo), token, &result)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if status != http.StatusOK || result.ID <= 0 || result.Owner.ID != ownerID {
		return 0, 0, 0, 0, errors.New("the App installation cannot read this organisation's repository")
	}
	return appID, installationID, ownerID, result.ID, nil
}

// AppInstallURL is where the person installs the App with slug on their repositories.
func AppInstallURL(slug string) string {
	return "https://github.com/apps/" + url.PathEscape(slug) + "/installations/new"
}

// appKey is an App's id and private key, which sign its own JWTs.
type appKey struct {
	AppID      int64
	PrivateKey string
}

// Installation is one account the App is installed on.
type Installation struct {
	ID int64 `json:"id"`
	// Account is the user or organisation it is installed on.
	Account   string `json:"account"`
	AccountID int64  `json:"accountId,omitempty"`
	// All is true when it reaches every repository of the account, false for selected ones.
	All bool `json:"all"`
	// Org is true for an organisation's account.
	Org bool `json:"org"`
}

// SettingsURL is where the person chooses the installation's repositories on GitHub.
func (i Installation) SettingsURL() string {
	id := strconv.FormatInt(i.ID, 10)
	if i.Org {
		return "https://github.com/organizations/" + url.PathEscape(i.Account) + "/settings/installations/" + id
	}
	return "https://github.com/settings/installations/" + id
}

// Installations is every account the App is installed on (GET /app/installations).
func (c *AppClient) Installations(ctx context.Context, b *appKey) ([]Installation, error) {
	jwt, err := b.jwt(c.now())
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
			Type  string `json:"type"`
			ID    int64  `json:"id"`
		} `json:"account"`
		RepositorySelection string `json:"repository_selection"`
	}
	status, err := c.call(ctx, http.MethodGet, "/app/installations?per_page=100", jwt, &list)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %d for the App's installations", status)
	}
	out := make([]Installation, 0, len(list))
	for _, i := range list {
		out = append(out, Installation{ID: i.ID, Account: i.Account.Login, AccountID: i.Account.ID, All: i.RepositorySelection == "all", Org: i.Account.Type == "Organization"})
	}
	return out, nil
}

// InstallationToken is a token for one installation, at most an hour long
// (POST /app/installations/{id}/access_tokens).
func (c *AppClient) InstallationToken(ctx context.Context, b *appKey, id int64) (string, time.Time, error) {
	jwt, err := b.jwt(c.now())
	if err != nil {
		return "", time.Time{}, err
	}
	var t struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	status, err := c.call(ctx, http.MethodPost, "/app/installations/"+strconv.FormatInt(id, 10)+"/access_tokens", jwt, &t)
	if err != nil {
		return "", time.Time{}, err
	}
	if status != http.StatusCreated || t.Token == "" {
		return "", time.Time{}, fmt.Errorf("GitHub answered %d for an installation token", status)
	}
	return t.Token, t.ExpiresAt, nil
}

func (c *AppClient) call(ctx context.Context, method, path, bearer string, into any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, nil)
	if err != nil {
		return 0, errors.New("the request to GitHub could not be made")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return 0, errors.New("GitHub could not be reached")
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 == 2 && json.Unmarshal(data, into) != nil {
		return res.StatusCode, errors.New("GitHub's answer did not read")
	}
	return res.StatusCode, nil
}

func parseKey(p string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(p))
	if block == nil {
		return nil, errors.New("the App's key did not read")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if r, ok := k.(*rsa.PrivateKey); err == nil && ok {
		return r, nil
	}
	return nil, errors.New("the App's key did not read")
}

// jwt is the App's own token (RS256, 9 minutes, issued a minute back for clock drift), which
// GitHub takes only to list installations and make their tokens.
func (b *appKey) jwt(now time.Time) (string, error) {
	key, err := parseKey(b.PrivateKey)
	if err != nil {
		return "", err
	}
	claims := jwt.MapClaims{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(b.AppID, 10)}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	if err != nil {
		return "", errors.New("the App's token could not be signed")
	}
	return signed, nil
}

// PlatformGitHubClient mints an installation token scoped to exactly one
// repository. Callers keep the client and token on this machine.
func (c *AppClient) PlatformGitHubClient(ctx context.Context, connection *Connection, installation, repository int64, writePR bool) (*github.Client, error) {
	token, err := c.PlatformGitHubToken(ctx, connection, installation, repository, writePR)
	if err != nil {
		return nil, err
	}
	root := strings.TrimRight(c.API, "/") + "/"
	return github.NewClient(github.WithHTTPClient(c.HTTP), github.WithURLs(&root, nil), github.WithAuthToken(token))
}

// PlatformGitHubToken mints a token for one repository and its requested permissions.
func (c *AppClient) PlatformGitHubToken(ctx context.Context, connection *Connection, installation, repository int64, writePR bool) (string, error) {
	app, _ := strconv.ParseInt(connection.Resource, 10, 64)
	if connection.Provider != GitHubPlatform || app <= 0 || installation <= 0 || repository <= 0 {
		return "", errors.New("GitHub App repository access is missing")
	}
	key := appKey{AppID: app, PrivateKey: connection.Access}
	token, err := key.jwt(c.now())
	if err != nil {
		return "", err
	}
	root := strings.TrimRight(c.API, "/") + "/"
	options := []github.ClientOptionsFunc{github.WithHTTPClient(c.HTTP), github.WithURLs(&root, nil)}
	client, err := github.NewClient(append(options, github.WithAuthToken(token))...)
	if err != nil {
		return "", errors.New("GitHub API address is invalid")
	}
	permissions := &github.InstallationPermissions{
		PullRequests: new("read"), Issues: new("read"), Actions: new("read"), Checks: new("read"), Contents: new("read"),
	}
	if writePR {
		permissions = &github.InstallationPermissions{PullRequests: new("write")}
	}
	access, _, err := client.Apps.CreateInstallationToken(ctx, installation, &github.InstallationTokenOptions{
		RepositoryIDs: []int64{repository}, Permissions: permissions,
	})
	if err != nil || access.GetToken() == "" {
		return "", errors.New("GitHub would not issue a token for the project's repository")
	}
	return access.GetToken(), nil
}
