package mcpcatalog

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// Signing in to a person's MCP server as the MCP authorization spec has it, the app as the
// OAuth client (MCPOAuth, #306): protected-resource metadata (RFC 9728), the authorization
// server's (RFC 8414 or OpenID discovery), dynamic registration (RFC 7591) or the person's
// own client, then the authorization code with PKCE S256 and the resource (RFC 8707),
// exchanged for tokens and refreshed before an agent starts. Only outcomes are logged, by
// the caller, in words: never a URL, a code, a client secret or a token.

// OAuthFailure is a sign-in that did not go through.
type OAuthFailure struct {
	Kind string // noMetadata, resourceMismatch, issuerMismatch, noPKCE, needsClient, refused, invalidGrant, malformed, unreachable
	Why  string // a refusal's own words, or the issuer for needsClient
}

func (f *OAuthFailure) Error() string { return f.Kind }

// Sentence is the failure for the person; never a URL or a token.
func (f *OAuthFailure) Sentence() string {
	switch f.Kind {
	case "noMetadata":
		return "This server doesn't say how to sign in to it."
	case "resourceMismatch":
		return "This server's sign-in describes a different server, so the app won't use it."
	case "noPKCE":
		return "This server's sign-in doesn't offer PKCE, which the app needs to sign in safely."
	case "issuerMismatch":
		return "This server's sign-in names a different issuer from the one it was found at, so the app won't use it."
	case "needsClient":
		return "This server's sign-in doesn't let apps register themselves. Give it a client ID you registered with it."
	case "refused":
		if f.Why == "" {
			return "The sign-in was refused."
		}
		return "The sign-in was refused: " + f.Why
	case "invalidGrant":
		return "The sign-in has ended. Sign in again."
	case "malformed":
		return "The sign-in answered with something the app couldn't read."
	}
	return "The sign-in couldn't be reached."
}

// LogWord is the failure in one word, for the log.
func (f *OAuthFailure) LogWord() string {
	switch f.Kind {
	case "noMetadata":
		return "no metadata"
	case "resourceMismatch":
		return "resource mismatch"
	case "noPKCE":
		return "no PKCE"
	case "issuerMismatch":
		return "issuer mismatch"
	case "needsClient":
		return "needs a client"
	case "invalidGrant":
		return "invalid grant"
	}
	return f.Kind
}

func oauthFailure(kind string) *OAuthFailure { return &OAuthFailure{Kind: kind} }

// AuthorizationServer is RFC 8414's document, as much as signing in needs.
type AuthorizationServer struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorizationEndpoint"`
	TokenEndpoint         string   `json:"tokenEndpoint"`
	RegistrationEndpoint  *string  `json:"registrationEndpoint,omitempty"`
	RevocationEndpoint    *string  `json:"revocationEndpoint,omitempty"`
	CodeChallengeMethods  []string `json:"codeChallengeMethods,omitempty"`
	Scopes                []string `json:"scopes,omitempty"`
}

// Client is the app as a client of the authorization server: registered for one sign-in,
// or given by the person.
type Client struct {
	ID     string  `json:"id"`
	Secret *string `json:"secret,omitempty"`
	// AuthMethod client_secret_basic sends the secret as Basic; anything else, in the form.
	AuthMethod *string `json:"authMethod,omitempty"`
}

// Tokens is what a token endpoint answers.
type Tokens struct {
	Access, Refresh string
	ExpiresIn       *int
}

// Plan is where a sign-in goes, found before the browser opens.
type Plan struct {
	Resource string
	Server   AuthorizationServer
	Scopes   []string
}

// OAuth is the HTTP the sign-in speaks.
type OAuth struct{ Client *http.Client }

// Canonical is the server's address as a resource: scheme and host in lower case, no
// fragment, no default port, the path as written.
func Canonical(server string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	u.Scheme = scheme
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		port = ""
	}
	u.Host = host
	if port != "" {
		u.Host = host + ":" + port
	}
	u.Fragment = ""
	return u.String(), true
}

func origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// resourceMetadataURLs is where RFC 9728's document may be, in order.
func resourceMetadataURLs(server string, named string) []string {
	if named != "" {
		return []string{named}
	}
	u, err := url.Parse(server)
	if err != nil || u.Host == "" {
		return nil
	}
	var out []string
	if p := u.Path; p != "" && p != "/" {
		out = append(out, origin(u)+"/.well-known/oauth-protected-resource"+p)
	}
	return append(out, origin(u)+"/.well-known/oauth-protected-resource")
}

// authorizationServerMetadataURLs is where an issuer's metadata may be, in the MCP spec's
// order.
func authorizationServerMetadataURLs(issuer string) []string {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return nil
	}
	o, p := origin(u), strings.TrimRight(u.Path, "/")
	if p == "" {
		return []string{o + "/.well-known/oauth-authorization-server", o + "/.well-known/openid-configuration"}
	}
	return []string{o + "/.well-known/oauth-authorization-server" + p, o + "/.well-known/openid-configuration" + p,
		o + p + "/.well-known/openid-configuration"}
}

// ResourceMetadata is the resource_metadata parameter from a Bearer challenge.
func ResourceMetadata(header string) string {
	challenges, _ := oauthex.ParseWWWAuthenticate([]string{header})
	for _, challenge := range challenges {
		if metadata := challenge.Params["resource_metadata"]; challenge.Scheme == "bearer" && metadata != "" {
			return metadata
		}
	}
	return ""
}

// Discover finds where to sign in. A server with no protected-resource metadata is taken to
// be its own authorization server.
func (o OAuth) Discover(ctx context.Context, server, resourceMetadata string) (Plan, error) {
	resource, ok := Canonical(server)
	if !ok {
		return Plan{}, oauthFailure("noMetadata")
	}
	protected, named, err := o.protectedResource(ctx, resource, resourceMetadata)
	if err != nil {
		return Plan{}, err
	}
	issuers := protected.AuthorizationServers
	if len(issuers) == 0 {
		u, _ := url.Parse(resource)
		issuers = []string{origin(u)}
	}
	for _, issuer := range issuers {
		for _, metadataURL := range authorizationServerMetadataURLs(issuer) {
			found, err := o.authorizationServer(ctx, metadataURL, issuer)
			if err != nil {
				return Plan{}, err
			}
			if found == nil {
				continue
			}
			scopes := protected.ScopesSupported
			if len(scopes) > 0 && slices.Contains(found.ScopesSupported, "offline_access") && !slices.Contains(scopes, "offline_access") {
				scopes = append(scopes, "offline_access")
			}
			return Plan{Resource: named, Scopes: scopes, Server: AuthorizationServer{
				Issuer: found.Issuer, AuthorizationEndpoint: found.AuthorizationEndpoint, TokenEndpoint: found.TokenEndpoint,
				RegistrationEndpoint: optionalString(found.RegistrationEndpoint), RevocationEndpoint: optionalString(found.RevocationEndpoint),
				CodeChallengeMethods: found.CodeChallengeMethodsSupported, Scopes: found.ScopesSupported,
			}}, nil
		}
	}
	return Plan{}, oauthFailure("noMetadata")
}

func (o OAuth) protectedResource(ctx context.Context, resource, metadataURL string) (*oauthex.ProtectedResourceMetadata, string, error) {
	for _, candidate := range resourceMetadataURLs(resource, metadataURL) {
		named := resource
		metadata, err := discoverMetadata(ctx, o, candidate, resource, oauthex.GetProtectedResourceMetadata, func(fields map[string]json.RawMessage) error {
			value := metadataString(fields, "resource")
			if value != "" {
				if !resourceMatches(resource, value) {
					return oauthFailure("resourceMismatch")
				}
				named, _ = Canonical(value)
			}
			// Pass the already checked identifier in the exact form the SDK requires.
			fields["resource"], _ = json.Marshal(resource)
			return nil
		})
		if err != nil {
			return nil, "", err
		}
		if metadata != nil {
			return metadata, named, nil
		}
	}
	return &oauthex.ProtectedResourceMetadata{}, resource, nil
}

