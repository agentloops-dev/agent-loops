package agentsd

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func mustUnmarshal(t testing.TB, raw json.RawMessage, into any) {
	t.Helper()
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
}

func TestApprovedProjectGitHubConnectorChecksGrantsAtExecution(t *testing.T) {
	t.Parallel()

	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	f := new(projectGitHubGrantFixture)
	api := httptest.NewServer(http.HandlerFunc(f.serve))
	defer api.Close()

	root := t.TempDir()
	d, c := start(t, root)
	defer d.Shutdown()
	// This machine is h-1, the project's leader: its reads are answered here (#10632).
	key, _ := joinHost(t, d, root)
	d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-1", 1, nil }
	creds := &connections.File{Path: filepath.Join(t.TempDir(), connections.FileName)}
	must(t, creds.Put(connections.Connection{Provider: connections.GitHubPlatform, Access: pemText, URL: "app-hook",
		Workspace: "example", Resource: "3", User: "4", Login: "project-app"}))
	d.connStoreFor = func() (connections.Store, error) { return creds, nil }
	d.newAppClient = func() *connections.AppClient { return &connections.AppClient{API: api.URL, HTTP: api.Client()} }
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1, wire.CapConnectorsGithubPlatform1} })
	folder := store.FolderURL(gitFolder(t, "https://github.com/example/repo"))
	c.call(t, 1, "folders/add", map[string]any{"folder": folder, "project": "p-github"})
	lockJoined(t, d, key)
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:repo")
	entry := wire.ProjectConnector{Name: "github", Revision: 1, TopicId: &topic,
		Definition: wire.ProjectConnectorDefinition{Kind: "github", Endpoint: "example/repo"}}
	agent := &wire.Agent{ID: store.NewUUID(), Cwd: folder}
	must(t, d.Store.Save(*agent))
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsConnectors.Name:
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{entry}}), nil
		case wire.CallProjectsCheckAction.Name:
			check := params.(*wire.ConnectorActionCheck)
			return mustRaw(f.level(&check.Action, agent.ID)), nil
		case wire.CallConnectorsGithubPlatformAccess.Name:
			request := params.(wire.GitHubPlatformAccess)
			route := wire.GitHubPlatformRoute{TopicId: string(topic), Target: new(wire.GitHubConnectorTarget(7, 6))}
			if request.Action != nil {
				route.Level = new(f.level(request.Action, agent.ID))
			}
			return mustRaw(route), nil
		default:
			return mustRaw(wire.Empty{}), nil
		}
	})
	d.heardProjects(wire.MachineProjects{Projects: []wire.ProjectTools{{
		ID: "p-github", Name: "Project", Connectors: []wire.ProjectConnector{entry},
	}}})
	if d.projectGitHubMCP(agent) != nil {
		t.Fatal("an unapproved GitHub connector was exposed to a session")
	}
	approvals := d.projectConnectorApprovals(store.FolderPath(folder))
	if len(approvals) != 1 {
		t.Fatalf("GitHub connector approvals: %v", approvals)
	}
	if _, err := d.answerConnector(t.Context(), store.FolderPath(folder), approvals[0].Key, approvals[0].Digest, true); err != nil {
		t.Fatal(err)
	}
	handler := d.projectGitHubMCP(agent)
	if handler == nil {
		t.Fatal("the approved connector was unavailable")
	}
	testServer := httptest.NewServer(handler)
	defer testServer.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: testServer.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 6 {
		t.Fatalf("tools/list: %v, %v", tools, err)
	}
	must(t, d.saveYourSettings(withToolLevel(cloneSettings(d.yourSettings()), "github", new(projectGitHubCommentTool), new(wire.ConnectorToolLevelAllow))))
	send := func(number int) (bool, error) {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
			Name: projectGitHubCommentTool, Arguments: projectGitHubComment{Number: number, Body: "Hello"},
		})
		return result != nil && !result.IsError, err
	}
	if ok, err := send(13); ok || f.comments.Load() != 0 {
		t.Fatalf("different pull request: %v, %v", ok, err)
	}
	f.revokeDuringRead.Store(true)
	if ok, err := send(12); ok || f.comments.Load() != 0 || !f.revoked.Load() {
		t.Fatalf("queued comment was not revoked before posting: %v, %v", ok, err)
	}
	f.revokeDuringRead.Store(false)
	f.revoked.Store(false)
	if ok, err := send(12); !ok || err != nil || f.comments.Load() != 1 {
		t.Fatalf("approved comment: %v, %v, sent %d", ok, err, f.comments.Load())
	}
	f.checkReads(t, session)
}

