package coderconnect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// fakeCoder is a Coder deployment as #7795 and #9828 saw v2.39.7 answer: one member, keys
// by ID, authcheck by the key's breadth, OAuth with PKCE, rotation and revoke.
type fakeCoder struct {
	mu sync.Mutex
	// keys: token → scoped (false: unscoped, as a session or the token page makes).
	keys       map[string]bool
	expires    time.Time
	oauth      bool
	register   bool
	codes      map[string]string // code → verifier challenge (S256)
	refresh    map[string]string // refresh → access
	revoked    []string
	deleted    []string
	registered int
	// selfDelete lets a scoped key delete itself (a key with api_key:delete).
	selfDelete bool
	scopes     []string
	server     *httptest.Server
}

func newFakeCoder(t *testing.T) *fakeCoder {
	t.Helper()
	f := &fakeCoder{keys: map[string]bool{"k1-scoped": true, "k2-session": false}, oauth: true, register: true,
		codes: map[string]string{}, refresh: map[string]string{}, expires: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		scopes: append(append([]string{}, OperateScopes...), CreateScopes...)}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeCoder) url() string { return f.server.URL }

func (f *fakeCoder) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	token := r.Header.Get("Coder-Session-Token")
	scoped, known := f.keys[token]
	authed := func() bool {
		if !known {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	switch {
	case r.URL.Path == "/api/v2/buildinfo":
		write(map[string]any{"version": "v2.39.7+abc"})
	case r.URL.Path == "/api/v2/auth/scopes":
		write(map[string]any{"external": f.scopes})
	case r.URL.Path == "/.well-known/oauth-authorization-server":
		if !f.oauth {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		m := map[string]any{"issuer": f.url(), "authorization_endpoint": f.url() + "/oauth2/authorize",
			"token_endpoint": f.url() + "/oauth2/tokens", "revocation_endpoint": f.url() + "/oauth2/revoke",
			"registration_endpoint": f.url() + "/oauth2/register", "code_challenge_methods_supported": []string{"S256"},
			"scopes_supported": f.scopes}
		write(m)
	case r.URL.Path == "/oauth2/register":
		if !f.register {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		f.registered++
		write(map[string]any{"client_id": "public-client"})
	case r.URL.Path == "/oauth2/tokens":
		f.tokens(w, r)
	case r.URL.Path == "/oauth2/revoke":
		_ = r.ParseForm()
		f.revoked = append(f.revoked, r.Form.Get("token"))
		delete(f.keys, f.refresh[r.Form.Get("token")])
	case r.URL.Path == "/api/v2/users/me":
		if authed() {
			write(map[string]any{"id": "user-1", "username": "member", "name": "A Member", "organization_ids": []string{"org-1"}})
		}
	case strings.HasPrefix(r.URL.Path, "/api/v2/users/me/keys/"):
		if !authed() {
			return
		}
		if r.Method == http.MethodDelete && scoped && !f.selfDelete {
			// As v2.39.7: a scoped key with no api_key scope can't see its own key.
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodDelete {
			f.deleted = append(f.deleted, strings.TrimPrefix(r.URL.Path, "/api/v2/users/me/keys/"))
			delete(f.keys, token)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		scopes := []string{"all"}
		if scoped {
			scopes = OperateScopes
		}
		write(map[string]any{"id": keyID(token), "login_type": "token", "scopes": scopes, "expires_at": f.expires})
	case r.URL.Path == "/api/v2/authcheck":
		if authed() {
			f.authcheck(w, r, scoped)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// tokens is the token endpoint: a code with its verifier, or a refresh token, once.
func (f *fakeCoder) tokens(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	_ = r.ParseForm()
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		code := r.Form.Get("code")
		challenge, ok := f.codes[code]
		delete(f.codes, code) // A code is spent, also by a failed exchange (#9828).
		if !ok || s256(r.Form.Get("code_verifier")) != challenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			write(map[string]any{"error": "invalid_grant"})
			return
		}
	case "refresh_token":
		if _, ok := f.refresh[r.Form.Get("refresh_token")]; !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			write(map[string]any{"error": "invalid_grant"})
			return
		}
		delete(f.refresh, r.Form.Get("refresh_token"))
	}
	n := len(f.keys)
	access, refresh := fmt.Sprintf("oa%d-secret", n), fmt.Sprintf("r%d", n)
	f.keys[access] = true
	f.refresh[refresh] = access
	w.Header().Set("Content-Type", "application/json")
	write(map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 3600})
}

// authcheck says yes to a scoped key's workspace reads, starts, stops and ssh only.
func (f *fakeCoder) authcheck(w http.ResponseWriter, r *http.Request, scoped bool) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	var body struct {
		Checks map[string]authCheck `json:"checks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	out := map[string]bool{}
	for name, c := range body.Checks {
		switch {
		case c.Object.ResourceType == "workspace" && c.Object.OrganizationID != "org-1":
			out[name] = false // As v2.39.7: a workspace check needs its organization.
		case c.Object.ResourceType == "api_key":
			out[name] = !scoped
		case c.Action == "create":
			out[name] = !scoped
		default:
			out[name] = true
		}
	}
	write(out)
}

func s256(verifier string) string {
	return oauth2.S256ChallengeFromVerifier(verifier)
}

type memStore struct {
	mu   sync.Mutex
	held map[string]map[string]string
}

func (m *memStore) Values(p string) map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, v := range m.held[p] {
		out[k] = v
	}
	return out
}

func (m *memStore) Set(p string, s map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held == nil {
		m.held = map[string]map[string]string{}
	}
	if m.held[p] == nil {
		m.held[p] = map[string]string{}
	}
	for k, v := range s {
		if v == "" {
			delete(m.held[p], k)
		} else {
			m.held[p][k] = v
		}
	}
	return nil
}

func (m *memStore) Renew(p string, s map[string]string) error { return m.Set(p, s) }
func (m *memStore) Reload()                                   {}

func code(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"Coder.Example.com":             "https://coder.example.com",
		"https://coder.example.com:443/": "https://coder.example.com",
		"http://127.0.0.1:3000":         "http://127.0.0.1:3000",
		"https://coder.example.com:8443": "https://coder.example.com:8443",
	} {
		if got, err := Normalize(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"http://coder.example.com", "https://u:p@coder.example.com", "https://coder.example.com/x",
		"https://coder.example.com/?a=1", "ftp://coder.example.com", ""} {
		if _, err := Normalize(in); err == nil {
			t.Errorf("%s was taken", in)
		}
	}
}

func TestDiscoverOffersEachMethod(t *testing.T) {
	f := newFakeCoder(t)
	t.Setenv("CODER_CONFIG_DIR", t.TempDir())
	found, err := Discover(context.Background(), nil, f.url(), false)
	if err != nil {
		t.Fatal(err)
	}
	if found.Deployment != f.url() || *found.Version != "v2.39.7+abc" || len(found.Methods) != 4 {
		t.Fatalf("%+v", found)
	}
	byMethod := map[string]bool{}
	for _, m := range found.Methods {
		byMethod[m.Method] = m.Available
	}
	if !byMethod[MethodOAuth] || !byMethod[MethodToken] || !byMethod[MethodSession] || byMethod[MethodCLI] {
		t.Fatalf("%+v", byMethod)
	}
	token := found.Methods[1]
	if token.Page != nil || !strings.Contains(*token.Command, "--scope workspace:ssh") {
		t.Fatalf("the scoped token is made with the CLI, not the token page (#9828): %+v", token)
	}
	// Coder lets an owner make a token of at most 168h by default (#10557).
	if !strings.Contains(*token.Command, "coder tokens create --name dragon-rider --lifetime 168h ") {
		t.Fatalf("the token asks for more than a default deployment allows: %s", *token.Command)
	}
	// With no OAuth server, OAuth is not offered and says what an admin does.
	f.oauth = false
	found, _ = Discover(context.Background(), nil, f.url(), false)
	if found.Methods[0].Available || !strings.Contains(*found.Methods[0].Reason, "--oauth2-provider-enable") {
		t.Fatalf("%+v", found.Methods[0])
	}
}

func TestCheckAScopedAndAnUnscopedToken(t *testing.T) {
	f := newFakeCoder(t)
	now := time.Now()
	got, err := Check(context.Background(), nil, f.url(), "k1-scoped", MethodToken, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != "user-1" || len(got.Capabilities) != 4 || !got.ExpiresAt.Equal(f.expires) {
		t.Fatalf("%+v", got)
	}
	// Creation was not given to the operate token.
	if _, err := Check(context.Background(), nil, f.url(), "k1-scoped", MethodToken, true, now); code(err) != NeedsPermission {
		t.Fatalf("%v", err)
	}
	// An unscoped token (Coder's token page) is refused as a scoped token, taken as a session.
	if _, err := Check(context.Background(), nil, f.url(), "k2-session", MethodToken, false, now); code(err) != ScopeMissing {
		t.Fatalf("%v", err)
	}
	got, err = Check(context.Background(), nil, f.url(), "k2-session", MethodSession, true, now)
	if err != nil || got.Scopes[0] != "all" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := Check(context.Background(), nil, f.url(), "nope-x", MethodToken, false, now); code(err) != Disconnected {
		t.Fatalf("%v", err)
	}
}

func TestStageKeepRotateAndRevoke(t *testing.T) {
	f := newFakeCoder(t)
	f.selfDelete = true
	store := &memStore{}
	c := NewCarrier(store)
	ctx := context.Background()
	id, cred, err := c.Stage(ctx, f.url(), MethodToken, "k1-scoped", false)
	if err != nil || cred.Username != "member" {
		t.Fatalf("%v %+v", err, cred)
	}
	if values, ok := c.StagedValues(id); !ok || values[TokenSecret] != "k1-scoped" {
		t.Fatalf("%v", values)
	}
	kept, _, err := c.Keep(ctx, "p1", id)
	if err != nil || kept.Generation != 0 {
		t.Fatalf("%v %+v", err, kept)
	}
	if _, _, err := c.Keep(ctx, "p1", id); code(err) != Expired {
		t.Fatalf("a staged ID is kept once: %v", err)
	}
	// A rotation: a new scoped key for the same account replaces it, then the old one goes.
	f.mu.Lock()
	f.keys["k3-new"] = true
	f.mu.Unlock()
	id, _, err = c.Stage(ctx, f.url(), MethodToken, "k3-new", false)
	must(t, err)
	kept, _, err = c.Keep(ctx, "p1", id)
	if err != nil || kept.Generation != 1 || store.Values("p1")[TokenSecret] != "k3-new" {
		t.Fatalf("%v %+v", err, kept)
	}
	if len(f.deleted) != 1 || f.deleted[0] != "k1" {
		t.Fatalf("the old key was not revoked: %v", f.deleted)
	}
	// Forgotten: the scoped key is deleted in Coder.
	must(t, c.Revoke(ctx, "p1"))
	if len(f.deleted) != 2 || f.deleted[1] != "k3" {
		t.Fatalf("%v", f.deleted)
	}
	// A session is the person's own sign-in: it is never revoked.
	id, _, err = c.Stage(ctx, f.url(), MethodSession, "k2-session", false)
	must(t, err)
	_, _, err = c.Keep(ctx, "p2", id)
	must(t, err)
	must(t, c.Revoke(ctx, "p2"))
	if len(f.deleted) != 2 {
		t.Fatalf("%v", f.deleted)
	}
	// A scoped key that can't delete itself: the revoke is said pending, with Coder's page.
	f.selfDelete = false
	f.mu.Lock()
	f.keys["k4-again"] = true
	f.mu.Unlock()
	id, _, err = c.Stage(ctx, f.url(), MethodToken, "k4-again", false)
	must(t, err)
	_, _, err = c.Keep(ctx, "p3", id)
	must(t, err)
	if err := c.Revoke(ctx, "p3"); err == nil || !strings.Contains(err.Error(), "/settings/tokens") {
		t.Fatalf("%v", err)
	}
}

// TestAScopedKeyThatCannotRevokeItselfIsSaid is #10586: on Coder a scoped key gets 404 for
// its own key, so Reconnect's old key and Remove's key stay live; both say so, name the key
// and say how to revoke it.
func TestAScopedKeyThatCannotRevokeItselfIsSaid(t *testing.T) {
	f := newFakeCoder(t)
	c := NewCarrier(&memStore{})
	ctx := context.Background()
	id, _, err := c.Stage(ctx, f.url(), MethodToken, "k1-scoped", false)
	must(t, err)
	_, notRevoked, err := c.Keep(ctx, "p1", id)
	if err != nil || notRevoked != "" {
		t.Fatalf("a first key replaces none: %q %v", notRevoked, err)
	}
	// Reconnect with a new scoped key: the old one stays live, and that is said.
	f.mu.Lock()
	f.keys["k3-new"] = true
	f.mu.Unlock()
	id, _, err = c.Stage(ctx, f.url(), MethodToken, "k3-new", false)
	must(t, err)
	_, notRevoked, err = c.Keep(ctx, "p1", id)
	must(t, err)
	for _, want := range []string{"did not revoke its key on " + strings.TrimPrefix(f.url(), "http://"),
		"a scoped key cannot delete itself", "key ID k1", "`coder tokens remove dragon-rider`", f.url() + "/settings/tokens"} {
		if !strings.Contains(notRevoked, want) {
			t.Fatalf("Reconnect's words %q do not say %q", notRevoked, want)
		}
	}
	if len(f.deleted) != 0 {
		t.Fatalf("%v", f.deleted)
	}
	// Remove: the same for the key it has now.
	err = c.Revoke(ctx, "p1")
	if err == nil || !strings.Contains(err.Error(), "key ID k3") || !strings.Contains(err.Error(), "coder tokens remove dragon-rider") {
		t.Fatalf("Remove's words: %v", err)
	}
	// Coder not reached: said as well.
	f.server.Close()
	if err := c.Revoke(ctx, "p1"); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("%v", err)
	}
}

func TestNotRevokedWords(t *testing.T) {
	expires := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	got := NotRevoked("https://coder.acme.dev", MethodToken, "", "Mac, which keeps the key, is offline", expires)
	want := "Dragon Rider did not revoke its key on coder.acme.dev: Mac, which keeps the key, is offline. " +
		"The key dragon-rider (the name Dragon Rider's command gives it) works until 6 Jan 2027. " +
		"Revoke it with `coder tokens remove dragon-rider`, or delete it at https://coder.acme.dev/settings/tokens."
	if got != want {
		t.Fatalf("%q", got)
	}
	if got := NotRevoked("https://coder.acme.dev", MethodOAuth, "", "Coder answered 500", time.Time{}); !strings.Contains(got, "OAuth2 apps page") {
		t.Fatalf("%q", got)
	}
	for _, method := range []string{MethodSession, MethodCLI} {
		if got := NotRevoked("https://coder.acme.dev", method, "", "x", time.Time{}); got != "" {
			t.Fatalf("%s is the person's own sign-in: %q", method, got)
		}
	}
}

func TestCLISession(t *testing.T) {
	f := newFakeCoder(t)
	dir := t.TempDir()
	t.Setenv("CODER_CONFIG_DIR", dir)
	c := NewCarrier(&memStore{})
	if _, _, err := c.Stage(context.Background(), f.url(), MethodCLI, "", false); code(err) != Disconnected {
		t.Fatalf("%v", err)
	}
	must(t, os.WriteFile(filepath.Join(dir, "url"), []byte(f.url()+"\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "session"), []byte("k2-session\n"), 0o600))
	_, cred, err := c.Stage(context.Background(), f.url(), MethodCLI, "", false)
	if err != nil || cred.Method != MethodCLI {
		t.Fatalf("%v %+v", err, cred)
	}
	must(t, os.WriteFile(filepath.Join(dir, "url"), []byte("https://other.example.com"), 0o600))
	if _, _, err := c.Stage(context.Background(), f.url(), MethodCLI, "", false); code(err) != Disconnected {
		t.Fatalf("%v", err)
	}
}

// approve is the person's Allow on Coder's consent page: a code for the address's challenge.
func (f *fakeCoder) approve(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	must(t, err)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") == "" {
		t.Fatalf("%s", address)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes["the-code"] = q.Get("code_challenge")
	return "the-code"
}

func TestOAuthWithAnAdminsAppAndWithRegistration(t *testing.T) {
	f := newFakeCoder(t)
	store := &memStore{}
	c := NewCarrier(store)
	ctx := context.Background()
	// The admin's confidential app: its secret stays here.
	address, state, err := c.Start(ctx, f.url(), "admin-app", "s3cret", false, "")
	must(t, err)
	if !strings.HasPrefix(address, f.url()+"/oauth2/authorize?") || !strings.Contains(address, "client_id=admin-app") ||
		strings.Contains(address, "s3cret") || f.registered != 0 {
		t.Fatalf("%s", address)
	}
	cred, err := c.Finish(ctx, "p1", state, f.approve(t, address), "")
	if err != nil || cred.Method != MethodOAuth || cred.UserID != "user-1" || cred.ClientSecret != "s3cret" || cred.Refresh == "" {
		t.Fatalf("%v %+v", err, cred)
	}
	// Near its end the access token is refreshed and the rotated pair kept before use.
	kept, _ := Kept(store.Values("p1"))
	c.Now = func() time.Time { return kept.ExpiresAt.Add(-time.Minute) }
	refreshed, err := c.Fresh(ctx, "p1")
	again, token := Kept(store.Values("p1"))
	if err != nil || !refreshed || again.Refresh == kept.Refresh || token == "" {
		t.Fatalf("%v %v %+v", refreshed, err, again)
	}
	c.Now = nil
	// Forgotten: the grant is revoked at the revocation endpoint.
	must(t, c.Revoke(ctx, "p1"))
	if len(f.revoked) != 1 || f.revoked[0] != again.Refresh {
		t.Fatalf("%v", f.revoked)
	}

	// No client: a public client is registered, PKCE only.
	address, state, err = c.Start(ctx, f.url(), "", "", false, "https://app.example.com")
	if err != nil || f.registered != 1 || !strings.Contains(address, "client_id=public-client") {
		t.Fatalf("%v %s", err, address)
	}
	// A wrong code uses it up; the state is spent too, so the person starts again.
	if _, err := c.Finish(ctx, "p2", state, "wrong", ""); err == nil || !strings.Contains(err.Error(), "start a new sign-in") {
		t.Fatalf("%v", err)
	}
	if _, err := c.Finish(ctx, "p2", state, "the-code", ""); code(err) != Expired {
		t.Fatalf("%v", err)
	}
	// Registration turned off: what an admin does.
	f.register = false
	if _, _, err := c.Start(ctx, f.url(), "", "", false, ""); code(err) != NeedsPermission ||
		!strings.Contains(err.Error(), "dynamic client registration") {
		t.Fatalf("%v", err)
	}
	// Cancel on the consent page.
	_, state, err = c.Start(ctx, f.url(), "admin-app", "s3cret", false, "")
	must(t, err)
	if _, err := c.Finish(ctx, "p3", state, "", "access_denied"); code(err) != Denied {
		t.Fatalf("%v", err)
	}
}

// An expired scoped token has no refresh: it is said expired, and a 401 then is expired.
func TestAnExpiredTokenIsExpired(t *testing.T) {
	f := newFakeCoder(t)
	store := &memStore{}
	c := NewCarrier(store)
	id, _, err := c.Stage(context.Background(), f.url(), MethodToken, "k1-scoped", false)
	must(t, err)
	_, _, err = c.Keep(context.Background(), "p1", id)
	must(t, err)
	c.Now = func() time.Time { return f.expires.Add(time.Hour) }
	if _, err := c.Fresh(context.Background(), "p1"); code(err) != Expired {
		t.Fatalf("%v", err)
	}
	if c.Refused("p1") != Expired || c.Refused("other") != "" {
		t.Fatal(c.Refused("p1"))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
