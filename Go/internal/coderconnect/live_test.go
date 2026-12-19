package coderconnect

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestLiveCoder runs the connect against a real scratch Coder deployment (#9829), as #7795
// and #9828 ran theirs: skipped unless CODER_LIVE_URL is set, with CODER_LIVE_OWNER (an
// owner's session token) and CODER_LIVE_MEMBER (a member's). It makes its own tokens and
// OAuth app, and revokes the tokens it keeps.
func TestLiveCoder(t *testing.T) {
	deployment, owner, member := os.Getenv("CODER_LIVE_URL"), os.Getenv("CODER_LIVE_OWNER"), os.Getenv("CODER_LIVE_MEMBER")
	if deployment == "" {
		t.Skip("no CODER_LIVE_URL")
	}
	ctx := context.Background()
	t.Setenv("CODER_CONFIG_DIR", t.TempDir())
	call := func(token, method, path string, body, into any) int {
		t.Helper()
		var reader *bytes.Reader
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
		req, _ := http.NewRequestWithContext(ctx, method, deployment+path, reader) //nolint:gosec // G704: the scratch deployment the test is given
		req.Header.Set("Coder-Session-Token", token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req) //nolint:gosec // G704: the scratch deployment the test is given
		must(t, err)
		defer res.Body.Close()
		if into != nil {
			_ = json.NewDecoder(res.Body).Decode(into)
		}
		return res.StatusCode
	}
	token := func(scopes ...string) string {
		var made struct {
			Key string `json:"key"`
		}
		name := "al-live-" + time.Now().Format("150405.000000")
		if s := call(member, http.MethodPost, "/api/v2/users/me/keys/tokens", map[string]any{"token_name": strings.ReplaceAll(name, ".", ""),
			"lifetime": int64(24 * time.Hour), "scopes": scopes}, &made); s != http.StatusCreated {
			t.Fatalf("token: %d", s)
		}
		return made.Key
	}

	found, err := Discover(ctx, nil, deployment, false)
	must(t, err)
	t.Logf("discovered %s %s", found.Deployment, *found.Version)
	for _, m := range found.Methods {
		t.Logf("  %s available=%v %s", m.Method, m.Available, deref(m.Reason))
	}
	if !found.Methods[0].Available || !found.Methods[1].Available {
		t.Fatalf("OAuth and scoped tokens are on: %+v", found.Methods)
	}

	store := &memStore{}
	c := NewCarrier(store)
	scoped := token(OperateScopes...)
	id, cred, err := c.Stage(ctx, deployment, MethodToken, scoped, false)
	must(t, err)
	t.Logf("scoped token: %s %v", cred.Username, cred.Capabilities)
	if _, _, err := c.Stage(ctx, deployment, MethodToken, scoped, true); code(err) != NeedsPermission {
		t.Fatalf("operate can't create: %v", err)
	}
	if _, _, err := c.Stage(ctx, deployment, MethodToken, token(CreateScopes...), true); err != nil {
		t.Fatalf("the create set: %v", err)
	}
	if _, _, err := c.Stage(ctx, deployment, MethodToken, member, false); code(err) != ScopeMissing {
		t.Fatalf("a session is not a scoped token: %v", err)
	}
	if _, cred, err := c.Stage(ctx, deployment, MethodSession, member, true); err != nil || !strings.HasSuffix(cred.Scopes[0], "all") {
		t.Fatalf("a session: %v %+v", err, cred)
	}
	_, err = c.Keep(ctx, "p1", id)
	must(t, err)
	rotated := token(OperateScopes...)
	id, _, err = c.Stage(ctx, deployment, MethodToken, rotated, false)
	must(t, err)
	_, err = c.Keep(ctx, "p1", id)
	must(t, err)
	// An operate token can't delete itself (no api_key scope): the revoke is said pending,
	// with Coder's token page, and the key works until it expires or the person deletes it.
	if err := c.Revoke(ctx, "p1"); err == nil || !strings.Contains(err.Error(), "/settings/tokens") {
		t.Fatalf("revoke: %v", err)
	}
	if call(rotated, http.MethodGet, "/api/v2/users/me", nil, nil) != http.StatusOK {
		t.Fatal("Coder now lets a scoped key delete itself: revoke it, and say so")
	}

	// OAuth with an admin's confidential app, consent given over HTTP with the member's session.
	var app struct {
		ID string `json:"id"`
	}
	callback := "http://127.0.0.1:1/callback"
	if s := call(owner, http.MethodPost, "/api/v2/oauth2-provider/apps", map[string]any{"name": "al-live-" + time.Now().Format("150405"),
		"callback_url": callback}, &app); s != http.StatusCreated && s != http.StatusOK {
		t.Fatalf("app: %d", s)
	}
	var secret struct {
		ClientSecret string `json:"client_secret_full"`
	}
	call(owner, http.MethodPost, "/api/v2/oauth2-provider/apps/"+app.ID+"/secrets", nil, &secret)
	c.RedirectURI = callback
	address, state, err := c.Start(ctx, deployment, app.ID, secret.ClientSecret, false, "")
	must(t, err)
	got, err := c.Finish(ctx, "p2", state, consent(t, address, member), "")
	must(t, err)
	t.Logf("oauth: %s %v expires %s", got.Username, got.Capabilities, got.ExpiresAt)
	kept, access := Kept(store.Values("p2"))
	if call(access, http.MethodGet, "/api/v2/workspaces?q=owner:me", nil, nil) != http.StatusOK {
		t.Fatal("the OAuth token in Coder-Session-Token does not list workspaces")
	}
	c.Now = func() time.Time { return kept.ExpiresAt.Add(-time.Minute) }
	refreshed, err := c.Fresh(ctx, "p2")
	if err != nil || !refreshed {
		t.Fatalf("refresh: %v %v", refreshed, err)
	}
	c.Now = nil
	_, access2 := Kept(store.Values("p2"))
	must(t, c.Revoke(ctx, "p2"))
	if call(access2, http.MethodGet, "/api/v2/users/me", nil, nil) != http.StatusUnauthorized {
		t.Fatal("the revoked grant's token still works")
	}
	call(owner, http.MethodDelete, "/api/v2/oauth2-provider/apps/"+app.ID, nil, nil)

	// No client: refused while dynamic registration is off, then a public client (#9828).
	if _, _, err := c.Start(ctx, deployment, "", "", false, ""); code(err) != NeedsPermission {
		t.Fatalf("registration off: %v", err)
	}
	if s := call(owner, http.MethodPut, "/api/v2/oauth2-provider/settings", map[string]any{"dynamic_client_registration_enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("settings: %d", s)
	}
	defer call(owner, http.MethodPut, "/api/v2/oauth2-provider/settings", map[string]any{"dynamic_client_registration_enabled": false}, nil)
	address, state, err = c.Start(ctx, deployment, "", "", false, "")
	must(t, err)
	got, err = c.Finish(ctx, "p3", state, consent(t, address, member), "")
	if err != nil || got.ClientSecret != "" || got.ClientID == "" {
		t.Fatalf("public client: %v %+v", err, got)
	}
	must(t, c.Revoke(ctx, "p3"))
}

// consent is the person's Allow on Coder's consent page, with their session: the page's
// CSRF token and cookie, then the form's POST, which answers with the callback and a code.
func consent(t *testing.T, address, session string) string {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	u, err := url.Parse(address)
	must(t, err)
	jar.SetCookies(u, []*http.Cookie{{Name: "coder_session_token", Value: session}}) //nolint:gosec // G124: a test client's cookie, never served
	h := &http.Client{Jar: jar, CheckRedirect: noRedirect}
	get, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, address, http.NoBody) //nolint:gosec // G704: the scratch deployment the test is given
	res, err := h.Do(get) //nolint:gosec // G704: the scratch deployment the test is given
	must(t, err)
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindSubmatch(page)
	if m == nil {
		t.Fatalf("no CSRF token on the consent page (%d)", res.StatusCode)
	}
	// A browser says the form is the page's own; over loopback http Coder's CSRF check
	// (which takes the request for https) needs that said.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, address, strings.NewReader(url.Values{"csrf_token": {html.UnescapeString(string(m[1]))}}.Encode())) //nolint:gosec // G704: the scratch deployment the test is given
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err = h.Do(req) //nolint:gosec // G704: the scratch deployment the test is given
	must(t, err)
	defer res.Body.Close()
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil || to.Query().Get("code") == "" {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 400))
		t.Fatalf("consent answered %d to %q: %s", res.StatusCode, res.Header.Get("Location"), body)
	}
	return to.Query().Get("code")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
