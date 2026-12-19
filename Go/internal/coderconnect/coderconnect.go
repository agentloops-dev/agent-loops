// Package coderconnect connects a Coder deployment as a machine provider (#9829, epic #7791),
// on the machine that carries the provider: it reads the deployment's sign-in methods, checks
// a scoped token, a session token or the Coder CLI's session, runs Coder OAuth (an admin's
// confidential app or a dynamically registered public client, PKCE S256), refreshes and
// revokes. The credential stays here, with the provider's other secrets in
// ~/.agents-secrets/provider-secrets.json. The control plane only routes (Principle 6).
//
// The client is our own, on net/http: Coder's official Go SDK (github.com/coder/coder/v2/codersdk)
// is in the coder/coder module, which is AGPL-3.0, and AGENTS.md has no AGPL in the apps. The
// calls are the few in the data model (#7791): buildinfo, authmethods, OAuth metadata,
// users/me, the API key, authcheck, and the key's delete.
//
// The credential's access token goes in CODER_SESSION_TOKEN, the secret the coder-api preset
// reads in its Coder-Session-Token header, so the preset and its pasted token do not change.
package coderconnect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
)

// Preset is the command provider's preset a guided Coder provider uses.
const Preset = "coder-api"

// TokenSecret is the secret the coder-api preset reads.
const TokenSecret = workspacecommands.CoderSecret

// ConnectionSecret holds the rest of the credential, as JSON (Credential): never the token.
const ConnectionSecret = "CODER_CONNECTION" //nolint:gosec // G101: a secret's name, not a credential

// The methods a credential is made by (wire ProviderCoder.method).
const (
	MethodOAuth   = "oauth"
	MethodToken   = "token"
	MethodSession = "session"
	MethodCLI     = "cli"
)

// The states of a connection (wire ProviderCoder.state).
const (
	StateChecking        = "checking"
	StateConnected       = "connected"
	StateCarrierOffline  = "carrier_offline"
	StateUnreachable     = "unreachable"
	StateExpired         = "expired"
	StateDisconnected    = "disconnected"
	StateNeedsPermission = "needs_permission"
)

// The reasons a client can act on, as ProviderCarried's code says them.
const (
	Denied          = "denied"
	Disconnected    = "disconnected"
	ScopeMissing    = "scope_missing"
	Expired         = "expired"
	NeedsPermission = "needs_permission"
	Unreachable     = "unreachable"
)

// Failure is a connect, a check or a refresh that failed for a reason a client can act on.
type Failure struct {
	Code  string
	Words string
}

func (f *Failure) Error() string { return f.Words }

func failure(code, format string, args ...any) *Failure {
	return &Failure{Code: code, Words: fmt.Sprintf(format, args...)}
}

// The scope sets #7795 verified on Coder v2.39.7: operate uses existing workspaces (read,
// start, stop), workspace:ssh permits the tunnel, user:read the account. Create is the create
// composite (template use and the workspace's life) and organization:read, without which a
// create got 404.
var (
	OperateScopes = []string{"coder:workspaces.operate", "workspace:ssh", "user:read"}
	CreateScopes  = []string{"coder:workspaces.create", "workspace:ssh", "user:read", "organization:read"}
)

// Scopes is the scope set to ask for.
func Scopes(create bool) []string {
	if create {
		return append([]string(nil), CreateScopes...)
	}
	return append([]string(nil), OperateScopes...)
}

// The capabilities authcheck gives (wire ProviderCoder.capabilities).
const (
	CanList   = "list"
	CanStart  = "start"
	CanStop   = "stop"
	CanSSH    = "ssh"
	CanCreate = "create"
)

// maxBody bounds each answer a deployment gives before it is decoded.
const maxBody = 1 << 20

