package coderconnect

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Metadata is the deployment's OAuth server (RFC 8414), when its admin turned it on.
type Metadata struct {
	Issuer        string   `json:"issuer"`
	Authorize     string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	Revoke        string   `json:"revocation_endpoint"`
	Register      string   `json:"registration_endpoint"`
	Scopes        []string `json:"scopes_supported"`
	Challenges    []string `json:"code_challenge_methods_supported"`
	GrantTypes    []string `json:"grant_types_supported"`
	ResponseTypes []string `json:"response_types_supported"`
}

// OAuthMetadata reads /.well-known/oauth-authorization-server and checks that each endpoint
// is on the deployment and that it takes PKCE S256.
func (c *Client) OAuthMetadata(ctx context.Context) (Metadata, error) {
	var m Metadata
	if err := c.do(ctx, http.MethodGet, "/.well-known/oauth-authorization-server", nil, &m); err != nil {
		return Metadata{}, err
	}
	if m.Authorize == "" || m.Token == "" {
		return Metadata{}, failure(NeedsPermission, "%s has no OAuth sign-in.", c.Deployment)
	}
	for _, e := range []string{m.Issuer, m.Authorize, m.Token, m.Revoke, m.Register} {
		if e != "" && !sameOrigin(c.Deployment, e) {
			return Metadata{}, failure(NeedsPermission, "%s's OAuth server is at another address (%s), so Dragon Rider does not use it.", c.Deployment, e)
		}
	}
	if len(m.Challenges) > 0 && !slices.Contains(m.Challenges, "S256") {
		return Metadata{}, failure(NeedsPermission, "%s's OAuth server does not take PKCE S256.", c.Deployment)
	}
	return m, nil
}

