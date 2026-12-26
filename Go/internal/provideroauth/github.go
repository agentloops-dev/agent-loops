package provideroauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
)

// GitHub Codespaces with the Agent Loops Dev GitHub App's device flow (#9739, data model on
// #7786, proved by #9738). The device flow needs no client secret and no hand-back page, so
// it works the same from the Mac and from a browser. The carrier asks GitHub for a code and
// keeps the device code; finish polls GitHub until the person types the code, then keeps the
// user token (8 hours) and its refresh token (6 months, each one spent once) as the
// codespaces-api preset's GITHUB_TOKEN. The same token goes to gh for ssh (U2).

// The reasons only a device flow has, as ProviderCarried's code says them.
const (
	// Pending: the person has not typed the code yet. Ask again with the same state.
	Pending = "pending"
	// NotInstalled: the App is authorized but has no installation for the person, so GitHub
	// refuses every repository call (#9738).
	NotInstalled = "not_installed"
)

// CodespacesPreset is the preset the GitHub device flow connects.
const CodespacesPreset = "codespaces-api"

// GitHubInstallURL is where the person installs the App on their account or an organization.
const GitHubInstallURL = "https://github.com/apps/agent-loops-dev/installations/new"

// GitHub is the flow for the codespaces-api preset: the Agent Loops Dev App, whose
// Codespaces, Codespaces lifecycle admin and Codespaces metadata permissions #9738 found on
// it. A public client cannot revoke a grant (DELETE /applications/{client_id}/grant needs
// the client secret), so forgetting the provider forgets the token, which ends by itself
// within 8 hours.
func GitHub() *Flow {
	device := connections.NewGitHubFlow()
	return &Flow{Preset: CodespacesPreset, Name: "GitHub", ClientID: device.ClientID, Device: device, //nolint:gosec // G101: secret names, not credentials
		API:          strings.TrimSuffix(device.API, "/"),
		AccessSecret: workspacecommands.GitHubSecret, RefreshSecret: "GITHUB_OAUTH_REFRESH_TOKEN",
		ExpiresSecret: "GITHUB_OAUTH_EXPIRES_AT", RefreshExpiresSecret: "GITHUB_OAUTH_REFRESH_EXPIRES_AT"}
}

// DeviceStarted is a started device flow: what the person types, where, until when, and the
// state that finishes it. It holds no device code: that stays here.
type DeviceStarted struct {
	State, UserCode, URL string
	ExpiresAt            time.Time
	Interval             time.Duration
}

// StartDevice asks for a device code for preset and keeps it here until it ends.
func (c *Carrier) StartDevice(ctx context.Context, preset string) (DeviceStarted, error) {
	f, err := c.flow(preset)
	if err != nil {
		return DeviceStarted{}, err
	}
	if f.Device == nil {
		return DeviceStarted{}, fmt.Errorf("%s does not connect with a device code", f.Name)
	}
	code, err := c.device(f).Start(ctx)
	if err != nil {
		return DeviceStarted{}, fmt.Errorf("%s did not give a code: %w. Try again", f.Name, err)
	}
	state, err := randomState()
	if err != nil {
		return DeviceStarted{}, err
	}
	until := code.ExpiresAt
	if until.IsZero() || until.After(c.now().Add(pendingLife)) {
		until = c.now().Add(pendingLife)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropEndedLocked()
	c.pending[state] = pending{flow: f, code: &code, until: until}
	return DeviceStarted{State: state, UserCode: code.UserCode, URL: code.VerificationURL, ExpiresAt: until,
		Interval: code.Interval}, nil
}

// device is f's device flow with this carrier's HTTP client and clock.
func (c *Carrier) device(f *Flow) *connections.DeviceFlow {
	d := *f.Device
	if c.HTTP != nil {
		d.HTTP = c.HTTP
	}
	if c.Now != nil {
		d.Now = c.Now
	}
	return &d
}

func (c *Carrier) dropEndedLocked() {
	if c.pending == nil {
		c.pending = map[string]pending{}
	}
	now := c.now()
	for s, held := range c.pending {
		if now.After(held.until) {
			delete(c.pending, s)
		}
	}
}

func randomState() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", errors.New("this machine could not make a sign-in state")
	}
	return hex.EncodeToString(b), nil
}