// resourceMatches says whether the metadata's resource covers the server's own.
func resourceMatches(resource, named string) bool {
	mine, _ := url.Parse(resource)
	theirsText, _ := Canonical(named)
	theirs, err := url.Parse(theirsText)
	return err == nil && theirsText != "" && mine.Scheme == theirs.Scheme && mine.Host == theirs.Host &&
		strings.HasPrefix(mine.Path, strings.TrimSuffix(theirs.Path, "/"))
}

func (o OAuth) authorizationServer(ctx context.Context, metadataURL, issuer string) (*oauthex.AuthServerMeta, error) {
	return discoverMetadata(ctx, o, metadataURL, issuer, oauthex.GetAuthServerMeta, func(fields map[string]json.RawMessage) error {
		if metadataString(fields, "authorization_endpoint") == "" || metadataString(fields, "token_endpoint") == "" {
			return errMissingMetadata
		}
		// The SDK allows a trailing-slash difference. Stored clients require an exact issuer.
		if metadataString(fields, "issuer") != issuer {
			return oauthFailure("issuerMismatch")
		}
		var methods []string
		_ = json.Unmarshal(fields["code_challenge_methods_supported"], &methods)
		if !slices.Contains(methods, "S256") {
			return oauthFailure("noPKCE")
		}
		return nil
	})
}

func metadataString(fields map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(fields[key], &value)
	return value
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

var errMissingMetadata = errors.New("missing OAuth metadata")

// discoverMetadata adapts older providers' responses to the SDK's metadata reader
// and preserves the caller's failure kinds. The SDK still validates the endpoints.
func discoverMetadata[T any](ctx context.Context, o OAuth, metadataURL, expected string,
	discover func(context.Context, string, string, *http.Client) (*T, error), check func(map[string]json.RawMessage) error,
) (*T, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var responseErr error
	client := o.withTransport(func(transport http.RoundTripper, req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.Header.Set("Accept", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		resp, err := transport.RoundTrip(req)
		if err != nil {
			responseErr = oauthFailure("unreachable")
			return nil, err
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
			return resp, nil
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			responseErr = errMissingMetadata
			return nil, responseErr
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			responseErr = oauthFailure("unreachable")
			return nil, err
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) != nil || fields == nil {
			responseErr = errMissingMetadata
			return nil, responseErr
		}
		if err := check(fields); err != nil {
			responseErr = err
			return nil, err
		}
		data, err = json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		resp.StatusCode = http.StatusOK
		resp.Header.Set("Content-Type", "application/json")
		resp.Body = io.NopCloser(bytes.NewReader(data))
		resp.ContentLength = int64(len(data))
		return resp, nil
	})
	metadata, err := discover(ctx, metadataURL, expected, client)
	if errors.Is(responseErr, errMissingMetadata) {
		return nil, nil
	}
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return nil, ctx.Err()
		case responseErr != nil:
			return nil, responseErr
		default:
			return nil, oauthFailure("noMetadata")
		}
	}
	return metadata, nil
}

// RandomToken generates an opaque state for the loopback callback.
func RandomToken() string { return oauth2.GenerateVerifier() }