// TokenScopes is GET /api/v2/auth/scopes: the scopes a token may have. A deployment with
// no scoped tokens answers 404.
func (c *Client) TokenScopes(ctx context.Context) ([]string, error) {
	var s struct {
		External []string `json:"external"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/auth/scopes", nil, &s); err != nil {
		return nil, err
	}
	return s.External, nil
}

func missingScopes(have, want []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}

// TokenCommand is the Coder CLI command that makes the scoped token (#9828: v2.39.7's token
// page makes only unscoped tokens, so the person is not sent there for one).
func TokenCommand(deployment string, create bool) string {
	scopes := Scopes(create)
	parts := make([]string, 0, 2+len(scopes))
	parts = append(parts, "coder login "+deployment+" &&", "coder tokens create --name dragon-rider --lifetime 168h")
	for _, s := range scopes {
		parts = append(parts, "--scope "+s)
	}
	return strings.Join(parts, " ")
}

// Discover reads the deployment's ways to connect, in the order to offer them: Coder OAuth,
// a scoped token, a session token (a compatibility option), and the Coder CLI here.
func Discover(ctx context.Context, h *http.Client, raw string, create bool) (wire.ProviderDiscovered, error) {
	deployment, err := Normalize(raw)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	c := &Client{Deployment: deployment, HTTP: h}
	version, err := c.BuildInfo(ctx)
	if err != nil {
		if f := (*Failure)(nil); asFailure(err, &f) {
			return wire.ProviderDiscovered{}, f
		}
		return wire.ProviderDiscovered{}, failure(Unreachable, "%s does not answer as a Coder deployment.", deployment)
	}
	scopes := Scopes(create)
	out := wire.ProviderDiscovered{Deployment: deployment, Version: &version}
	out.Methods = append(out.Methods, oauthMethod(ctx, c, scopes),
		tokenMethod(ctx, c, scopes, create),
		wire.ProviderConnectMethod{Method: MethodSession, Available: true, Page: new(deployment + "/settings/tokens"),
			Reason: new("A session token, or one made on Coder's token page, has all of your Coder account's permissions until it expires. Use it only when a scoped token or a sign-in can't be had.")},
		cliMethod(deployment))
	return out, nil
}

func oauthMethod(ctx context.Context, c *Client, scopes []string) wire.ProviderConnectMethod {
	m := wire.ProviderConnectMethod{Method: MethodOAuth, Scopes: scopes, Callback: new(connections.HandBackURL),
		Page: new(c.Deployment + "/deployment/oauth2-provider/apps")}
	meta, err := c.OAuthMetadata(ctx)
	if err != nil {
		words := "An admin must start the deployment with --oauth2-provider-enable, then register an OAuth app with the callback " +
			connections.HandBackURL + ", or turn on dynamic client registration."
		if f := (*Failure)(nil); asFailure(err, &f) && status(err) == 0 {
			words = f.Words
		}
		m.Reason = &words
		return m
	}
	if len(meta.Scopes) > 0 {
		if missing := missingScopes(meta.Scopes, scopes); len(missing) > 0 {
			m.Reason = new("This deployment's OAuth server can't give " + strings.Join(missing, ", ") + ": use a scoped token.")
			return m
		}
	}
	m.Available = true
	words := "Give the client ID and secret of the OAuth app an admin registered with the callback " + connections.HandBackURL + "."
	if meta.Register != "" {
		words += " With none, Dragon Rider registers its own app, when an admin has turned on dynamic client registration."
	}
	m.Reason = &words
	return m
}

func tokenMethod(ctx context.Context, c *Client, scopes []string, create bool) wire.ProviderConnectMethod {
	m := wire.ProviderConnectMethod{Method: MethodToken, Scopes: scopes, Command: new(TokenCommand(c.Deployment, create))}
	have, err := c.TokenScopes(ctx)
	switch {
	case err != nil:
		m.Reason = new("This Coder version has no scoped tokens: update it, sign in with Coder, or give a session token.")
	case len(missingScopes(have, scopes)) > 0:
		m.Reason = new("This deployment's tokens can't have " + strings.Join(missingScopes(have, scopes), ", ") + ".")
	default:
		m.Available = true
		m.Reason = new("Run the command with the Coder CLI and give the token it prints. It ends in 7 days, the most Coder gives an owner's token unless an admin changes it.")
	}
	return m
}

func cliMethod(deployment string) wire.ProviderConnectMethod {
	m := wire.ProviderConnectMethod{Method: MethodCLI, Command: new("coder login " + deployment)}
	if _, err := CLISession(deployment); err != nil {
		m.Reason = new(err.Error())
		return m
	}
	m.Available = true
	m.Reason = new("The Coder CLI on this machine is signed in to it. Its session has all of your Coder account's permissions.")
	return m
}

// cliConfigDir is the Coder CLI's config folder: CODER_CONFIG_DIR, else coderv2 in the
// user's config folder (~/Library/Application Support on a Mac, ~/.config on Linux).
func cliConfigDir() string {
	if dir := os.Getenv("CODER_CONFIG_DIR"); dir != "" {
		return dir
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "coderv2")
}

// CLISession is the session of the Coder CLI here, when it is signed in to deployment.
func CLISession(deployment string) (string, error) {
	dir := cliConfigDir()
	if dir == "" {
		return "", failure(Disconnected, "The Coder CLI on this machine has no config folder.")
	}
	address, err1 := os.ReadFile(filepath.Join(dir, "url"))
	session, err2 := os.ReadFile(filepath.Join(dir, "session"))
	if err1 != nil || err2 != nil || len(strings.TrimSpace(string(session))) == 0 {
		return "", failure(Disconnected, "The Coder CLI on this machine is not signed in: run coder login %s there.", deployment)
	}
	got, err := Normalize(string(address))
	if err != nil || got != deployment {
		return "", failure(Disconnected, "The Coder CLI on this machine is signed in to another deployment (%s).", strings.TrimSpace(string(address)))
	}
	return strings.TrimSpace(string(session)), nil
}
