package agentsd

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10632: a project's GitHub reads are answered by the project leader. A machine with no GitHub App
// connection still serves the read tools and relays an Allow read to the leader; a leader without
// the connection reports no credential; no machine reads with another's credential.

type githubReadRig struct {
	d       *Daemon
	fixture *projectGitHubGrantFixture
	handler http.Handler
	agent   *wire.Agent
	peer    *ecdsa.PrivateKey
	state   *machinelock.State
	level   wire.ConnectorToolLevel
}

func newGitHubReadRig(t *testing.T, app bool) *githubReadRig {
	t.Helper()
	f := new(projectGitHubGrantFixture)
	f.allowList.Store(true)
	api := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(api.Close)
	root := t.TempDir()
	d, c := start(t, root)
	t.Cleanup(d.Shutdown)
	key, _ := joinHost(t, d, root)
	creds := &connections.File{Path: filepath.Join(t.TempDir(), connections.FileName)}
	if app {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
		must(t, creds.Put(connections.Connection{Provider: connections.GitHubPlatform, Access: pemText, URL: "app-hook",
			Workspace: "example", Resource: "3", User: "4", Login: "project-app"}))
	}
	d.connStoreFor = func() (connections.Store, error) { return creds, nil }
	d.newAppClient = func() *connections.AppClient { return &connections.AppClient{API: api.URL, HTTP: api.Client()} }
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1, wire.CapConnectorsGithubPlatform1} })
	folder := store.FolderURL(gitFolder(t, "https://github.com/example/repo"))
	c.call(t, 1, "folders/add", map[string]any{"folder": folder, "project": "p-github"})
	_, peer, state := lockJoined(t, d, key)
	topic := wire.VerifiedEventTopicId("urn:agentloops:topic:org:repo")
	entry := wire.ProjectConnector{Name: "github", Revision: 1, TopicId: &topic,
		Definition: wire.ProjectConnectorDefinition{Kind: "github", Endpoint: "example/repo"}}
	agent := &wire.Agent{ID: store.NewUUID(), Cwd: folder}
	must(t, d.Store.Save(*agent))
	d.SetControlAsk(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsConnectors.Name:
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{entry}}), nil
		case wire.CallConnectorsGithubPlatformAccess.Name:
			// The App's own route answer: only a machine with the connection gets here.
			return mustRaw(wire.GitHubPlatformRoute{TopicId: string(topic), Target: new(wire.GitHubConnectorTarget(7, 6)), Level: new(wire.ConnectorToolLevelAllow)}), nil
		default:
			return mustRaw(wire.Empty{}), nil
		}
	})
	d.heardProjects(wire.MachineProjects{Projects: []wire.ProjectTools{{ID: "p-github", Name: "Project", Connectors: []wire.ProjectConnector{entry}}}})
	approvals := d.projectConnectorApprovals(store.FolderPath(folder))
	if len(approvals) != 1 {
		t.Fatalf("GitHub connector approvals: %v", approvals)
	}
	if _, err := d.answerConnector(t.Context(), store.FolderPath(folder), approvals[0].Key, approvals[0].Digest, true); err != nil {
		t.Fatal(err)
	}
	r := &githubReadRig{d: d, fixture: f, agent: agent, peer: peer, state: state, level: wire.ConnectorToolLevelAllow}
	d.platformReads.level = func(context.Context, *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
		return r.level, nil
	}
	r.handler = d.projectGitHubMCP(agent)
	return r
}

func (r *githubReadRig) session(t *testing.T) *mcp.ClientSession {
	t.Helper()
	if r.handler == nil {
		t.Fatal("the GitHub connector was not served")
	}
	server := httptest.NewServer(r.handler)
	t.Cleanup(server.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: server.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestAGitHubReadOnAMachineWithoutTheAppGoesToTheLeader(t *testing.T) {
	t.Parallel()

	r := newGitHubReadRig(t, false)
	d := r.d
	// h-2 is the leader; this machine (h-1) has no GitHub App connection.
	d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-2", 3, nil }
	peer, state := r.peer, r.state
	var sent []*wire.ConnectorActionCheck
	d.platformReads.send = func(_ context.Context, call *wire.UserConnectorCall, check *wire.ConnectorActionCheck) (wire.UserConnectorReply, error) {
		sent = append(sent, check)
		if call.Leader != "h-2" || call.Generation != 3 || call.Connector != "github" || call.Caller != "h-1" {
			t.Errorf("the read names %+v", call)
		}
		body, _, err := userconnector.OpenCall(state, rawKey(peer), call)
		if err != nil || body.Tool != wire.CallForgeIssues.Name {
			t.Errorf("the leader opened %+v, %v", body, err)
		}
		sealed, err := userconnector.SealResult(peer, memberOf(t, state, call.Caller).SealingKey, call,
			&userconnector.Result{Content: json.RawMessage(`{"items":[],"total":9}`)})
		if err != nil {
			t.Fatal(err)
		}
		return wire.UserConnectorReply{Request: call.Request, Status: wire.UserConnectorStatusOk, Sealed: &sealed}, nil
	}
	session := r.session(t)
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("a machine with no App serves only the reads: %v, %v", tools, err)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{}})
	if err != nil || result.IsError || !strings.Contains(string(mustRaw(result.StructuredContent)), `"total":9`) {
		t.Fatalf("the leader's answer: %+v, %v", result, err)
	}
	if len(sent) != 1 || sent[0].Connector != "github" || sent[0].Action.Operation.Name != wire.CallForgeIssues.Name ||
		sent[0].Action.Operation.Writes || len(sent[0].Containers) != 1 || sent[0].Containers[0] != "example/repo" {
		t.Fatalf("the relayed check: %+v", sent)
	}
	if r.fixture.lists.Load() != 0 {
		t.Fatal("this machine read GitHub itself")
	}
	// An Ask level is not relayed (a read waits for no approval there), and this machine has
	// no connection of its own to ask with.
	r.level = wire.ConnectorToolLevelAsk
	if result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{}}); err != nil || !result.IsError || len(sent) != 1 {
		t.Fatalf("an Ask read: %+v, %v, sent %d", result, err, len(sent))
	}
	r.level = wire.ConnectorToolLevelOff
	if result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{}}); err != nil || !result.IsError || len(sent) != 1 {
		t.Fatalf("an Off read: %+v, %v, sent %d", result, err, len(sent))
	}
}

