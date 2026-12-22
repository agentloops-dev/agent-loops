package controlplane

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

func TestGitHubPlatformWebhookCommitsVerifiedProjectRoutes(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemory()
	plane := startPlaneWith(t, st, controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	service := plane.s
	service.cfg.ProjectEventKafka = &ProjectEventKafkaConfig{}
	admin := service.localOwner()
	hook := records.NewUUID()
	const secret = "test-hook-secret"
	err = service.registerGitHubPlatformInstallation(t.Context(), admin, hook, gitHubPlatformInstallation{
		App: 3, Owner: 4, Installation: 5, Repositories: []int64{6},
	}, secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"p-first", "p-second", "p-other"} {
		_, err := service.records.ChangeProject(t.Context(), project, func(*records.Project) (*records.Project, error) {
			return &records.Project{ID: project, Name: project, Owner: admin, MadeAt: records.Now()}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if project != "p-other" {
			if _, err := service.registerGitHubProjectRoute(t.Context(), admin, project, hook, 6); err != nil {
				t.Fatal(err)
			}
		}
	}
	body := `{"action":"opened","installation":{"id":5},"organization":{"id":4},"repository":{"id":6},
	"pull_request":{"id":7,"number":8,"draft":false,"created_at":"2026-12-21T10:00:00Z","body":"PR_BODY_MUST_STAY_AT_GITHUB",
	"author_association":"MEMBER","user":{"login":"octocat","type":"User"},"head":{"repo":{"id":6}}}}`
	post := func(payload, key string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, gitHubWebhookBase+hook, strings.NewReader(payload))
		mac := hmac.New(sha256.New, []byte(key))
		_, _ = mac.Write([]byte(payload))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("X-GitHub-Event", "pull_request")
		w := httptest.NewRecorder()
		service.serveHTTP(w, req)
		return w.Code
	}

	if code := post(body, "different"); code != http.StatusForbidden {
		t.Fatalf("bad signature returned %d", code)
	}
	if code := post(strings.Replace(body, `"organization":{"id":4}`, `"organization":{"id":99}`, 1), secret); code != http.StatusForbidden {
		t.Fatalf("foreign organisation returned %d", code)
	}
	if entries, err := st.List(t.Context(), projectEventSegmentPrefix); err != nil || len(entries) != 0 {
		t.Fatalf("unverified deliveries staged %v, %v", entries, err)
	}
	for range 2 {
		if code := post(body, secret); code != http.StatusAccepted {
			t.Fatalf("verified delivery returned %d", code)
		}
	}
	entries, err := st.List(t.Context(), projectEventSegmentPrefix)
	if err != nil || len(entries) != 2 {
		t.Fatalf("verified delivery staged %v, %v", entries, err)
	}
	for _, entry := range entries {
		record, err := st.Get(t.Context(), entry.Key)
		if err != nil || record == nil {
			t.Fatalf("read staged event: %v", err)
		}
		data := string(record.Data)
		if !strings.Contains(data, "github.com:pr.opened:6:7") || strings.Contains(data, "PR_BODY_MUST_STAY_AT_GITHUB") {
			t.Fatalf("staged event has wrong data: %s", data)
		}
	}
	if service.records.Project("p-other").Events != nil {
		t.Fatal("project without a route received an event")
	}
}
