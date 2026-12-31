package coderconnect

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Store is where a carried provider's secrets are: providers.Secrets.
type Store interface {
	Values(provider string) map[string]string
	Set(provider string, secrets map[string]string) error
	// Renew is Set for a refreshed token, which is never refused for its size.
	Renew(provider string, secrets map[string]string) error
	// Reload reads the file again, for a refresh another process may have won.
	Reload()
}

// Credential is the rest of a kept Coder credential (ConnectionSecret): never the token,
// which is in TokenSecret. The refresh token and the client secret are secrets, so it is
// kept with them, on this machine only.
type Credential struct {
	// Generation counts the credentials the provider had: a rotation writes the next one.
	Generation   int       `json:"generation"`
	Method       string    `json:"method"`
	Deployment   string    `json:"deployment"`
	UserID       string    `json:"userId"`
	Username     string    `json:"username,omitempty"`
	Name         string    `json:"name,omitempty"`
	// OrgIDs is the account's organizations (#9830), for New Machine's templates.
	OrgIDs       []string  `json:"orgIds,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitzero"`
	CheckedAt    time.Time `json:"checkedAt,omitzero"`
	// OAuth: the refresh token, the client (its secret for a confidential app), and the
	// endpoints discovery gave.
	Refresh      string `json:"refresh,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	TokenURL     string `json:"tokenUrl,omitempty"`
	RevokeURL    string `json:"revokeUrl,omitempty"`
	Issuer       string `json:"issuer,omitempty"`
}

// maxCredential bounds a kept credential (#7791: 16 KiB a provider).
const maxCredential = 16 << 10

// Summary is the credential as a client may see it: no token, no secret.
func (c *Credential) Summary(state string) wire.ProviderCoder {
	out := wire.ProviderCoder{Deployment: c.Deployment, UserId: c.UserID, Method: c.Method, State: state,
		Scopes: c.Scopes, Capabilities: c.Capabilities}
	if c.Username != "" {
		out.Username = &c.Username
	}
	if c.Name != "" {
		out.Name = &c.Name
	}
	if !c.CheckedAt.IsZero() {
		out.CheckedAt = new(wire.DateOf(c.CheckedAt).Millis())
	}
	if !c.ExpiresAt.IsZero() {
		out.ExpiresAt = new(wire.DateOf(c.ExpiresAt).Millis())
	}
	return out
}

func credentialOf(checked *Checked, deployment string) Credential {
	return Credential{Method: checked.Method, Deployment: deployment, UserID: checked.UserID, Username: checked.Username,
		Name: checked.Name, OrgIDs: checked.OrgIDs, Scopes: checked.Scopes, Capabilities: checked.Capabilities, ExpiresAt: checked.ExpiresAt,
		CheckedAt: checked.CheckedAt}
}

// Kept is provider's kept credential and token, or nil when it has none.
func Kept(values map[string]string) (*Credential, string) {
	raw := values[ConnectionSecret]
	if raw == "" {
		return nil, ""
	}
	var c Credential
	if json.Unmarshal([]byte(raw), &c) != nil || c.Deployment == "" {
		return nil, ""
	}
	return &c, values[TokenSecret]
}

func (c *Credential) secrets(token string) (map[string]string, error) {
	data, err := json.Marshal(c) //nolint:gosec // G117: it is written only to this machine's provider secrets (0600), never sent
	if err != nil {
		return nil, err
	}
	if len(data)+len(token) > maxCredential {
		return nil, errors.New("the Coder credential is over 16 KiB")
	}
	return map[string]string{TokenSecret: token, ConnectionSecret: string(data)}, nil
}

// lifetimes: a started sign-in and a staged credential wait 10 minutes (#7791), at most 20
// of each at once; an access token is refreshed 5 minutes before it ends.
const (
	pendingLife = 10 * time.Minute
	maxPending  = 20
	refreshLead = 5 * time.Minute
)

type pending struct {
	deployment string
	create     bool
	flow       connections.CodeFlow
	verifier   string
	meta       Metadata
	until      time.Time
}

type staged struct {
	credential Credential
	token      string
	until      time.Time
}

// Carrier is the Coder connections of the providers one machine carries.
type Carrier struct {
	Store Store
	HTTP  *http.Client
	Now   func() time.Time
	// RedirectURI is the hand-back page; a test gives another.
	RedirectURI string
	// CLI finds the Coder CLI here for a set-up's coder ssh (#9831): "" when there is none.
	CLI func() string
	// Poll is the first wait between reads of a starting workspace; a test gives less.
	Poll time.Duration

	mu      sync.Mutex
	pending map[string]pending
	staged  map[string]staged
	// One refresh at a time per provider: a *sync.Mutex by provider.
	turns sync.Map
}

// NewCarrier is the Coder connections kept in store.
func NewCarrier(store Store) *Carrier {
	return &Carrier{Store: store, HTTP: &http.Client{Timeout: 30 * time.Second}, RedirectURI: connections.HandBackURL}
}

func (c *Carrier) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func opaque() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// sweep drops what has expired; with c.mu held.
func (c *Carrier) sweep() {
	now := c.now()
	for k := range c.pending {
		if now.After(c.pending[k].until) {
			delete(c.pending, k)
		}
	}
	for k := range c.staged {
		if now.After(c.staged[k].until) {
			delete(c.staged, k)
		}
	}
}

// Discover is the deployment's ways to connect.
func (c *Carrier) Discover(ctx context.Context, deployment string, create bool) (wire.ProviderDiscovered, error) {
	return Discover(ctx, c.HTTP, deployment, create)
}

// Stage checks a token (or, for cli, the Coder CLI's session here) and keeps it for 10
// minutes under an opaque ID, for a providers/add or providers/update to keep.
func (c *Carrier) Stage(ctx context.Context, raw, method, token string, create bool) (string, Credential, error) {
	deployment, err := Normalize(raw)
	if err != nil {
		return "", Credential{}, err
	}
	switch method {
	case MethodToken, MethodSession:
		token = strings.TrimSpace(token)
		if token == "" {
			return "", Credential{}, errors.New("give the token")
		}
	case MethodCLI:
		if token, err = CLISession(deployment); err != nil {
			return "", Credential{}, err
		}
	default:
		return "", Credential{}, fmt.Errorf("no Coder connection is made by %q", method)
	}
	checked, err := Check(ctx, c.HTTP, deployment, token, method, create, c.now())
	if err != nil {
		return "", Credential{}, err
	}
	cred := credentialOf(&checked, deployment)
	if _, err := cred.secrets(token); err != nil {
		return "", Credential{}, err
	}
	id, err := c.hold(&staged{credential: cred, token: token})
	return id, cred, err
}

func (c *Carrier) hold(s *staged) (string, error) {
	id, err := opaque()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweep()
	if len(c.staged) >= maxPending {
		return "", errors.New("this machine holds too many unfinished Coder connections: wait 10 minutes")
	}
	if c.staged == nil {
		c.staged = map[string]staged{}
	}
	s.until = c.now().Add(pendingLife)
	c.staged[id] = *s
	return id, nil
}

// StagedValues is what a staged credential would keep, for a check before it is kept.
func (c *Carrier) StagedValues(id string) (map[string]string, bool) {
	c.mu.Lock()
	c.sweep()
	s, ok := c.staged[id]
	c.mu.Unlock()
	if !ok {
		return nil, false
	}
	values, err := s.credential.secrets(s.token)
	return values, err == nil
}

// Keep keeps a staged credential as provider's: the same deployment and Coder account as a
// credential it has (an account change is a new provider), the next generation, written in
// one write. A scoped token it replaces is then revoked in Coder; a failed revoke is logged
// and said, and the new credential stays.
func (c *Carrier) Keep(ctx context.Context, provider, id string) (Credential, string, error) {
	c.mu.Lock()
	c.sweep()
	s, ok := c.staged[id]
	delete(c.staged, id)
	c.mu.Unlock()
	if !ok {
		return Credential{}, "", failure(Expired, "That Coder credential was given too long ago, or to another machine: give it again.")
	}
	old, oldToken := Kept(c.Store.Values(provider))
	cred := s.credential
	if old != nil {
		if old.Deployment != cred.Deployment || old.UserID != cred.UserID {
			return Credential{}, "", fmt.Errorf("that credential is for %s on %s, not %s: connect it as another provider",
				cred.Username, cred.Deployment, old.Username)
		}
		cred.Generation = old.Generation + 1
	}
	values, err := cred.secrets(s.token)
	if err != nil {
		return Credential{}, "", err
	}
	if err := c.Store.Set(provider, values); err != nil {
		return Credential{}, "", errors.New("this machine could not keep the Coder credential")
	}
	notRevoked := ""
	if old != nil && oldToken != "" && oldToken != s.token {
		if err := c.revoke(ctx, old, oldToken); err != nil {
			// #10586: said to the person, who revokes it in Coder.
			log.Printf("coder: %s's old credential was not revoked in Coder: %v", provider, err)
			notRevoked = err.Error()
		}
	}
	return cred, notRevoked, nil
}

// Start begins Coder OAuth with PKCE S256: with clientID, the admin's app (with its secret
// when it is confidential); with none, a public client registered by the deployment's dynamic
// registration. It gives the address the person opens and the state. The verifier and the
// client's secret stay here.
func (c *Carrier) Start(ctx context.Context, raw, clientID, clientSecret string, create bool, origin string) (address, state string, err error) {
	deployment, err := Normalize(raw)
	if err != nil {
		return "", "", err
	}
	client := &Client{Deployment: deployment, HTTP: c.HTTP}
	meta, err := client.OAuthMetadata(ctx)
	if err != nil {
		if status(err) != 0 {
			return "", "", failure(NeedsPermission, "%s has no OAuth sign-in: an admin must start it with --oauth2-provider-enable.", deployment)
		}
		return "", "", err
	}
	scopes := Scopes(create)
	if clientID == "" {
		if clientID, err = c.register(ctx, deployment, &meta, scopes); err != nil {
			return "", "", err
		}
		clientSecret = ""
	}
	flow := connections.CodeFlow{ClientID: clientID, ClientSecret: clientSecret, RedirectURI: c.RedirectURI,
		Scopes: strings.Join(scopes, " "), Authorize: meta.Authorize, Token: meta.Token, Name: "Coder", HTTP: c.HTTP, Now: c.Now}
	p, err := connections.NewPKCE(origin)
	if err != nil {
		return "", "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweep()
	if len(c.pending) >= maxPending {
		return "", "", errors.New("this machine holds too many unfinished sign-ins: wait 10 minutes")
	}
	if c.pending == nil {
		c.pending = map[string]pending{}
	}
	c.pending[p.State] = pending{deployment: deployment, create: create, flow: flow, verifier: p.Verifier, meta: meta,
		until: c.now().Add(pendingLife)}
	return flow.AuthorizeURL(p), p.State, nil
}

// register is RFC 7591 dynamic registration of a public client (token_endpoint_auth_method
// none). Coder refuses it with 403 until an admin turns it on (#9828).
func (c *Carrier) register(ctx context.Context, deployment string, meta *Metadata, scopes []string) (string, error) {
	if meta.Register == "" {
		return "", failure(NeedsPermission, "%s has no dynamic client registration: give the client ID and secret of an OAuth app an admin registered with the callback %s.",
			deployment, c.RedirectURI)
	}
	body := map[string]any{"client_name": "Dragon Rider", "redirect_uris": []string{c.RedirectURI},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none", "scope": strings.Join(scopes, " ")}
	path := strings.TrimPrefix(meta.Register, deployment)
	var answer struct {
		ClientID string `json:"client_id"`
	}
	err := (&Client{Deployment: deployment, HTTP: c.HTTP}).do(ctx, http.MethodPost, path, body, &answer)
	switch {
	case status(err) == http.StatusForbidden:
		return "", failure(NeedsPermission, "%s did not let Dragon Rider register its own OAuth app: an admin turns on dynamic client registration, or registers an app with the callback %s and gives its client ID and secret.",
			deployment, c.RedirectURI)
	case err != nil:
		return "", err
	case answer.ClientID == "":
		return "", fmt.Errorf("%s registered no client", deployment)
	}
	return answer.ClientID, nil
}

// Finish spends the code with its state's verifier, checks the account and what it may do,
// and keeps the credential for provider. A failed exchange used up the code (#9828): the
// person starts a new sign-in. The state is spent either way.
func (c *Carrier) Finish(ctx context.Context, provider, state, code, providerError string) (Credential, error) {
	c.mu.Lock()
	p, ok := c.pending[state]
	delete(c.pending, state)
	c.mu.Unlock()
	if providerError == "access_denied" {
		return Credential{}, failure(Denied, "You chose Cancel, so Dragon Rider isn't connected to Coder.")
	}
	if !ok || c.now().After(p.until) {
		return Credential{}, failure(Expired, "That sign-in was started too long ago, or on another machine: start again.")
	}
	if providerError != "" {
		return Credential{}, fmt.Errorf("the deployment said %s: start again", providerError)
	}
	if code == "" {
		return Credential{}, errors.New("the sign-in gave no code: start again")
	}
	tok, err := p.flow.Exchange(ctx, code, p.verifier)
	if err != nil {
		return Credential{}, fmt.Errorf("the deployment did not take the sign-in (%w): start a new sign-in", err)
	}
	checked, err := Check(ctx, c.HTTP, p.deployment, tok.Access, MethodOAuth, p.create, c.now())
	if err != nil {
		cred := Credential{Deployment: p.deployment, Refresh: tok.Refresh, ClientID: p.flow.ClientID,
			ClientSecret: p.flow.ClientSecret, RevokeURL: p.meta.Revoke}
		_ = c.revoke(ctx, &cred, tok.Access) // A refused grant is revoked when it can be; the refusal is what is said.
		return Credential{}, err
	}
	cred := credentialOf(&checked, p.deployment)
	if len(cred.Scopes) == 0 || contains(cred.Scopes, "all") {
		cred.Scopes = Scopes(p.create)
	}
	if !tok.AccessExpiresAt.IsZero() {
		cred.ExpiresAt = tok.AccessExpiresAt.UTC()
	}
	cred.Refresh, cred.ClientID, cred.ClientSecret = tok.Refresh, p.flow.ClientID, p.flow.ClientSecret
	cred.TokenURL, cred.RevokeURL, cred.Issuer = p.meta.Token, p.meta.Revoke, p.meta.Issuer
	if old, _ := Kept(c.Store.Values(provider)); old != nil {
		if old.Deployment != cred.Deployment || old.UserID != cred.UserID {
			_ = c.revoke(ctx, &cred, tok.Access) // Not kept, so revoked.
			return Credential{}, fmt.Errorf("you signed in as %s, not %s: connect that account as another provider", cred.Username, old.Username)
		}
		cred.Generation = old.Generation + 1
	}
	values, err := cred.secrets(tok.Access)
	if err == nil {
		err = c.Store.Set(provider, values)
	}
	if err != nil {
		_ = c.revoke(ctx, &cred, tok.Access) // Not kept, so revoked.
		return Credential{}, errors.New("this machine could not keep the Coder connection")
	}
	return cred, nil
}

func (c *Carrier) turn(provider string) *sync.Mutex {
	t, _ := c.turns.LoadOrStore(provider, &sync.Mutex{})
	return t.(*sync.Mutex)
}

// Fresh refreshes provider's Coder OAuth access token when it ends within five minutes, and
// writes the rotated pair before a call uses it: true when it did. One refresh at a time per
// provider. A refused refresh reads the file again (another process may have rotated it);
// only when there is no newer pair is the connection disconnected. A token, a session or the
// CLI's session has no refresh: past its end it is expired.
func (c *Carrier) Fresh(ctx context.Context, provider string) (bool, error) {
	turn := c.turn(provider)
	turn.Lock()
	defer turn.Unlock()
	cred, _ := Kept(c.Store.Values(provider))
	if cred == nil || cred.ExpiresAt.IsZero() || c.now().Add(refreshLead).Before(cred.ExpiresAt) {
		return false, nil
	}
	if cred.Method != MethodOAuth || cred.Refresh == "" {
		if c.now().After(cred.ExpiresAt) {
			return false, failure(Expired, "The Coder %s for %s has expired: give a new one.", cred.Method, cred.Deployment)
		}
		return false, nil
	}
	flow := connections.CodeFlow{ClientID: cred.ClientID, ClientSecret: cred.ClientSecret, RedirectURI: c.RedirectURI,
		Token: cred.TokenURL, Name: "Coder", HTTP: c.HTTP, Now: c.Now}
	tok, err := flow.Refresh(ctx, cred.Refresh)
	if err == nil {
		next := *cred
		if tok.Refresh != "" {
			next.Refresh = tok.Refresh
		}
		next.ExpiresAt = tok.AccessExpiresAt.UTC()
		values, err := next.secrets(tok.Access)
		if err == nil {
			err = c.Store.Renew(provider, values)
		}
		if err != nil {
			return false, errors.New("this machine could not keep the new Coder token")
		}
		return true, nil
	}
	if !errors.Is(err, connections.ErrRefused) {
		// Not reached, or a fault there: the old token may still work until it ends.
		return false, err
	}
	c.Store.Reload()
	again, _ := Kept(c.Store.Values(provider))
	if again != nil && again.Refresh != cred.Refresh && c.now().Add(refreshLead).Before(again.ExpiresAt) {
		return true, nil
	}
	return false, failure(Disconnected, "Coder disconnected Dragon Rider from %s: connect it again.", cred.Deployment)
}

// Revoke revokes provider's credential in Coder before it is forgotten: an OAuth grant at
// the revocation endpoint, a scoped token by deleting its key. A session or the CLI's
// session is not revoked: it is the person's own sign-in. A failed revoke is said, in words
// for the person that name the key and say how to revoke it (NotRevoked, #10586); the
// secrets go all the same.
func (c *Carrier) Revoke(ctx context.Context, provider string) error {
	cred, token := Kept(c.Store.Values(provider))
	if cred == nil || token == "" {
		return nil
	}
	return c.revoke(ctx, cred, token)
}

// revoke is Revoke for one credential: its error is NotRevoked's words.
func (c *Carrier) revoke(ctx context.Context, cred *Credential, token string) error {
	why := c.revokeWhy(ctx, cred, token)
	if why == "" {
		return nil
	}
	return failure(NeedsPermission, "%s", NotRevoked(cred.Deployment, cred.Method, keyID(token), why, cred.ExpiresAt))
}

// revokeWhy revokes one credential: "" when it was revoked or there is nothing to revoke,
// else why not.
func (c *Carrier) revokeWhy(ctx context.Context, cred *Credential, token string) string {
	switch cred.Method {
	case MethodToken:
		err := (&Client{Deployment: cred.Deployment, Token: token, HTTP: c.HTTP}).DeleteKey(ctx)
		switch s := status(err); {
		case err == nil:
			return ""
		case s == http.StatusForbidden || s == http.StatusNotFound:
			// A scoped token has no api_key scope, so it can't delete itself (seen on v2.39.7,
			// #9829); giving it one would let it delete every key of the account.
			return "a scoped key cannot delete itself on Coder"
		case s != 0:
			return fmt.Sprintf("Coder answered %d", s)
		}
		return deploymentHost(cred.Deployment) + " did not answer"
	case MethodSession, MethodCLI:
		return ""
	}
	if cred.RevokeURL == "" {
		return deploymentHost(cred.Deployment) + " has no OAuth revocation"
	}
	revoke := cred.Refresh
	if revoke == "" {
		revoke = token
	}
	form := url.Values{"token": {revoke}, "client_id": {cred.ClientID}}
	if cred.ClientSecret != "" {
		form.Set("client_secret", cred.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cred.RevokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := (&Client{HTTP: c.HTTP}).http().Do(req)
	if err != nil {
		return deploymentHost(cred.Deployment) + " did not answer"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return fmt.Sprintf("Coder answered %d", res.StatusCode)
	}
	return ""
}

// Refused says a call's failure is Coder refusing provider's credential (401): expired when
// its known end has passed, else disconnected; "" when it has no Coder credential.
func (c *Carrier) Refused(provider string) string {
	cred, _ := Kept(c.Store.Values(provider))
	if cred == nil {
		return ""
	}
	if !cred.ExpiresAt.IsZero() && c.now().After(cred.ExpiresAt) && cred.Method != MethodOAuth {
		return Expired
	}
	return Disconnected
}

func asFailure(err error, f **Failure) bool { return errors.As(err, f) }