func TestAGitHubReadWhoseLeaderDoesNotAnswerIsUnavailable(t *testing.T) {
	t.Parallel()

	r := newGitHubReadRig(t, false)
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-2", 3, nil }
	r.d.platformReads.send = func(context.Context, *wire.UserConnectorCall, *wire.ConnectorActionCheck) (wire.UserConnectorReply, error) {
		msg := "no credential on the leader: this machine cannot read github."
		return wire.UserConnectorReply{Status: wire.UserConnectorStatusUnavailable, Message: &msg}, nil
	}
	result, err := r.session(t).CallTool(t.Context(), &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{}})
	if err != nil || !result.IsError || !strings.Contains(string(mustRaw(result.Content)), "no credential on the leader") {
		t.Fatalf("an unavailable leader: %+v, %v", result, err)
	}
	if r.fixture.lists.Load() != 0 {
		t.Fatal("a machine read GitHub for a leader that could not")
	}
}

func TestALeaderWithoutTheGitHubAppReportsNoCredentialAndReadsNothing(t *testing.T) {
	t.Parallel()

	r := newGitHubReadRig(t, false)
	check := r.leaderCheck(wire.CallForgeIssues.Name, nil)
	ctx := withPlatformCheck(withPlatformScope(t.Context(), "p-github", "github"), &check)
	if _, err := r.d.githubLeaderRead(ctx, wire.CallForgeIssues.Name, json.RawMessage(`{}`)); !errors.Is(err, ErrNoPlatformCredential) {
		t.Fatalf("a leader without the App did not report no credential: %v", err)
	}
	if r.d.platformReaderFor("p-github", "github") == nil {
		t.Fatal("the leader has no GitHub reader")
	}
	if r.fixture.lists.Load() != 0 {
		t.Fatal("GitHub was read with no credential")
	}
}

func (r *githubReadRig) leaderCheck(operation string, item *string) wire.ConnectorActionCheck {
	return wire.ConnectorActionCheck{Project: "p-github", Connector: "github", Revision: 1, Containers: []string{"example/repo"},
		Action: wire.ConnectorActionUse{Kind: "session", ID: string(r.agent.ID), Item: item, Operation: wire.ConnectorActionOperation{Name: operation}}}
}

func TestALeaderWithTheGitHubAppReadsOnlyWhatTheCheckNamesAfterCheckingTheLevelAgain(t *testing.T) {
	t.Parallel()

	r := newGitHubReadRig(t, true)
	ask := func(check wire.ConnectorActionCheck, operation string, request any) (json.RawMessage, error) {
		ctx := withPlatformCheck(withPlatformScope(t.Context(), "p-github", "github"), &check)
		return r.d.githubLeaderRead(ctx, operation, mustRaw(request))
	}
	list := r.leaderCheck(wire.CallForgeIssues.Name, nil)
	got, err := ask(list, wire.CallForgeIssues.Name, wire.ForgeListRequest{})
	if err != nil || !strings.Contains(string(got), `"total":4`) || r.fixture.lists.Load() != 1 {
		t.Fatalf("the leader's read: %s, %v", got, err)
	}
	// Not what the check names: another operation, a write, another repository.
	pulls := list
	pulls.Action.Operation.Name = wire.CallForgePulls.Name
	if _, err := ask(pulls, wire.CallForgeIssues.Name, wire.ForgeListRequest{}); err == nil {
		t.Error("a read ran under another operation's check")
	}
	if _, err := ask(r.leaderCheck(wire.CallForgeComment.Name, new("pr:12")), wire.CallForgeComment.Name, map[string]any{}); err == nil {
		t.Error("a write was answered as a read")
	}
	other := list
	other.Containers = []string{"example/other"}
	if _, err := ask(other, wire.CallForgeIssues.Name, wire.ForgeListRequest{}); err == nil {
		t.Error("another repository was read")
	}
	if r.fixture.lists.Load() != 1 {
		t.Fatalf("a refused read reached GitHub: %d lists", r.fixture.lists.Load())
	}
	// The level is checked again once the leader holds its token: a read whose grant was
	// revoked meanwhile never reaches GitHub.
	r.level = wire.ConnectorToolLevelOff
	if _, err := ask(list, wire.CallForgeIssues.Name, wire.ForgeListRequest{}); err == nil || r.fixture.lists.Load() != 1 {
		t.Fatalf("a revoked read ran: %v, %d lists", err, r.fixture.lists.Load())
	}
}