// Normalize is a deployment's address as one provider is known by: https (http only on a
// loopback address, for a scratch deployment), the host in lower case, no default port, no
// path, query, fragment or user.
func Normalize(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", failure(Unreachable, "%q is not a Coder deployment's address, such as https://coder.example.com.", raw)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	switch u.Scheme {
	case "https":
		if port == "443" {
			port = ""
		}
	case "http":
		if !loopback(host) {
			return "", failure(Unreachable, "Connect to %s over https: a Coder credential never goes over plain http.", host)
		}
		if port == "80" {
			port = ""
		}
	default:
		return "", failure(Unreachable, "%q is not a Coder deployment's address, such as https://coder.example.com.", raw)
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameOrigin says address is on the deployment: credentials go nowhere else.
func sameOrigin(deployment, address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	got, err := Normalize(u.Scheme + "://" + u.Host)
	return err == nil && got == deployment
}

// Client is the deployment's API with one credential.
type Client struct {
	Deployment string
	Token      string
	HTTP       *http.Client
}

// StatusError is an answer that was not 2xx.
type StatusError struct {
	Path   string
	Status int
}

func (e *StatusError) Error() string { return fmt.Sprintf("Coder answered %d to %s", e.Status, e.Path) }

func status(err error) int {
	var s *StatusError
	if errors.As(err, &s) {
		return s.Status
	}
	return 0
}

// noRedirect keeps a credential on the deployment: a redirect is an answer, not followed.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (c *Client) http() *http.Client {
	h := c.HTTP
	if h == nil {
		h = &http.Client{Timeout: 30 * time.Second}
	}
	copied := *h
	copied.CheckRedirect = noRedirect
	return &copied
}

// do is one call to path, with the token when there is one; into is the 2xx answer's JSON.
func (c *Client) do(ctx context.Context, method, path string, body, into any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Deployment+path, reader) //nolint:gosec // G704: the Coder deployment the person named, normalized; redirects are not followed
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Coder-Session-Token", c.Token)
	}
	res, err := c.http().Do(req) //nolint:gosec // G704: the Coder deployment the person named, normalized; redirects are not followed
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return failure(Unreachable, "%s could not be reached.", c.Deployment)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxBody))
		return &StatusError{Path: path, Status: res.StatusCode}
	}
	if into == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(into); err != nil {
		return fmt.Errorf("%s answered %s with something that is not Coder's", c.Deployment, path)
	}
	return nil
}

