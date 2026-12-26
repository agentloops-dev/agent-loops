package connections

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

// fakeBotGitHub answers the manifest's conversion once, the installations and their tokens, and
// checks each JWT with the App's public key.
func validJWT(t *testing.T, header string, pub *rsa.PublicKey) bool {
	parts := strings.Split(strings.TrimPrefix(header, "Bearer "), ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
	}
	_ = json.Unmarshal(raw, &c)
	return c.Iss == "42" && c.Exp > time.Now().Unix() && c.Exp <= time.Now().Add(10*time.Minute).Unix()
}

func TestPlatformGitHubManifestAndVerifiedRepository(t *testing.T) {
	t.Parallel()

	start, err := NewPlatformGitHubStart("example", "https://console.example.org", "https://console.example.org/v1/platform/github/hook")
	if err != nil || !strings.HasPrefix(start.Action, "https://github.com/organizations/example/settings/apps/new?state=") {
		t.Fatalf("start = %+v, %v", start, err)
	}
	var manifest AppManifest
	if err := json.Unmarshal([]byte(start.Manifest), &manifest); err != nil || manifest.Public ||
		manifest.HookAttributes == nil || !manifest.HookAttributes.Active ||
		len(manifest.DefaultEvents) != 1 || manifest.DefaultEvents[0] != "pull_request" {
		t.Fatalf("manifest = %+v, %v", manifest, err)
	}

	key, keyPEM := testKey(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/app-manifests/code/conversions":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 42, "slug": "example-agents", "pem": keyPEM, "webhook_secret": "webhook-key",
				"owner": map[string]any{"id": 2, "login": "example", "type": "Organization"},
			})
		case "/app/installations", "/app/installations/3/access_tokens":
			if !validJWT(t, req.Header.Get("Authorization"), &key.PublicKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if req.URL.Path == "/app/installations" {
				_, _ = fmt.Fprint(w, `[{"id":3,"account":{"id":2,"login":"example","type":"Organization"}}]`)
			} else {
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, `{"token":"mock-installation-token","expires_at":"2026-12-21T10:00:00Z"}`)
			}
		case "/repos/example/repo":
			if req.Header.Get("Authorization") != "Bearer mock-installation-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = fmt.Fprint(w, `{"id":4,"owner":{"id":2}}`)
		default:
			http.NotFound(w, req)
		}
	}))
	defer api.Close()
	client := &AppClient{API: api.URL, HTTP: api.Client()}
	credential, err := client.ConvertPlatformGitHub(t.Context(), "code", "example", "hook")
	if err != nil || credential.Provider != GitHubPlatform || credential.Refresh != "webhook-key" || credential.Access != keyPEM {
		t.Fatalf("platform manifest conversion failed: %v", err)
	}
	app, installation, owner, repository, err := client.PlatformGitHubRepository(t.Context(), &credential, "example/repo")
	if err != nil || app != 42 || installation != 3 || owner != 2 || repository != 4 {
		t.Fatalf("verified IDs = %d %d %d %d, %v", app, installation, owner, repository, err)
	}
	if _, _, _, _, err := client.PlatformGitHubRepository(t.Context(), &credential, "foreign/repo"); err == nil {
		t.Fatal("verified a repository outside the installation organisation")
	}
}
