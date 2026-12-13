package connections

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/oauthhttp"
	"golang.org/x/oauth2"
)

// Linear is the second provider (#1343).
const Linear = "linear"

// The Agents OAuth app on Linear (#1343, made by Alex 2026-10-19). A public client: the
// authorization code with PKCE needs no client secret, at sign-in or at refresh, so there is
// none. The client ID is public.
const (
	LinearClientID = "dd741b1ff5ea16fcec75b61d86a19b6f"
	// HandBackURL is the static page that holds nothing (#1335, S1 Q1c option 4): it sends the
	// code and the state back to the client that opened the browser. deploy/site/oauth. On
	// oauth.agentloops.dev, not the apex, which is the promotional site (#3042).
	HandBackURL = "https://oauth.agentloops.dev/oauth/callback"
	// LinearScopes: read and write issues, folders and cycles; comment as the person.
	LinearScopes = "read,write"
)

// CodeFlow is the authorization code grant with PKCE (RFC 7636) for a public client, and its
// refresh. The host makes the verifier and keeps it; a client is given only the address to
// open, and gives back the code. So a code that someone else catches is of no use to them.
type CodeFlow struct {
	ClientID    string
	RedirectURI string
	Scopes      string
	// Authorize is the provider's page where the person approves; Token is where a code or a
	// refresh token is spent; API is the provider's GraphQL endpoint, for the account. A test
	// gives a fake of each.
	Authorize, Token, API string
	// Name is the provider in words, for errors: "Linear".
	Name string
	HTTP *http.Client
	Now  func() time.Time
	// ClientSecret is sent with a code and a refresh by a provider that has no public
	// clients (Atlassian, #3304); empty for Linear. It is the host's, never a client's.
	ClientSecret string
	// JSON sends the token requests as a JSON body, as Atlassian's documents ask.
	JSON bool
	// Extra goes in the authorize address too: Atlassian's audience.
	Extra url.Values
	// Who reads the account and the site the token reaches; nil is Linear's (Account).
	Who func(ctx context.Context, access string) (Account, error)
}

// Account is who a code flow's token is for, and what it reaches: the workspace (a Linear
// workspace, an Atlassian site's name), and for Atlassian the site's address and its cloud id.
type Account struct {
	Login, Workspace, URL, Resource string
}

// Whose is the account the token is for, by the provider's own reading.
func (f *CodeFlow) Whose(ctx context.Context, access string) (Account, error) {
	if f.Who != nil {
		return f.Who(ctx, access)
	}
	login, workspace, err := f.Account(ctx, access)
	return Account{Login: login, Workspace: workspace}, err
}

// NewLinearFlow is the flow for the Agents app on linear.app.
func NewLinearFlow() *CodeFlow {
	return &CodeFlow{ClientID: LinearClientID, RedirectURI: HandBackURL, Scopes: LinearScopes,
		Authorize: "https://linear.app/oauth/authorize", Token: "https://api.linear.app/oauth/token",
		API: "https://api.linear.app/graphql", Name: "Linear", HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// PKCE is one sign-in's secrets. Verifier stays on the host. State goes out in the address
// and comes back with the code; it is checked before the code is spent.
type PKCE struct {
	Verifier, Challenge, State string
}

// NewPKCE makes a verifier (32 random bytes), its S256 challenge, and a state. For a sign-in
// from the web page, origin is the page's origin: the state carries it after a dot, so the
// hand-back page sends the code to that origin only (by postMessage). With no origin, the
// hand-back page sends it to agents://oauth/callback, for the Mac and the Remote.
func NewPKCE(origin string) (PKCE, error) {
	n := make([]byte, 16)
	if _, err := rand.Read(n); err != nil {
		return PKCE{}, err
	}
	p := PKCE{Verifier: oauth2.GenerateVerifier(), State: hex.EncodeToString(n)}
	p.Challenge = oauth2.S256ChallengeFromVerifier(p.Verifier)
	if origin != "" {
		o, err := CleanOrigin(origin)
		if err != nil {
			return PKCE{}, err
		}
		p.State += "." + base64.RawURLEncoding.EncodeToString([]byte(o))
	}
	return p, nil
}

// CleanOrigin is a web page's origin, scheme://host[:port], or an error when it is not one.
func CleanOrigin(origin string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the page's origin is not an http or https origin")
	}
	return u.Scheme + "://" + u.Host, nil
}

// AuthorizeURL is the address the person opens to approve.
func (f *CodeFlow) AuthorizeURL(p PKCE) string {
	q := url.Values{"client_id": {f.ClientID}, "redirect_uri": {f.RedirectURI}, "response_type": {"code"},
		"scope": {f.Scopes}, "state": {p.State}, "code_challenge": {p.Challenge},
		"code_challenge_method": {"S256"}, "prompt": {"consent"}}
	for k, v := range f.Extra {
		q[k] = v
	}
	return f.Authorize + "?" + q.Encode()
}

func (f *CodeFlow) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *CodeFlow) oauthConfig() oauth2.Config {
	return oauth2.Config{ClientID: f.ClientID, ClientSecret: f.ClientSecret, RedirectURL: f.RedirectURI,
		Endpoint: oauth2.Endpoint{TokenURL: f.Token, AuthStyle: oauth2.AuthStyleInParams}}
}

