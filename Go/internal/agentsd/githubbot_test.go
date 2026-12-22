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
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Make my agents' bot (#3858): the host gives the manifest, turns the code GitHub gave back into
// the App's key, keeps the key in its own store, and gives a client only the bot's name and
// where to install it.
func TestMakingTheAgentsBot(t *testing.T) {
	t.Parallel()

	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/app-manifests/the-code/conversions":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"id":42,"slug":"alexec-agents","owner":{"login":"alexec"},"pem":%q}`, pemText)
		case "/app/installations":
			fmt.Fprint(w, `[{"id":7,"account":{"login":"alexec","type":"User"},"repository_selection":"selected"}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	file := &connections.File{Path: filepath.Join(t.TempDir(), connections.FileName)}
	d.connStoreFor = func() (connections.Store, error) { return file, nil }
	d.newBotClient = func() *connections.BotClient { return &connections.BotClient{API: gh.URL, HTTP: gh.Client()} }

	if msg := c.callErr(t, 1, "connections/bot/start", map[string]any{}); !strings.Contains(msg, "Connect GitHub first") {
		t.Fatalf("with no GitHub: %q", msg)
	}
	_ = file.Put(connections.Connection{Provider: connections.GitHub, Login: "alexec", Access: "gho_x", ConnectedAt: time.Now()})

	var none wire.ConnectionBot
	mustUnmarshal(t, c.call(t, 2, "connections/bot", map[string]any{}), &none)
	if none.Made {
		t.Fatalf("a bot before one was made: %+v", none)
	}
	var s wire.ConnectionBotStart
	mustUnmarshal(t, c.call(t, 3, "connections/bot/start", map[string]any{"origin": "https://agentloops.dev"}), &s)
	if !strings.HasPrefix(s.Action, "https://github.com/settings/apps/new?state=") || !strings.Contains(s.Manifest, `"alexec-agents"`) || !strings.Contains(s.State, ".") {
		t.Fatalf("start: %+v", s)
	}
	if msg := c.callErr(t, 4, "connections/bot/complete", map[string]any{"state": "another", "code": "the-code"}); !strings.Contains(msg, "another request") {
		t.Fatalf("another state: %q", msg)
	}
	raw := c.call(t, 5, "connections/bot/complete", map[string]any{"state": s.State, "code": "the-code"})
	if strings.Contains(string(raw), "PRIVATE KEY") {
		t.Fatalf("the key went to the client: %s", raw)
	}
	var made wire.ConnectionBot
	mustUnmarshal(t, raw, &made)
	if !made.Made || deref(made.Name) != "alexec-agents[bot]" || deref(made.InstallURL) != "https://github.com/apps/alexec-agents/installations/new" {
		t.Fatalf("made: %s", raw)
	}
	kept, ok, _ := file.Get(connections.GitHubBot)
	if b, isBot := connections.BotOf(&kept); !ok || !isBot || b.PrivateKey != pemText || b.Person != "alexec" {
		t.Fatalf("kept: %+v", kept)
	}
	if msg := c.callErr(t, 6, "connections/bot/complete", map[string]any{"state": s.State, "code": "the-code"}); !strings.Contains(msg, "another request") {
		t.Fatalf("the same state twice: %q", msg)
	}

	raw = c.call(t, 7, "connections/bot", map[string]any{})
	var shown wire.ConnectionBot
	mustUnmarshal(t, raw, &shown)
	if strings.Contains(string(raw), "PRIVATE KEY") || !shown.Made || len(shown.Installations) != 1 || shown.Installations[0].Account != "alexec" {
		t.Fatalf("connections/bot: %s", raw)
	}
	var gone wire.ConnectionBot
	mustUnmarshal(t, c.call(t, 8, "connections/bot/remove", map[string]any{}), &gone)
	if _, ok, _ := file.Get(connections.GitHubBot); ok || gone.Made {
		t.Fatalf("removed: %+v", gone)
	}
}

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

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	creds := &connections.File{Path: filepath.Join(t.TempDir(), connections.FileName)}
	must(t, creds.Put(connections.Connection{Provider: connections.GitHubPlatform, Access: pemText, URL: "app-hook",
		Workspace: "example", Resource: "3", User: "4", Login: "project-app"}))
	d.connStoreFor = func() (connections.Store, error) { return creds, nil }
	d.newBotClient = func() *connections.BotClient { return &connections.BotClient{API: api.URL, HTTP: api.Client()} }
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1, wire.CapConnectorsGithubPlatform1} })
	folder := store.FolderURL(gitFolder(t, "https://github.com/example/repo"))
	c.call(t, 1, "folders/add", map[string]any{"folder": folder, "project": "p-github"})
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:repo")
	entry := wire.ProjectConnector{Name: "github", Revision: 1, TopicId: &topic,
		Definition: wire.ProjectConnectorDefinition{Kind: "github", Endpoint: "example/repo"}}
	agent := &wire.Agent{ID: store.NewUUID(), Cwd: folder}
	must(t, d.Store.Save(*agent))
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsConnectors.Name:
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{entry}}), nil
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
	must(t, d.editYoursLocked(func(rules *wire.PolicyRules) error {
		*rules = withToolLevel(*rules, "github", new(projectGitHubCommentTool), new(wire.ConnectorToolLevelAllow))
		return nil
	}))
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