type projectGitHubGrantFixture struct {
	revokeDuringRead, revoked                atomic.Bool
	allowList, revokeDuringToken, foreignRow atomic.Bool
	comments, lists                          atomic.Int32
}

func (f *projectGitHubGrantFixture) level(action *wire.ConnectorActionUse, agent wire.UUID) wire.ConnectorToolLevel {
	if action.Kind != "session" || action.ID != string(agent) {
		return wire.ConnectorToolLevelOff
	}
	if !f.revoked.Load() && deref(action.Item) == "pr:12" &&
		action.Operation == (wire.ConnectorActionOperation{Name: wire.CallForgeComment.Name, Writes: true}) {
		return wire.ConnectorToolLevelAllow
	}
	if f.allowList.Load() && action.Item == nil && action.Operation == (wire.ConnectorActionOperation{Name: wire.CallForgeIssues.Name}) {
		return wire.ConnectorToolLevelAllow
	}
	return wire.ConnectorToolLevelOff
}

func (f *projectGitHubGrantFixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/app/installations":
		fmt.Fprint(w, `[{"id":7,"account":{"id":4,"login":"example","type":"Organization"},"repository_selection":"selected"}]`)
	case "/app/installations/7/access_tokens":
		if f.revokeDuringToken.Load() {
			f.allowList.Store(false)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"token":"test","expires_at":"2026-12-22T23:00:00Z"}`)
	case "/graphql":
		f.lists.Add(1)
		repository := "example/repo"
		if f.foreignRow.Load() {
			repository = "example/other"
		}
		fmt.Fprintf(w, `{"data":{"repository":{"l":{"totalCount":4,"edges":[{"node":{"number":2,"repository":{"nameWithOwner":%q}}}]}}}}`, repository)
	case "/repos/example/repo":
		fmt.Fprint(w, `{"id":6,"owner":{"id":4}}`)
	case "/repos/example/repo/pulls/12":
		if f.revokeDuringRead.Load() {
			f.revoked.Store(true)
		}
		fmt.Fprint(w, `{"number":12}`)
	case "/repos/example/repo/issues/12/comments":
		f.comments.Add(1)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":1}`)
	default:
		http.NotFound(w, r)
	}
}

func (f *projectGitHubGrantFixture) checkReads(t *testing.T, session *mcp.ClientSession) {
	t.Helper()
	list := func(tool string) *mcp.CallToolResult {
		t.Helper()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: map[string]any{}})
		must(t, err)
		return result
	}
	const issues = "list_issues"
	if result := list(issues); !result.IsError || f.lists.Load() != 0 {
		t.Fatalf("comment grant allowed a list: %+v", result)
	}
	f.allowList.Store(true)
	if result := list("list_pull_requests"); !result.IsError || f.lists.Load() != 0 {
		t.Fatalf("issue-list grant allowed a pull request list: %+v", result)
	}
	f.revokeDuringToken.Store(true)
	if result := list(issues); !result.IsError || f.lists.Load() != 0 {
		t.Fatalf("revoked grant reached GitHub: %+v", result)
	}
	f.revokeDuringToken.Store(false)
	f.allowList.Store(true)
	if result := list(issues); result.IsError || f.lists.Load() != 1 || !strings.Contains(string(mustRaw(result.StructuredContent)), `"total":4`) {
		t.Fatalf("approved issue list: %+v", result)
	}
	f.foreignRow.Store(true)
	if result := list(issues); !result.IsError || result.StructuredContent != nil || f.lists.Load() != 2 {
		t.Fatalf("a list with a foreign row exposed data or a count: %+v", result)
	}
}