// Exchange spends the code, with the verifier, for a pair of tokens.
func (f *CodeFlow) Exchange(ctx context.Context, code, verifier string) (Token, error) {
	var response oauthhttp.Response
	config := f.oauthConfig()
	tok, err := config.Exchange(oauthhttp.Context(ctx, f.HTTP, &response, f.JSON, false), code, oauth2.VerifierOption(verifier))
	return f.token(ctx, tok, err, response.Status, false)
}

// Refresh spends the refresh token for a new pair: Linear's and Atlassian's refresh tokens rotate.
func (f *CodeFlow) Refresh(ctx context.Context, refresh string) (Token, error) {
	var response oauthhttp.Response
	config := f.oauthConfig()
	ctx = oauthhttp.Context(ctx, f.HTTP, &response, f.JSON, false)
	tok, err := config.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
	return f.token(ctx, tok, err, response.Status, true)
}

func (f *CodeFlow) token(ctx context.Context, tok *oauth2.Token, err error, status int, refresh bool) (Token, error) {
	var rejected *oauth2.RetrieveError
	if errors.As(err, &rejected) && rejected.ErrorCode != "" {
		if refresh {
			switch rejected.ErrorCode {
			case "invalid_grant", "unauthorized_client", "invalid_client":
				return Token{}, ErrRefused
			}
		}
		return Token{}, &Failure{Name: f.Name, Code: rejected.ErrorCode, Words: rejected.ErrorDescription}
	}
	if status == 0 {
		if ctx.Err() != nil {
			return Token{}, ctx.Err()
		}
		return Token{}, fmt.Errorf("%s could not be reached", f.Name)
	}
	if status != http.StatusOK {
		return Token{}, fmt.Errorf("%s answered %d", f.Name, status)
	}
	if err != nil {
		return Token{}, fmt.Errorf("%s gave no token", f.Name)
	}
	// A rotating connection expects a fresh refresh token in the reply.
	rotated, _ := tok.Extra("refresh_token").(string)
	t := Token{Access: tok.AccessToken, Refresh: rotated}
	if tok.ExpiresIn > 0 {
		t.AccessExpiresAt = f.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return t, nil
}

// Account is who the token is for, and the workspace it reaches: Linear's viewer and
// organization.
func (f *CodeFlow) Account(ctx context.Context, access string) (login, workspace string, err error) {
	body := `{"query":"{ viewer { name email } organization { name } }"}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.API, strings.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("the request to %s could not be made", f.Name)
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.HTTP.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("%s could not be reached", f.Name)
	}
	defer res.Body.Close()
	var a struct {
		Data struct {
			Viewer struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"viewer"`
			Organization struct {
				Name string `json:"name"`
			} `json:"organization"`
		} `json:"data"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&a) != nil {
		return "", "", fmt.Errorf("%s answered %d for the account", f.Name, res.StatusCode)
	}
	login = a.Data.Viewer.Name
	if login == "" {
		login = a.Data.Viewer.Email
	}
	if login == "" {
		return "", "", fmt.Errorf("%s gave no account", f.Name)
	}
	return login, a.Data.Organization.Name, nil
}
