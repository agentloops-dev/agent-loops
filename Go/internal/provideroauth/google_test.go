package provideroauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle is Google's OAuth for a Desktop client (#9935), as Google documents it: PKCE
// with the client's secret on the code and on each refresh, a refresh that keeps the refresh
// token (no new one), invalid_grant (400) for a refresh token that is revoked or expired,
// a revoke of the refresh token that ends the whole grant, and userinfo for the email.
type fakeGoogle struct {
	mu      sync.Mutex
	codes   map[string]string // code: its challenge
	access  map[string]bool
	refresh map[string]bool
	n       int
	// scope is what the person allows on the consent page (Google lets them clear boxes).
	scope   string
	revokes []string
}

const (
	fakeGoogleClient = "client-1.apps.googleusercontent.com"
	fakeGoogleSecret = "GOCSPX-fake" //nolint:gosec // G101: the fake's client
)

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	refuse := func(code string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"error":%q}`, code)
	}
	switch r.URL.Path {
	case "/token":
		if r.Form.Get("client_id") != fakeGoogleClient || r.Form.Get("client_secret") != fakeGoogleSecret {
			refuse("invalid_client")
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			challenge, ok := f.codes[r.Form.Get("code")]
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				refuse("invalid_grant")
				return
			}
			delete(f.codes, r.Form.Get("code"))
			f.n++
			a, rt := fmt.Sprintf("ya29.access-%d", f.n), fmt.Sprintf("1//refresh-%d", f.n)
			f.access[a], f.refresh[rt] = true, true
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": a, "refresh_token": rt, "expires_in": 3599,
				"scope": f.scope, "token_type": "Bearer", "id_token": "header.payload.signature"})
		case "refresh_token":
			if !f.refresh[r.Form.Get("refresh_token")] {
				refuse("invalid_grant")
				return
			}
			f.n++
			a := fmt.Sprintf("ya29.access-%d", f.n)
			f.access[a] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": a, "expires_in": 3599, "scope": f.scope,
				"token_type": "Bearer"})
		}
	case "/revoke":
		token := r.Form.Get("token")
		f.revokes = append(f.revokes, token)
		switch {
		case f.refresh[token]:
			// The grant goes: every token of it stops.
			f.refresh, f.access = map[string]bool{}, map[string]bool{}
		case f.access[token]:
			delete(f.access, token)
		default:
			refuse("invalid_token")
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case "/userinfo":
		if !f.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": "1", "email": "alex@example.com", "email_verified": true})
	default:
		http.NotFound(w, r)
	}
}

// approve is the person choosing Allow on Google's consent page for address: a code.
func (f *fakeGoogle) approve(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != fakeGoogleClient || q.Get("state") == "" {
		t.Fatalf("the address is not a PKCE request for the client: %s", address)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	code := fmt.Sprintf("4/code-%d", len(f.codes)+f.n+1)
	f.codes[code] = q.Get("code_challenge")
	return code
}

func googleCarrier(t *testing.T) (*Carrier, *fakeGoogle, *memStore, *clock) {
	t.Helper()
	fake := &fakeGoogle{codes: map[string]string{}, access: map[string]bool{}, refresh: map[string]bool{},
		scope: GoogleComputeScope + " " + GoogleProjectsScope + " openid https://www.googleapis.com/auth/userinfo.email"}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	flow := Google()
	flow.ClientID, flow.ClientSecret = fakeGoogleClient, fakeGoogleSecret
	flow.Authorize, flow.Token, flow.Revoke, flow.UserInfo = server.URL+"/authorize", server.URL+"/token",
		server.URL+"/revoke", server.URL+"/userinfo"
	store := &memStore{}
	now := &clock{now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	c := &Carrier{Store: store, Flows: map[string]*Flow{flow.Preset: flow}, HTTP: server.Client(), Now: now.Now}
	return c, fake, store, now
}

// A build with no Google client has no Google sign-in: Start says what to use instead,
// and nothing is kept (#9935).
func TestGoogleWithNoClientSaysSo(t *testing.T) {
	c := NewCarrier(&memStore{})
	if GoogleClientID != "" {
		t.Skip("this build has a Google client")
	}
	_, _, err := c.Start("gcp-compute-api", "")
	if err == nil || !strings.Contains(err.Error(), "no Google sign-in yet") || !strings.Contains(err.Error(), "service account key") {
		t.Fatalf("Start with no client = %v", err)
	}
	if len(c.pending) != 0 {
		t.Fatal("a start with no client kept a verifier")
	}
}

// Connect Google: the consent page asks for the narrow scopes, offline, with consent each
// time; the code is spent with the client's secret; the email comes from userinfo; the
// tokens are kept under the provider (spec §2, §3.2).
func TestGoogleConnects(t *testing.T) {
	c, fake, store, _ := googleCarrier(t)
	address, state, err := c.Start("gcp-compute-api", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(address)
	q := u.Query()
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Errorf("the consent page does not ask for a refresh token: %s", address)
	}
	scopes := strings.Fields(q.Get("scope"))
	for _, want := range []string{GoogleComputeScope, GoogleProjectsScope, "openid", "email"} {
		if !strings.Contains(" "+q.Get("scope")+" ", " "+want+" ") {
			t.Errorf("scope %q is not asked for: %v", want, scopes)
		}
	}
	if strings.Contains(q.Get("scope"), "cloud-platform") || q.Get("client_secret") != "" {
		t.Errorf("the consent page asks for too much, or shows the secret: %s", address)
	}
	connected, err := c.Finish(context.Background(), "google-1", state, fake.approve(t, address), "")
	if err != nil {
		t.Fatal(err)
	}
	if connected.Account != "alex@example.com" || connected.Team != "" {
		t.Errorf("connected = %+v", connected)
	}
	kept := store.Values("google-1")
	if kept["GOOGLE_OAUTH_ACCESS_TOKEN"] != "ya29.access-1" || kept["GOOGLE_OAUTH_REFRESH_TOKEN"] != "1//refresh-1" ||
		kept["GOOGLE_OAUTH_EXPIRES_AT"] != "2026-12-19T12:59:59Z" || !strings.Contains(kept["GOOGLE_OAUTH_SCOPE"], GoogleComputeScope) {
		t.Errorf("kept = %v", kept)
	}
	if len(connected.SecretNames) != 4 {
		t.Errorf("secret names = %v", connected.SecretNames)
	}
}

// A person who clears the Compute Engine box gets scope_missing, and the grant is revoked.
func TestGoogleWithoutComputeIsScopeMissing(t *testing.T) {
	c, fake, store, _ := googleCarrier(t)
	fake.scope = "openid https://www.googleapis.com/auth/userinfo.email"
	address, state, err := c.Start("gcp-compute-api", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Finish(context.Background(), "google-1", state, fake.approve(t, address), "")
	var f *Failure
	if !errors.As(err, &f) || f.Code != ScopeMissing || !strings.Contains(f.Words, GoogleComputeScope) {
		t.Fatalf("Finish = %v", err)
	}
	if len(store.Values("google-1")) != 0 || len(fake.refresh) != 0 || len(fake.revokes) != 1 {
		t.Errorf("kept %v, grants %v, revokes %v", store.Values("google-1"), fake.refresh, fake.revokes)
	}
}

// The access token is refreshed with the client before it ends; Google keeps the refresh
// token, which stays. A refresh token Google refuses (invalid_grant) is disconnected.
func TestGoogleRefreshesAndDisconnects(t *testing.T) {
	c, fake, store, now := googleCarrier(t)
	address, state, _ := c.Start("gcp-compute-api", "")
	if _, err := c.Finish(context.Background(), "google-1", state, fake.approve(t, address), ""); err != nil {
		t.Fatal(err)
	}
	now.add(56 * time.Minute)
	refreshed, err := c.Fresh(context.Background(), "google-1")
	if err != nil || !refreshed {
		t.Fatalf("Fresh = %v, %v", refreshed, err)
	}
	kept := store.Values("google-1")
	access, refresh := kept["GOOGLE_OAUTH_ACCESS_TOKEN"], kept["GOOGLE_OAUTH_REFRESH_TOKEN"]
	if access != "ya29.access-2" || refresh != "1//refresh-1" { //nolint:gosec // G101: the fake's tokens
		t.Errorf("kept after the refresh = %v", kept)
	}
	// The person removes Agent Loops in their Google Account.
	fake.mu.Lock()
	fake.refresh = map[string]bool{}
	fake.mu.Unlock()
	now.add(56 * time.Minute)
	_, err = c.Fresh(context.Background(), "google-1")
	var f *Failure
	if !errors.As(err, &f) || f.Code != Disconnected {
		t.Fatalf("Fresh after the grant went = %v", err)
	}
}

// Remove revokes the refresh token once: that ends Google's grant, so the access token is
// not revoked after it (spec §3.2).
func TestGoogleRevokesTheGrant(t *testing.T) {
	c, fake, _, _ := googleCarrier(t)
	address, state, _ := c.Start("gcp-compute-api", "")
	if _, err := c.Finish(context.Background(), "google-1", state, fake.approve(t, address), ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Revoke(context.Background(), "google-1"); err != nil {
		t.Fatal(err)
	}
	if len(fake.revokes) != 1 || fake.revokes[0] != "1//refresh-1" || len(fake.access) != 0 {
		t.Errorf("revokes = %v, access left %v", fake.revokes, fake.access)
	}
}