// BuildInfo is the deployment's version.
func (c *Client) BuildInfo(ctx context.Context) (string, error) {
	var b struct {
		Version string `json:"version"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/buildinfo", nil, &b); err != nil {
		return "", err
	}
	if b.Version == "" {
		return "", failure(Unreachable, "%s does not answer as a Coder deployment.", c.Deployment)
	}
	return b.Version, nil
}

// Identity is the Coder user a credential is for.
type Identity struct {
	UserID   string   `json:"id"`
	Username string   `json:"username"`
	Name     string   `json:"name"`
	OrgIDs   []string `json:"organization_ids"`
}

// Me is the credential's user.
func (c *Client) Me(ctx context.Context) (Identity, error) {
	var me Identity
	if err := c.do(ctx, http.MethodGet, "/api/v2/users/me", nil, &me); err != nil {
		return Identity{}, err
	}
	if me.UserID == "" {
		return Identity{}, fmt.Errorf("%s gave no user for the credential", c.Deployment)
	}
	return me, nil
}

// APIKey is what Coder says of the credential's own key.
type APIKey struct {
	ID        string    `json:"id"`
	LoginType string    `json:"login_type"`
	Scope     string    `json:"scope"`
	Scopes    []string  `json:"scopes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// keyID is the ID part of a Coder API key, "<id>-<secret>".
func keyID(token string) string {
	id, _, ok := strings.Cut(token, "-")
	if !ok {
		return ""
	}
	return id
}

// Key is the credential's own key, when its scopes let it read it.
func (c *Client) Key(ctx context.Context) (APIKey, error) {
	id := keyID(c.Token)
	if id == "" {
		return APIKey{}, errors.New("the token is not a Coder API key")
	}
	var k APIKey
	err := c.do(ctx, http.MethodGet, "/api/v2/users/me/keys/"+url.PathEscape(id), nil, &k)
	return k, err
}

// DeleteKey revokes the credential's own key.
func (c *Client) DeleteKey(ctx context.Context) error {
	id := keyID(c.Token)
	if id == "" {
		return errors.New("the token is not a Coder API key")
	}
	return c.do(ctx, http.MethodDelete, "/api/v2/users/me/keys/"+url.PathEscape(id), nil, nil)
}

type authObject struct {
	ResourceType   string `json:"resource_type"`
	ResourceID     string `json:"resource_id,omitempty"`
	OwnerID        string `json:"owner_id,omitempty"`
	OrganizationID string `json:"organization_id,omitempty"`
}

type authCheck struct {
	Object authObject `json:"object"`
	Action string     `json:"action"`
}

// broadCheck is a check no scope set of ours passes: an unscoped key may make another key, a
// scoped one may not (#9828: a scoped token could not make a coder:all one).
const broadCheck = "broad"

// AuthCheck is POST /api/v2/authcheck for the user's workspaces, in one batch: the
// capabilities the credential has, and whether it is unscoped.
func (c *Client) AuthCheck(ctx context.Context, me *Identity, create bool) (caps []string, broad bool, err error) {
	// Coder's RBAC keeps workspaces in an organization: a check without one is refused even
	// for the owner (seen on v2.39.7, #9829). The account's first organization is the one.
	if len(me.OrgIDs) == 0 {
		return nil, false, failure(NeedsPermission, "%s is in no organization on %s, so it can't use workspaces.", me.Username, c.Deployment)
	}
	ws := authObject{ResourceType: "workspace", OwnerID: me.UserID, OrganizationID: me.OrgIDs[0]}
	checks := map[string]authCheck{
		CanList:    {ws, "read"},
		CanStart:   {ws, "start"},
		CanStop:    {ws, "stop"},
		CanSSH:     {ws, "ssh"},
		broadCheck: {authObject{ResourceType: "api_key", OwnerID: me.UserID}, "create"},
	}
	if create {
		checks[CanCreate] = authCheck{ws, "create"}
	}
	var answer map[string]bool
	if err := c.do(ctx, http.MethodPost, "/api/v2/authcheck", map[string]any{"checks": checks}, &answer); err != nil {
		return nil, false, err
	}
	for _, name := range []string{CanList, CanStart, CanStop, CanSSH, CanCreate} {
		if answer[name] {
			caps = append(caps, name)
		}
	}
	return caps, answer[broadCheck], nil
}

// Checked is a credential that the deployment took: whose it is and what it may do.
type Checked struct {
	Identity
	Method       string
	Scopes       []string
	Capabilities []string
	ExpiresAt    time.Time
	CheckedAt    time.Time
}

// Check asks the deployment who token is for, what it may do and when it ends. A token
// given as method token must be scoped (an unscoped one, such as Coder v2.39.7's token page
// makes, is refused: the person gives it as a session token if they choose to). Without
// list, start, stop and ssh (and create, when asked), it is refused with needs_permission.
func Check(ctx context.Context, h *http.Client, deployment, token, method string, create bool, now time.Time) (Checked, error) {
	c := &Client{Deployment: deployment, Token: token, HTTP: h}
	me, err := c.Me(ctx)
	if err != nil {
		switch status(err) {
		case http.StatusUnauthorized:
			return Checked{}, failure(Disconnected, "%s refused that token: it is wrong, expired or revoked. Make a new one.", deployment)
		case 0:
			return Checked{}, err
		}
		return Checked{}, failure(ScopeMissing, "%s did not let that token read its account (%d): give it user:read.", deployment, status(err))
	}
	out := Checked{Identity: me, Method: method, CheckedAt: now}
	if key, err := c.Key(ctx); err == nil {
		out.Scopes = key.Scopes
		if len(out.Scopes) == 0 && key.Scope != "" {
			out.Scopes = []string{key.Scope}
		}
		if !key.ExpiresAt.IsZero() {
			out.ExpiresAt = key.ExpiresAt.UTC()
		}
	}
	caps, broad, err := c.AuthCheck(ctx, &me, create)
	if err != nil {
		if code := (*Failure)(nil); asFailure(err, &code) {
			return Checked{}, err
		}
		if status(err) == http.StatusUnauthorized {
			return Checked{}, failure(Disconnected, "%s refused that token.", deployment)
		}
		return Checked{}, err
	}
	out.Capabilities = caps
	if broad && len(out.Scopes) == 0 {
		out.Scopes = []string{"all"}
	}
	if method == MethodToken && broad {
		return Checked{}, failure(ScopeMissing,
			"That token is unscoped: it has all of your Coder account's permissions. Make a scoped one with the command shown, or give it as a session token.")
	}
	var missing []string
	need := []string{CanList, CanStart, CanStop, CanSSH}
	if create {
		need = append(need, CanCreate)
	}
	for _, n := range need {
		if !contains(caps, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return Checked{}, failure(NeedsPermission, "%s does not let %s %s workspaces with that credential: give it %s.",
			deployment, me.Username, strings.Join(missing, ", "), strings.Join(Scopes(create), " "))
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
