package controlplane

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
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

func TestGitHubProjectForgeUsesRegisteredExecutor(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	var sent atomic.Int32
	p.asked = func(_ string, method string, raw json.RawMessage) (any, bool) {
		var ask wire.ForgeProjectExecute
		if method != wire.CallForgeExecuteProject.Name || json.Unmarshal(raw, &ask) != nil {
			return nil, false
		}
		sent.Add(1)
		if ask.Project != "project" || ask.Repository != "example/repo" || ask.Operation != wire.CallForgeComment.Name {
			return controllink.AskFailure{Code: invalidParams, Message: "unexpected executor request"}, true
		}
		return wire.ForgeDone{URL: new("https://github.com/example/repo/pull/12#issuecomment-1")}, true
	}
	hostHello := fakeHello("GITHUB-APP")
	hostHello.Capabilities = append(hostHello.Capabilities, wire.CapConnectorsGithubPlatform1)
	host := p.hostSaying(hostHello, nil).member.Host
	p.waitFor(func() bool { return p.s.router.Holds(host) }, "GitHub executor connected")
	joined := wire.ProjectsJoined{Folders: []wire.JoinedFolder{
		{Project: "project", Name: "Project", Folder: "file:///project", Origin: new("https://github.com/example/repo")},
	}}
	busSay[wire.MachineProjects](t, p, host, "projects/joined", joined)
	admin := p.s.ownerOf(host)
	caller := Caller{Person: admin, Kind: records.KindMac}
	comment := func(ref string) error {
		t.Helper()
		params, _ := json.Marshal(wire.ForgeCommentRequest{
			Project: new("project"), Node: wire.LineageNode{Kind: "pr", Ref: ref}, Body: "A project comment",
		})
		_, err := p.s.methods.Handle("forge/projectComment", params, caller)
		return err
	}
	var rpc *RPCError
	const ref = "github:pr:example/repo#12"
	if err := comment(ref); !errors.As(err, &rpc) || rpc.Code != methodNotFound {
		t.Fatalf("project without route: %v", err)
	}
	_, err = p.s.registerGitHubPlatform(t.Context(), host, wire.GitHubPlatformRegister{
		Hook: records.NewUUID(), App: 3, Owner: 4, Installation: 5, Repositories: []int64{6},
		Repository: 6, RepositoryName: "example/repo", ProjectId: "project", WebhookSecret: "test-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := comment("github:pr:example/other#12"); !errors.As(err, &rpc) || rpc.Code != notPermitted {
		t.Fatalf("foreign repository: %v", err)
	}
	if err := comment(ref); err != nil || sent.Load() != 1 {
		t.Fatalf("one comment should reach the registered executor: sent=%d, error=%v", sent.Load(), err)
	}
	p.s.router.CloseLocal(host)
	if err := comment(ref); !errors.As(err, &rpc) || rpc.Code != storeUnavailable || sent.Load() != 1 {
		t.Fatalf("unavailable executor: sent=%d, error=%v", sent.Load(), err)
	}
	list, _ := json.Marshal(wire.ForgeListAllRequest{Project: new("project"), Kind: "pulls"})
	if _, err := p.s.methods.Handle("forge/projectList", list, caller); !errors.As(err, &rpc) || rpc.Code != storeUnavailable {
		t.Fatalf("unavailable project list: %v", err)
	}
}
