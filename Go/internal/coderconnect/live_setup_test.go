package coderconnect

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

// TestLiveCoderSetup sets up a real workspace on a real scratch Coder from this machine as
// its carrier (#9831): skipped unless CODER_LIVE_URL is set. CODER_LIVE_KIND is token (a
// scoped key with the operate set) or oauth (an access token from Coder OAuth, through an
// app the owner makes). CODER_LIVE_WORKSPACE is the member's workspace, whose agent runs where
// the install should go; CODER_LIVE_STOP=1 stops it first, so the start is proved too.
// CODER_LIVE_JOIN_URL, CODER_LIVE_JOIN_PIN and CODER_LIVE_JOIN_CODE are a scratch control
// plane's address, certificate pin and host code: the install line is the one a made machine
// gets. CODER_LIVE_CLI is the coder to run. Whether the machine joined is read from the
// control plane after.
func TestLiveCoderSetup(t *testing.T) {
	deployment, owner, member := os.Getenv("CODER_LIVE_URL"), os.Getenv("CODER_LIVE_OWNER"), os.Getenv("CODER_LIVE_MEMBER")
	if deployment == "" {
		t.Skip("no CODER_LIVE_URL")
	}
	ctx := context.Background()
	call := liveCaller(t, deployment)
	store := &memStore{}
	c := NewCarrier(store)
	c.Poll = time.Second
	cli := os.Getenv("CODER_LIVE_CLI")
	c.CLI = func() string { return cli }
	switch kind := os.Getenv("CODER_LIVE_KIND"); kind {
	case "token":
		var made struct {
			Key string `json:"key"`
		}
		if s := call(member, http.MethodPost, "/api/v2/users/me/keys/tokens", map[string]any{"token_name": "al-setup-" + time.Now().Format("150405"),
			"lifetime": int64(time.Hour), "scopes": OperateScopes}, &made); s != http.StatusCreated {
			t.Fatalf("token: %d", s)
		}
		id, _, err := c.Stage(ctx, deployment, MethodToken, made.Key, false)
		must(t, err)
		_, _, err = c.Keep(ctx, "p", id)
		must(t, err)
	case "oauth":
		var app struct {
			ID string `json:"id"`
		}
		callback := "http://127.0.0.1:1/callback"
		if s := call(owner, http.MethodPost, "/api/v2/oauth2-provider/apps", map[string]any{"name": "al-setup-" + time.Now().Format("150405"),
			"callback_url": callback}, &app); s != http.StatusCreated && s != http.StatusOK {
			t.Fatalf("app: %d", s)
		}
		defer call(owner, http.MethodDelete, "/api/v2/oauth2-provider/apps/"+app.ID, nil, nil)
		var secret struct {
			ClientSecret string `json:"client_secret_full"`
		}
		call(owner, http.MethodPost, "/api/v2/oauth2-provider/apps/"+app.ID+"/secrets", nil, &secret)
		c.RedirectURI = callback
		address, state, err := c.Start(ctx, deployment, app.ID, secret.ClientSecret, false, "")
		must(t, err)
		_, err = c.Finish(ctx, "p", state, consent(t, address, member), "")
		must(t, err)
		defer func() { must(t, c.Revoke(ctx, "p")) }()
	default:
		t.Fatalf("CODER_LIVE_KIND is token or oauth, not %q", kind)
	}
	cred, _ := Kept(store.Values("p"))
	t.Logf("%s credential for %s, scopes %v", cred.Method, cred.Username, cred.Scopes)

	name := os.Getenv("CODER_LIVE_WORKSPACE")
	var w Workspace
	if s := call(member, http.MethodGet, "/api/v2/users/me/workspace/"+name, nil, &w); s != http.StatusOK {
		t.Fatalf("workspace %s: %d", name, s)
	}
	if os.Getenv("CODER_LIVE_STOP") == "1" {
		if s := call(member, http.MethodPost, "/api/v2/workspaces/"+w.ID+"/builds", map[string]string{"transition": "stop"}, nil); s != http.StatusCreated {
			t.Fatalf("stop: %d", s)
		}
		for deadline := time.Now().Add(3 * time.Minute); ; {
			call(member, http.MethodGet, "/api/v2/workspaces/"+w.ID, nil, &w)
			if w.LatestBuild.Status == "stopped" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("not stopped: %s", w.LatestBuild.Status)
			}
			time.Sleep(time.Second)
		}
		t.Logf("stopped %s", name)
	}

	ask := SetupAsk{Operation: "live-" + time.Now().Format("150405"), Workspace: w.ID, Name: name, Owner: cred.UserID}
	began := time.Now()
	ready := c.Ready(ctx, "p", &ask)
	if ready.Reason != "" {
		t.Fatalf("ready: %+v", ready)
	}
	t.Logf("ready in %s: %+v", time.Since(began).Round(time.Second), ready)
	ask.Agent = ready.Agent
	ask.Command = controllink.FirstBootCommand(os.Getenv("CODER_LIVE_JOIN_URL"), os.Getenv("CODER_LIVE_JOIN_PIN"),
		os.Getenv("CODER_LIVE_JOIN_CODE")) + " '" + name + "'"
	began = time.Now()
	installed := c.Install(ctx, "p", &ask)
	if !installed.Checked || !installed.Installing {
		t.Fatalf("install: %+v", installed)
	}
	t.Logf("SSH check and install began in %s over coder ssh %s", time.Since(began).Round(time.Second), installed.Target)
	liveWatch(t, c, &ask)
	if entries, _ := os.ReadDir(os.TempDir()); len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "agents-coder-") {
				t.Fatalf("a CLI config folder is left: %s", e.Name())
			}
		}
	}
}

// liveWatch says how the install line ended (#9892) when CODER_LIVE_WATCH=1 or
// CODER_LIVE_INSTALL_FAILS=1: the latter is an install that is to fail there (a control plane
// with no host for the workspace), and the watch must say so.
func liveWatch(t *testing.T, c *Carrier, ask *SetupAsk) {
	t.Helper()
	fails := os.Getenv("CODER_LIVE_INSTALL_FAILS") == "1"
	if !fails && os.Getenv("CODER_LIVE_WATCH") != "1" {
		return
	}
	ask.Command = ""
	began := time.Now()
	watched := c.Watch(context.Background(), "p", ask)
	t.Logf("the install ended in %s: %+v", time.Since(began).Round(time.Second), watched)
	if !watched.Ended || (watched.Code == InstallFailed) != fails || fails && watched.Reason == "" {
		t.Fatalf("watch: %+v", watched)
	}
}

// liveCaller is one call to the scratch deployment with a token: its status, its JSON in into.
func liveCaller(t *testing.T, deployment string) func(token, method, path string, body, into any) int {
	return func(token, method, path string, body, into any) int {
		t.Helper()
		var reader io.Reader = http.NoBody
		if body != nil {
			data, _ := json.Marshal(body)
			reader = bytes.NewReader(data)
		}
		req, _ := http.NewRequestWithContext(context.Background(), method, deployment+path, reader) //nolint:gosec // G704: the scratch deployment the test is given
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
}