// Register is RFC 7591, as a public client of the loopback redirect.
func (o OAuth) Register(ctx context.Context, endpoint, redirect string) (Client, error) {
	if _, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil); err != nil {
		return Client{}, oauthFailure("malformed")
	}
	var responseErr error
	client := o.withTransport(func(transport http.RoundTripper, req *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			resp.StatusCode = http.StatusCreated
		case resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "":
			// The HTTP client applies its redirect policy.
		default:
			defer resp.Body.Close()
			data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if err != nil {
				return nil, err
			}
			responseErr = refusal(data)
			return nil, responseErr
		}
		return resp, nil
	})
	answer, err := oauthex.RegisterClient(ctx, endpoint, &oauthex.ClientRegistrationMetadata{
		ClientName: "Agent Loops", RedirectURIs: []string{redirect}, GrantTypes: []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"}, TokenEndpointAuthMethod: "none",
	}, client)
	if err != nil {
		var unreachable *url.Error
		switch {
		case errors.Is(err, context.Canceled):
			return Client{}, context.Canceled
		case responseErr != nil:
			return Client{}, responseErr
		case errors.As(err, &unreachable):
			return Client{}, oauthFailure("unreachable")
		default:
			return Client{}, oauthFailure("malformed")
		}
	}
	return Client{ID: answer.ClientID, Secret: optionalString(answer.ClientSecret), AuthMethod: optionalString(answer.TokenEndpointAuthMethod)}, nil
}

// AuthorizationURL is the page the person signs in on.
func AuthorizationURL(p Plan, c Client, redirect, state, verifier string) (string, bool) { //nolint:gocritic // hugeParam: exported, and internal/agentsd (#9334's lane) calls it with values
	u, err := url.Parse(p.Server.AuthorizationEndpoint)
	if err != nil {
		return "", false
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.ID)
	q.Set("redirect_uri", redirect)
	q.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	q.Set("resource", p.Resource)
	if len(p.Scopes) > 0 {
		q.Set("scope", strings.Join(p.Scopes, " "))
	}
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return u.String(), true
}

// Exchange is the code for tokens, with PKCE's verifier and the resource.
func (o OAuth) Exchange(ctx context.Context, code, verifier, redirect string, c Client, p Plan) (Tokens, error) { //nolint:gocritic // hugeParam: exported, and internal/agentsd (#9334's lane) calls it with values
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := o.withTransport(func(transport http.RoundTripper, req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.Header.Set("Accept", "application/json")
		resp, err := transport.RoundTrip(req)
		if err == nil && !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json") {
			// Some providers omit the media type for a form-encoded token response.
			resp.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return resp, err
	})
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	config := oauth2.Config{
		ClientID: c.ID, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{TokenURL: p.Server.TokenEndpoint, AuthStyle: oauth2.AuthStyleInParams},
	}
	if c.Secret != nil {
		config.ClientSecret = *c.Secret
		if c.AuthMethod != nil && *c.AuthMethod == "client_secret_basic" {
			config.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
		}
	}
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", p.Resource))
	if err != nil {
		var refused *oauth2.RetrieveError
		var unreachable *url.Error
		switch {
		case errors.Is(err, context.Canceled):
			return Tokens{}, context.Canceled
		case errors.As(err, &refused):
			return Tokens{}, refusal(refused.Body)
		case errors.As(err, &unreachable):
			return Tokens{}, oauthFailure("unreachable")
		default:
			return Tokens{}, oauthFailure("malformed")
		}
	}
	result := Tokens{Access: token.AccessToken, Refresh: token.RefreshToken}
	switch expires := token.Extra("expires_in").(type) {
	case float64:
		seconds := int(expires)
		result.ExpiresIn = &seconds
	case int64:
		seconds := int(expires)
		result.ExpiresIn = &seconds
	case string:
		if seconds, err := strconv.Atoi(expires); err == nil {
			result.ExpiresIn = &seconds
		}
	default:
		if token.ExpiresIn != 0 {
			seconds := int(token.ExpiresIn)
			result.ExpiresIn = &seconds
		}
	}
	return result, nil
}

// Refresh is a refresh token for fresh tokens; invalidGrant when it is no longer taken.
func (o OAuth) Refresh(ctx context.Context, refresh, tokenEndpoint string, c Client, resource string) (Tokens, error) {
	return o.token(ctx, tokenEndpoint, c, [][2]string{{"grant_type", "refresh_token"}, {"refresh_token", refresh},
		{"resource", resource}})
}