// FinishDevice waits up to wait for the person to type state's code, then keeps the token
// pair for provider and says whose it is and whether the App is installed for them. When
// the code is not typed in time it is Pending, and the code is kept for the next try. One
// wait at a time per state.
func (c *Carrier) FinishDevice(ctx context.Context, provider, state string, wait time.Duration) (Connected, error) {
	turn := c.turn("device " + state)
	turn.Lock()
	defer turn.Unlock()
	c.mu.Lock()
	held, ok := c.pending[state]
	c.mu.Unlock()
	if !ok || held.code == nil || c.now().After(held.until) {
		c.drop(state)
		return Connected{}, failure(Expired, "That code was given too long ago, or on another machine: start again.")
	}
	f := held.flow
	waiting, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	tok, err := c.device(f).Wait(waiting, held.code)
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		return Connected{}, failure(Pending, "Type the code on %s, then come back.", f.Name)
	case errors.Is(err, connections.ErrDenied):
		c.drop(state)
		return Connected{}, failure(Denied, "You chose Cancel on %s, so Dragon Rider isn't connected.", f.Name)
	case errors.Is(err, connections.ErrExpired):
		c.drop(state)
		return Connected{}, failure(Expired, "The code ended before it was typed: start again.")
	default:
		c.drop(state)
		return Connected{}, fmt.Errorf("%s did not take the sign-in: %w. Start again", f.Name, err)
	}
	c.drop(state)
	login, err := c.device(f).Login(ctx, tok.Access)
	if err != nil {
		return Connected{}, fmt.Errorf("%s did not say whose the sign-in is: %w. Start again", f.Name, err)
	}
	if err := c.Store.Set(provider, c.keptDevice(f, &tok)); err != nil {
		return Connected{}, errors.New("this machine could not keep the connection")
	}
	installed, err := c.installed(ctx, f, tok.Access)
	if err != nil {
		// The card says it at the next check; the connection itself works.
		installed = true
	}
	return Connected{Account: login, Installed: installed, SecretNames: f.SecretNames()}, nil
}

func (c *Carrier) drop(state string) {
	c.mu.Lock()
	delete(c.pending, state)
	c.mu.Unlock()
}

func (c *Carrier) keptDevice(f *Flow, t *connections.Token) map[string]string {
	at := func(v time.Time) string {
		if v.IsZero() {
			return ""
		}
		return v.UTC().Format(time.RFC3339)
	}
	out := map[string]string{f.AccessSecret: t.Access, f.RefreshSecret: t.Refresh, f.ExpiresSecret: at(t.AccessExpiresAt)}
	if f.RefreshExpiresSecret != "" {
		out[f.RefreshExpiresSecret] = at(t.RefreshExpiresAt)
	}
	return out
}

// freshDevice is Fresh for a device flow's pair, under provider's turn. GitHub's refresh
// token is spent once: the new pair is written before it is used, and a refused refresh
// reads the file again for a pair another process won before it says disconnected.
func (c *Carrier) freshDevice(ctx context.Context, provider string, f *Flow, values map[string]string) (bool, error) {
	refresh := values[f.RefreshSecret]
	tok, err := c.device(f).Refresh(ctx, refresh)
	if err == nil {
		if tok.Refresh == "" {
			tok.Refresh = refresh
		}
		if err := c.Store.Renew(provider, c.keptDevice(f, &tok)); err != nil {
			return false, errors.New("this machine could not keep the new token")
		}
		return true, nil
	}
	if !errors.Is(err, connections.ErrRefused) {
		// Not reached, or a fault there: the old token may still work until it expires.
		return false, err
	}
	c.Store.Reload()
	again := c.Store.Values(provider)
	if again[f.RefreshSecret] != "" && again[f.RefreshSecret] != refresh && !c.expiring(again[f.ExpiresSecret]) {
		return true, nil
	}
	return false, failure(Disconnected, "%s disconnected Dragon Rider: connect it again.", f.Name)
}

// Installed says whether provider's GitHub connection has an installation of the App for
// its person (GET /user/installations), after a refresh when its token is near its end.
func (c *Carrier) Installed(ctx context.Context, provider string) (bool, error) {
	if _, err := c.Fresh(ctx, provider); err != nil {
		return false, err
	}
	values := c.Store.Values(provider)
	f := c.connected(values)
	if f == nil || f.Device == nil {
		return false, errors.New("this provider is not connected with a GitHub sign-in here")
	}
	return c.installed(ctx, f, values[f.AccessSecret])
}

func (c *Carrier) installed(ctx context.Context, f *Flow, access string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.API+"/user/installations?per_page=1", http.NoBody)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return false, fmt.Errorf("%s could not be reached", f.Name)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return false, failure(Disconnected, "%s disconnected Dragon Rider: connect it again.", f.Name)
	}
	var answer struct {
		TotalCount int `json:"total_count"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer) != nil {
		return false, fmt.Errorf("%s answered %d for the installations", f.Name, res.StatusCode)
	}
	return answer.TotalCount > 0, nil
}