// Revoke is best effort: a sign-out forgets the grant whatever it answers.
func (o OAuth) Revoke(ctx context.Context, token, endpoint string, c Client) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if req, err := formRequest(ctx, endpoint, c, [][2]string{{"token", token}}); err == nil {
		_, _, _, _ = o.send(req) // best effort, as above
	}
}

func (o OAuth) token(ctx context.Context, endpoint string, c Client, form [][2]string) (Tokens, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := formRequest(ctx, endpoint, c, form)
	if err != nil {
		return Tokens{}, oauthFailure("malformed")
	}
	data, status, kind, err := o.send(req)
	if err != nil {
		return Tokens{}, err
	}
	if status < 200 || status >= 300 {
		return Tokens{}, refusal(data)
	}
	j := map[string]any{}
	if !strings.Contains(strings.ToLower(kind), "json") || json.Unmarshal(data, &j) != nil {
		j = formJSON(data)
	}
	// GitHub answers an error with a 200.
	if _, ok := j["error"].(string); ok {
		return Tokens{}, refusal(data)
	}
	access, _ := j["access_token"].(string)
	if access == "" {
		return Tokens{}, oauthFailure("malformed")
	}
	t := Tokens{Access: access}
	t.Refresh, _ = j["refresh_token"].(string)
	switch e := j["expires_in"].(type) {
	case float64:
		n := int(e)
		t.ExpiresIn = &n
	case string:
		if n, err := strconv.Atoi(e); err == nil {
			t.ExpiresIn = &n
		}
	}
	return t, nil
}

func formRequest(ctx context.Context, endpoint string, c Client, form [][2]string) (*http.Request, error) {
	fields := url.Values{}
	order := []string{}
	add := func(k, v string) { fields.Add(k, v); order = append(order, k) }
	for _, f := range form {
		add(f[0], f[1])
	}
	basic := ""
	if c.Secret != nil && c.AuthMethod != nil && *c.AuthMethod == "client_secret_basic" {
		pair := url.QueryEscape(c.ID) + ":" + url.QueryEscape(*c.Secret)
		basic = "Basic " + base64.StdEncoding.EncodeToString([]byte(pair))
	} else {
		add("client_id", c.ID)
		if c.Secret != nil {
			add("client_secret", *c.Secret)
		}
	}
	parts := make([]string, 0, len(order))
	for _, k := range order {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(fields.Get(k)))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(strings.Join(parts, "&")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic != "" {
		req.Header.Set("Authorization", basic)
	}
	return req, nil
}

// formJSON is a=1&b=2 as JSON, for a token endpoint that answers in a form.
func formJSON(data []byte) map[string]any {
	out := map[string]any{}
	q, err := url.ParseQuery(string(data))
	if err != nil {
		return out
	}
	for k, v := range q {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

func refusal(data []byte) error {
	j := map[string]any{}
	if json.Unmarshal(data, &j) != nil {
		j = formJSON(data)
	}
	code, _ := j["error"].(string)
	words, _ := j["error_description"].(string)
	return oauthRefusal(code, words)
}

func oauthRefusal(code, words string) error {
	if code == "invalid_grant" {
		return oauthFailure("invalidGrant")
	}
	if words == "" {
		words = code
	}
	if len(words) > 200 {
		words = words[:200]
	}
	return &OAuthFailure{Kind: "refused", Why: words}
}

func (o OAuth) httpClient() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return http.DefaultClient
}

func (o OAuth) withTransport(wrap func(http.RoundTripper, *http.Request) (*http.Response, error)) *http.Client {
	client := *o.httpClient()
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = oauthTransport(func(req *http.Request) (*http.Response, error) {
		return wrap(transport, req)
	})
	return &client
}

func (o OAuth) send(req *http.Request) ([]byte, int, string, error) {
	client := o.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, 0, "", err
		}
		return nil, 0, "", oauthFailure("unreachable")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, "", oauthFailure("unreachable")
	}
	return data, resp.StatusCode, resp.Header.Get("Content-Type"), nil
}
