package controlplane

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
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
	service.cfg.ProjectEvents = true
	admin := service.localOwner()
	hook := records.NewUUID()
	const secret = "test-hook-secret"
	err = service.registerGitHubPlatformInstallation(t.Context(), admin, hook, &gitHubPlatformInstallation{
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
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, gitHubWebhookBase+hook, strings.NewReader(payload))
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

func TestGitHubProjectForgeUsesRegisteredExecutorAcrossCopies(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st, key := store.NewMemory(), controllink.NewPrivateKey()
	setup := func(cfg *Config) { cfg.SecretKeeper = keeper }
	p, front := startCopyWith(t, st, key, setup), startCopyWith(t, st, key, setup)
	front.waitFor(func() bool { return len(front.s.mesh.peers()) == 1 }, "the executor's copy connected")
	wantTarget := wire.GitHubConnectorTarget(5, 6)
	var sent, lists atomic.Int32
	var foreign atomic.Bool
	p.asked = func(_ string, method string, raw json.RawMessage) (any, bool) {
		var ask wire.ForgeProjectExecute
		if method != wire.CallForgeExecuteProject.Name || json.Unmarshal(raw, &ask) != nil {
			return nil, false
		}
		if ask.Project != "project" || ask.Repository != "example/repo" ||
			ask.Target == nil || *ask.Target != wantTarget {
			return controllink.AskFailure{Code: invalidParams, Message: "unexpected executor request"}, true
		}
		if ask.Operation == wire.CallForgeIssues.Name {
			lists.Add(1)
			return githubProjectForgeTestList(foreign.Load()), true
		}
		if ask.Operation != wire.CallForgeComment.Name {
			return controllink.AskFailure{Code: invalidParams, Message: "unexpected executor operation"}, true
		}
		sent.Add(1)
		return wire.ForgeDone{URL: new("https://github.com/example/repo/pull/12#issuecomment-1")}, true
	}
	hostHello := fakeHello("GITHUB-APP")
	hostHello.Capabilities = append(hostHello.Capabilities, wire.CapConnectorsGithubPlatform1)
	host := p.hostSaying(hostHello, nil).member.Host
	p.waitFor(func() bool {
		machine := p.s.records.Host(host)
		return machine != nil && slices.Contains(hostCapabilities(machine), wire.CapConnectorsGithubPlatform1) && p.s.router.Holds(host)
	}, "GitHub executor connected and sent its capability")
	front.waitFor(func() bool {
		return front.s.records.Host(host) != nil && front.s.router.Reaches(host) && !front.s.router.Holds(host)
	}, "the front copy can reach the executor")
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
		_, err := front.s.methods.Handle("forge/projectComment", params, caller)
		return err
	}
	checkCode := func(step string, err error, code int) {
		t.Helper()
		var rpc *RPCError
		if !errors.As(err, &rpc) || rpc.Code != code {
			t.Fatalf("%s: got %v, want RPC code %d", step, err, code)
		}
	}
	const ref = "github:pr:example/repo#12"
	checkCode("project without route", comment(ref), methodNotFound)
	hook := records.NewUUID()
	registered, err := p.s.registerGitHubPlatform(t.Context(), host, &wire.GitHubPlatformRegister{
		Hook: hook, App: 3, Owner: 4, Installation: 5, Repositories: []int64{6},
		Repository: 6, RepositoryName: "example/repo", ProjectId: "project", WebhookSecret: "test-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	checkCode("comment without grant", comment(ref), notPermitted)
	rawGrants, err := front.s.methods.Handle(wire.CallProjectsActionGrants.Name, json.RawMessage(`{"project":"project"}`), caller)
	options, ok := rawGrants.(wire.ConnectorActionGrants)
	if err != nil || !ok || len(options.Destinations) != 1 || options.Destinations[0].Target != wantTarget {
		t.Fatalf("read grant options: %+v, %v", rawGrants, err)
	}
	grant := wire.ConnectorActionGrant{
		ID: records.NewUUID(), Connector: "github", Connection: gitHubPlatformConnection(hook), Revision: options.Destinations[0].Revision,
		Caller: wire.ConnectorActionCaller{Kind: "person", ID: admin, Person: admin,
			Scope: wire.ProjectDeliveryScope{ProjectId: "project", OrganisationId: wire.VerifiedEventTopicId(registered.TopicId).Organisation()}},
		Operation: wire.ConnectorActionOperation{Name: wire.CallForgeComment.Name, Writes: true},
		Target:    wantTarget, Level: wire.ConnectorToolLevelAsk,
	}
	grant.Target.Item = new("pr:12")
	approve := wire.ConnectorActionGrantSet{Project: "project", ID: grant.ID, Grant: &grant}
	saved, err := front.s.setProjectActionGrant(t.Context(), admin, &approve)
	if err != nil || saved.Revision != 1 || len(saved.Grants) != 1 {
		t.Fatalf("save grant: %+v, %v", saved, err)
	}
	checkCode("foreign repository", comment("github:pr:example/other#12"), notPermitted)
	checkCode("foreign pull request", comment("github:pr:example/repo#13"), notPermitted)
	if err := comment(ref); err != nil || sent.Load() != 1 {
		t.Fatalf("one comment should reach the registered executor: sent=%d, error=%v", sent.Load(), err)
	}
	checkGitHubProjectForgeList(t, front.s, caller, &grant, saved.Revision, &foreign, &lists, checkCode)
	p.s.router.CloseLocal(host)
	checkCode("unavailable executor", comment(ref), storeUnavailable)
	list, _ := json.Marshal(wire.ForgeListAllRequest{Project: new("project"), Kind: "pulls"})
	_, err = front.s.methods.Handle("forge/projectList", list, caller)
	checkCode("project list without a grant", err, notPermitted)
	revoke := wire.ConnectorActionGrantSet{Project: "project", ID: grant.ID, Revision: saved.Revision + 1}
	if _, err := front.s.setProjectActionGrant(t.Context(), admin, &revoke); err != nil {
		t.Fatalf("revoke grant: %v", err)
	}
	_, err = front.s.setProjectActionGrant(t.Context(), admin, &approve)
	checkCode("old approval after revocation", err, invalidParams)
	checkCode("comment after revocation", comment(ref), notPermitted)
	if sent.Load() != 1 {
		t.Fatalf("sent %d comments, want one", sent.Load())
	}
}

func githubProjectForgeTestList(foreign bool) wire.ForgeList {
	repo := "example/repo"
	if foreign {
		repo = "example/other"
	}
	return wire.ForgeList{Scopes: []string{"github:example/repo"}, Total: new(int64(4)),
		Items: []wire.ForgeItem{{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:" + repo + "#2"}}}}
}

func checkGitHubProjectForgeList(t *testing.T, front *Service, caller Caller, grant *wire.ConnectorActionGrant,
	revision int64, foreign *atomic.Bool, lists *atomic.Int32, checkCode func(string, error, int)) {
	t.Helper()
	listIssues := func() (any, error) {
		return front.methods.Handle("forge/projectIssues", json.RawMessage(`{"project":"project"}`), caller)
	}
	_, err := listIssues()
	checkCode("comment grant cannot read the issues list", err, notPermitted)
	readGrant := *grant
	readGrant.ID = records.NewUUID()
	readGrant.Target.Item = nil
	readGrant.Operation = wire.ConnectorActionOperation{Name: wire.CallForgeIssues.Name}
	if _, err := front.setProjectActionGrant(t.Context(), caller.Person, &wire.ConnectorActionGrantSet{
		Project: "project", ID: readGrant.ID, Grant: &readGrant, Revision: revision,
	}); err != nil {
		t.Fatalf("save read grant: %v", err)
	}
	answer, err := listIssues()
	if raw, _ := json.Marshal(answer); err != nil || !strings.Contains(string(raw), `"total":4`) || lists.Load() != 1 {
		t.Fatalf("scoped list: %s, %v", raw, err)
	}
	foreign.Store(true)
	answer, err = listIssues()
	checkCode("foreign row rejects the whole list and its count", err, storeUnavailable)
	if raw, _ := json.Marshal(answer); strings.Contains(string(raw), `"total"`) || lists.Load() != 2 {
		t.Fatalf("rejected list returned a count: %s", raw)
	}
}

func TestSlackPlatformWebhookSeparatesChannelAndSender(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemory()
	p := startPlaneWith(t, st, controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	p.s.cfg.ProjectEvents = true
	host := p.host("SLACK-APP").member.Host
	const secret = "test-slack-signing-secret"
	hook := records.NewUUID()
	origin := p.s.ownerOf(host)
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
		Folders: []wire.JoinedFolder{
			{Project: "first-slack", Name: "First Slack", Folder: "file:///first-slack"},
			{Project: "second-slack", Name: "Second Slack", Folder: "file:///second-slack"},
		},
	})
	for project, channel := range map[string]string{"first-slack": "C111", "second-slack": "C222"} {
		route, err := p.s.registerSlackPlatform(t.Context(), host, &wire.SlackPlatformRegister{
			ProjectId: project, Hook: hook, App: "A123", Workspace: "T123", Bot: "B123", Channel: channel, WebhookSecret: secret,
			BotTokenSecret: new("SLACK_BOT_TOKEN"),
		})
		if err != nil || route.TopicId == "" {
			t.Fatalf("register %s: %+v, %v", project, route, err)
		}
		connectors, err := p.s.machineProjectConnectors(t.Context(), host, project)
		if err != nil || len(connectors.Connectors) != 1 || connectors.Connectors[0].Definition.Endpoint != "T123/"+channel+"/A123/B123" {
			t.Fatalf("registered tool scope for %s: %+v, %v", project, connectors, err)
		}
	}
	link := linkRecord{Channel: "slack", Identity: "T123/U111", User: origin, ApprovedBy: origin, ApprovedAt: records.Now()}
	raw, err := records.Encode(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), linkKey(link.Channel, link.Identity), raw, store.Absent); err != nil {
		t.Fatal(err)
	}
	signed := func(body, key string) *httptest.ResponseRecorder {
		t.Helper()
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, slackWebhookBase+hook, strings.NewReader(body))
		if strings.HasPrefix(body, "payload=") {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		mac := hmac.New(sha256.New, []byte(key))
		_, _ = fmt.Fprintf(mac, "v0:%s:%s", ts, body)
		req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("X-Slack-Request-Timestamp", ts)
		w := httptest.NewRecorder()
		p.s.serveHTTP(w, req)
		return w
	}
	makeEvent := func(workspace, sender, channel string) string {
		return fmt.Sprintf(`{"type":"event_callback","team_id":%q,"api_app_id":"A123","event_id":"Ev123",
			"event":{"type":"message","channel":%q,"user":%q,"ts":"1797907200.123456","text":"PRIVATE_SLACK_MESSAGE"}}`,
			workspace, channel, sender)
	}
	verified := makeEvent("T123", "U111", "C111")
	if result := signed(verified, "wrong"); result.Code != http.StatusForbidden {
		t.Fatalf("bad signature: %d", result.Code)
	}
	if result := signed(makeEvent("T999", "U111", "C111"), secret); result.Code != http.StatusForbidden {
		t.Fatalf("foreign workspace: %d", result.Code)
	}
	for _, delivery := range []string{makeEvent("T123", "U999", "C111"), makeEvent("T123", "U111", "C999")} {
		if result := signed(delivery, secret); result.Code != http.StatusOK {
			t.Fatalf("unrouted message: %d %s", result.Code, result.Body)
		}
	}
	if segments, err := st.List(t.Context(), projectEventSegmentPrefix); err != nil || len(segments) != 0 {
		t.Fatalf("an unauthorised sender or channel created events: %v, %v", segments, err)
	}
	if result := signed(`{"type":"url_verification","challenge":"challenge123"}`, secret); result.Code != http.StatusOK || result.Body.String() != "challenge123" {
		t.Fatalf("verified challenge: %d %q", result.Code, result.Body.String())
	}
	for range 2 {
		if result := signed(verified, secret); result.Code != http.StatusOK {
			t.Fatalf("legitimate message: %d %s", result.Code, result.Body)
		}
	}
	segments, err := st.List(t.Context(), projectEventSegmentPrefix)
	if err != nil || len(segments) != 1 {
		t.Fatalf("expected one durable event for the selected channel: %v, %v", segments, err)
	}
	object, err := st.Get(t.Context(), segments[0].Key)
	if err != nil || object == nil || !strings.Contains(string(object.Data), "first-slack") ||
		strings.Contains(string(object.Data), "second-slack") || strings.Contains(string(object.Data), "PRIVATE_SLACK_MESSAGE") {
		t.Fatalf("Slack routing or payload: %+v, %v", object, err)
	}
	checkSlackProjectAnswer(t, p, host, func(payload string) int { return signed(payload, secret).Code })
}

func checkSlackProjectAnswer(t *testing.T, p *plane, host string, deliver func(string) int) {
	t.Helper()
	ctx := t.Context()
	const project, channel = "first-slack", "C111"
	current, err := p.s.readEventProject(ctx, project)
	if err != nil || current == nil || len(current.Connectors) != 1 {
		t.Fatalf("read the Slack question connector: %v", err)
	}
	connector := current.Connectors[0]
	topic := *connector.TopicId
	dest, route := projectSlackDestination(current, connector.Name)
	if dest == nil {
		t.Fatal("the Slack project has no verified destination")
	}
	scope := wire.ProjectDeliveryScope{ProjectId: project, OrganisationId: topic.Organisation()}
	session := records.NewUUID()
	question := wire.ProjectChatQuestionWait{ID: wire.ProjectChatQuestionPrefix + records.NewUUID(), Session: wire.UUID(session)}
	stamp := strconv.FormatInt(time.Now().Add(time.Second).Unix(), 10) + ".000001"
	post := wire.ProjectChatQuestionPost{Scope: scope, TopicId: topic, Connector: connector.Name, Provider: slackmcp.Provider,
		Revision: connector.Revision, Question: question, Space: channel, Options: []string{"0", "1"},
		Caller: wire.ConnectorActionUse{Kind: "session", ID: session}}
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: connector.Name, Connection: dest.Connection,
		Revision: connector.Revision, Level: wire.ConnectorToolLevelAllow, Target: dest.Target,
		Operation: wire.ConnectorActionOperation{Name: slackmcp.ProjectAskQuestion, Writes: true},
		Caller:    wire.ConnectorActionCaller{Kind: "session", ID: session, Person: current.Owner, Scope: scope}}
	if _, err := p.s.setProjectActionGrant(ctx, current.Owner, &wire.ConnectorActionGrantSet{
		Project: project, ID: grant.ID, Revision: current.Events.GrantRevision, Grant: &grant,
	}); err != nil {
		t.Fatal(err)
	}
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)
	post.Message, post.Thread = &stamp, &stamp
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)
	for _, target := range []struct{ project, channel, sender string }{
		{"second-slack", channel, "U111"}, {project, "C222", "U111"}, {project, channel, "U999"}, {project, channel, "U111"},
	} {
		body := fmt.Sprintf(`{"type":"block_actions","api_app_id":"A123","team":{"id":"T123"},"user":{"id":%q,"team_id":"T123"},
			"container":{"type":"message","channel_id":%q,"message_ts":%q},"actions":[{"type":"button","block_id":%q,
			"action_id":"answer-1","value":"1","action_ts":%q,"text":{"type":"plain_text","text":"PRIVATE_SLACK_ANSWER"}}]}`,
			target.sender, target.channel, stamp, "agents-question:"+question.ID+"|"+target.project, stamp)
		if got := deliver(url.Values{"payload": {body}}.Encode()); got != http.StatusOK {
			t.Fatalf("Slack interaction %v returned %d", target, got)
		}
	}
	checkpoint := p.s.records.Project(project).Events.Subscriptions["webhook:"+string(topic)]
	if len(checkpoint.Pending) != 2 || len(p.s.records.Project("second-slack").Events.Subscriptions) != 0 {
		t.Fatalf("the answer escaped its registered channel: %+v", checkpoint)
	}
	object, err := p.s.cfg.Store.Get(ctx, projectEventSegmentPrefix+checkpoint.Head+".json")
	if err != nil || object == nil || strings.Contains(string(object.Data), "PRIVATE_SLACK_ANSWER") {
		t.Fatalf("Slack answer retained private content: %v", err)
	}
	var segment projectEventSegment
	if err := json.Unmarshal(object.Data, &segment); err != nil || len(segment.Batch.Events) != 1 {
		t.Fatalf("Slack answer segment: %v", err)
	}
	event := projectEventRecord{Version: projectEventVersion, Occurrence: segment.Batch.Events[0],
		Routing: projectEventRouting{Organisation: scope.OrganisationId, Project: project, ScopeKind: "project", Connection: route.Connection, Topic: topic}}
	if err := p.s.processProjectEvent(ctx, &event); err != nil {
		t.Fatal(err)
	}
	q := p.s.records.Project(project).Events.ChatQuestions[question.ID]
	if q.Answer == nil || string(q.Answer.Data["answer"]) != `"1"` {
		t.Fatal("the signed Slack answer did not match the original question")
	}
}

func checkWhatsAppProjectGrants(t *testing.T, s *Service, host string) {
	t.Helper()
	const project = "whatsapp-project"
	owner := s.ownerOf(host)
	entry, err := s.readEventProject(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	options, err := s.projectActionGrantOptions(t.Context(), entry)
	if err != nil || len(options.Destinations) != 1 {
		t.Fatalf("WhatsApp grant options: %+v, %v", options, err)
	}
	destination := options.Destinations[0]
	actor, target := records.NewUUID(), destination.Target
	target.Container = "15550001234"
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: destination.Connector, Connection: destination.Connection,
		Revision: destination.Revision, Level: wire.ConnectorToolLevelAllow, Target: target,
		Operation: wire.ConnectorActionOperation{Name: whatsappmcp.ProjectReplyMessage, Writes: true},
		Caller:    wire.ConnectorActionCaller{Kind: "session", ID: actor, Person: owner, Scope: *options.Scope}}
	saved, err := s.setProjectActionGrant(t.Context(), owner, &wire.ConnectorActionGrantSet{Project: project, ID: grant.ID, Grant: &grant})
	if err != nil {
		t.Fatalf("save a WhatsApp reply grant: %v", err)
	}
	level := func(number, person string, operation wire.ConnectorActionOperation) wire.ConnectorToolLevel {
		t.Helper()
		value, err := s.checkProjectConnectorAction(t.Context(), host, &wire.ConnectorActionCheck{
			Project: project, Connector: grant.Connector, Revision: grant.Revision, Containers: []string{number, person},
			Action: wire.ConnectorActionUse{Kind: "session", ID: actor, Operation: operation},
		})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if level("48123", target.Container, grant.Operation) != wire.ConnectorToolLevelAllow ||
		level("48124", target.Container, grant.Operation) != wire.ConnectorToolLevelOff ||
		level("48123", "15550009999", grant.Operation) != wire.ConnectorToolLevelOff ||
		level("48123", target.Container, wire.ConnectorActionOperation{Name: whatsappmcp.ProjectSendMessage, Writes: true}) != wire.ConnectorToolLevelOff {
		t.Fatal("the reply grant did not match only the verified inbox and conversation")
	}
	if _, err := s.setProjectActionGrant(t.Context(), owner, &wire.ConnectorActionGrantSet{Project: project, ID: grant.ID, Revision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	if level("48123", target.Container, grant.Operation) != wire.ConnectorToolLevelOff {
		t.Fatal("a revoked WhatsApp reply was allowed")
	}
}

func TestWhatsAppWebhookRequiresCustomerHistoryBeforeCommittingReference(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemory()
	p := startPlaneWith(t, st, controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	p.s.cfg.ProjectEvents = true
	var enabled atomic.Bool
	stored := make(chan wire.WhatsAppProjectMessage, 4)
	p.asked = func(_ string, method string, params json.RawMessage) (any, bool) {
		if method != wire.CallConnectorsWhatsAppProjectMessage.Name {
			return nil, false
		}
		if !enabled.Load() {
			return controllink.AskFailure{Code: storeUnavailable, Message: "receiver is unavailable"}, true
		}
		var message wire.WhatsAppProjectMessage
		if err := json.Unmarshal(params, &message); err != nil {
			return controllink.AskFailure{Code: invalidParams, Message: "invalid message"}, true
		}
		stored <- message
		return wire.Empty{}, true
	}
	host := p.host("WHATSAPP-HISTORY").member.Host
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
		Folders: []wire.JoinedFolder{{Project: "whatsapp-project", Name: "WhatsApp", Folder: "file:///whatsapp"}},
	})
	hook := records.NewUUID()
	secret, challengeToken := records.NewUUID(), records.NewUUID()
	route, err := p.s.registerWhatsAppPlatform(t.Context(), host, &wire.WhatsAppPlatformRegister{
		ProjectId: "whatsapp-project", Hook: hook, BusinessAccount: "719123", PhoneNumber: "48123",
		WebhookSecret: secret, VerifyToken: challengeToken, AccessTokenSecret: new("WHATSAPP_TOKEN"),
	})
	if err != nil || route.TopicId == "" {
		t.Fatalf("register the inbox: %+v, %v", route, err)
	}
	takeProjectLease(t, p, host, "whatsapp-project", "file:///whatsapp", route.TopicId, false)
	checkWhatsAppProjectGrants(t, p.s, host)
	user := p.s.ownerOf(host)
	link := linkRecord{Channel: "whatsapp", Identity: "15550001234", User: user, ApprovedBy: user, ApprovedAt: records.Now()}
	raw, err := records.Encode(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), linkKey(link.Channel, link.Identity), raw, store.Absent); err != nil {
		t.Fatal(err)
	}
	body := `{"object":"whatsapp_business_account","entry":[
		{"id":"719123","changes":[{"field":"messages","value":{"metadata":{"phone_number_id":"48123"},"messages":[
			{"from":"15550001234","id":"wamid.valid","timestamp":"1797907200","type":"text","text":{"body":"PRIVATE_WHATSAPP_BODY"}}
		]}}]},
		{"id":"719999","changes":[{"field":"messages","value":{"metadata":{"phone_number_id":"48123"},"messages":[
			{"from":"15550001234","id":"wamid.wrong","timestamp":"1797907200","type":"text","text":{"body":"WRONG_ACCOUNT"}}
		]}}]}
	]}`
	post := func(secret string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, whatsAppIngressPath+hook, strings.NewReader(body))
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(body))
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		p.s.serveHTTP(w, r)
		return w
	}
	if got := post("wrong"); got.Code != http.StatusForbidden {
		t.Fatalf("invalid signature: %d", got.Code)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, whatsAppIngressPath+hook+"?hub.mode=subscribe&hub.verify_token="+challengeToken+"&hub.challenge=9", nil)
	w := httptest.NewRecorder()
	p.s.serveHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != "9" {
		t.Fatalf("valid challenge: %d %q", w.Code, w.Body)
	}
	if got := post(secret); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable project history: %d", got.Code)
	}
	if found, err := st.List(t.Context(), projectEventSegmentPrefix); err != nil || len(found) != 0 {
		t.Fatalf("a failed customer delivery published an event: %v, %v", found, err)
	}
	enabled.Store(true)
	for range 2 {
		if got := post(secret); got.Code != http.StatusOK {
			t.Fatalf("WhatsApp delivery: %d %s", got.Code, got.Body)
		}
	}
	select {
	case kept := <-stored:
		if kept.MessageId != "wamid.valid" || kept.Text != "PRIVATE_WHATSAPP_BODY" || kept.ProjectId != "whatsapp-project" {
			t.Fatalf("wrong local record: %+v", kept)
		}
	default:
		t.Fatal("the receiving machine was not asked to keep the message")
	}
	if len(stored) != 0 {
		t.Fatal("a duplicate delivery or a foreign account reached the receiver")
	}
	found, err := st.List(t.Context(), projectEventSegmentPrefix)
	if err != nil || len(found) != 1 {
		t.Fatalf("accepted segments: %v, %v", found, err)
	}
	record, err := st.Get(t.Context(), found[0].Key)
	if err != nil || record == nil || strings.Contains(string(record.Data), "PRIVATE_WHATSAPP_BODY") ||
		strings.Contains(string(record.Data), "WRONG_ACCOUNT") {
		t.Fatalf("message content went into the durable event: %v, %v", record, err)
	}
	checkWhatsAppHistoryPeer(t, p, host, route.TopicId, stored)
	checkWhatsAppProjectAnswer(t, p, host, wire.VerifiedEventTopicId(route.TopicId), func(payload string) int {
		body = payload
		return post(secret).Code
	})
}

func checkWhatsAppProjectAnswer(t *testing.T, p *plane, host string, topic wire.VerifiedEventTopicId, deliver func(string) int) {
	t.Helper()
	ctx := t.Context()
	const project, recipient, messageID = "whatsapp-project", "15550001234", "wamid.original"
	current, err := p.s.readEventProject(ctx, project)
	if err != nil || current == nil || len(current.Connectors) != 1 {
		t.Fatalf("read project connector: %v, %v", current, err)
	}
	connector := current.Connectors[0]
	dest, route := projectWhatsAppDestination(current, connector.Name)
	if dest == nil {
		t.Fatal("the project has no verified WhatsApp destination")
	}
	dest.Target.Container = recipient
	scope := wire.ProjectDeliveryScope{ProjectId: project, OrganisationId: topic.Organisation()}
	id := wire.ProjectChatQuestionPrefix + records.NewUUID()
	session := records.NewUUID()
	post := wire.ProjectChatQuestionPost{Scope: scope, TopicId: topic, Connector: connector.Name, Provider: whatsappmcp.Provider,
		Revision: connector.Revision, Question: wire.ProjectChatQuestionWait{ID: id, Session: wire.UUID(session)},
		Space: recipient, Options: []string{"yes", "no"}, Caller: wire.ConnectorActionUse{Kind: "session", ID: session}}
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: connector.Name, Connection: dest.Connection, Revision: connector.Revision,
		Level: wire.ConnectorToolLevelAllow, Target: dest.Target, Operation: wire.ConnectorActionOperation{Name: whatsappmcp.ProjectAskQuestion, Writes: true},
		Caller: wire.ConnectorActionCaller{Kind: "session", ID: session, Person: current.Owner, Scope: scope}}
	if _, err := p.s.setProjectActionGrant(ctx, current.Owner, &wire.ConnectorActionGrantSet{
		Project: project, ID: grant.ID, Revision: current.Events.GrantRevision, Grant: &grant,
	}); err != nil {
		t.Fatal(err)
	}
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)
	post.Message = new(messageID)
	busSay[wire.Empty](t, p, host, wire.CallProjectsChatQuestion.Name, post)
	stamp := time.Now().Add(time.Second).Unix()
	for _, ref := range []string{"wamid.other", messageID} {
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"719123","changes":[{"field":"messages",
			"value":{"metadata":{"phone_number_id":"48123"},"messages":[{"from":%q,"id":"wamid.answer","timestamp":"%d","type":"interactive",
			"context":{"id":%q},"interactive":{"type":"button_reply","button_reply":{"id":%q,"title":"PRIVATE_ANSWER_LABEL"}}}]}}]}]}`,
			recipient, stamp, ref, "agents|"+id+"|yes")
		if status := deliver(body); status != http.StatusOK {
			t.Fatalf("signed reply returned %d", status)
		}
	}
	checkpoint := p.s.records.Project(project).Events.Subscriptions["webhook:"+string(topic)]
	if len(checkpoint.Pending) != 2 {
		t.Fatalf("expected the original text and the bound answer: %+v", checkpoint)
	}
	object, err := p.s.cfg.Store.Get(ctx, projectEventSegmentPrefix+checkpoint.Head+".json")
	if err != nil || object == nil || strings.Contains(string(object.Data), "PRIVATE_ANSWER_LABEL") {
		t.Fatalf("the stored answer did not contain only references: %v", err)
	}
	var segment projectEventSegment
	if err := json.Unmarshal(object.Data, &segment); err != nil || len(segment.Batch.Events) != 1 {
		t.Fatalf("invalid answer segment: %v", err)
	}
	event := projectEventRecord{Version: projectEventVersion, Occurrence: segment.Batch.Events[0],
		Routing: projectEventRouting{Organisation: scope.OrganisationId, Project: project, ScopeKind: "project", Connection: route.Connection, Topic: topic}}
	if err := p.s.processProjectEvent(ctx, &event); err != nil {
		t.Fatal(err)
	}
	q := p.s.records.Project(project).Events.ChatQuestions[id]
	if q.Answer == nil || string(q.Answer.Data["message"]) != `"wamid.original"` {
		t.Fatal("the signed answer did not match the posted question")
	}
}

func checkWhatsAppHistoryPeer(t *testing.T, p *plane, host, topic string, stored <-chan wire.WhatsAppProjectMessage) {
	t.Helper()
	delivery := wire.WhatsAppProjectMessage{
		ProjectId: "whatsapp-project", TopicId: topic, PhoneNumber: "48123", MessageId: "wamid.peer",
	}
	peer := peerMethods[wire.CallConnectorsWhatsAppProjectMessage.Name]
	if _, ok := peer(t.Context(), p.s, host, json.RawMessage(mustMarshal(delivery))); !ok {
		t.Fatal("the peer refused the authorised receiver")
	}
	if kept := <-stored; kept.MessageId != delivery.MessageId {
		t.Fatalf("the peer sent the wrong message reference: %s", kept.MessageId)
	}
	delivery.PhoneNumber = "48124"
	if _, ok := peer(t.Context(), p.s, host, json.RawMessage(mustMarshal(delivery))); ok || len(stored) != 0 {
		t.Fatal("the peer forwarded a message for a different inbox")
	}
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// takeProjectLease makes host the project's leader, or with release, gives the lease up.
func takeProjectLease(t *testing.T, p *plane, host, project, folder, topic string, release bool) {
	t.Helper()
	scope := wire.ProjectDeliveryScope{OrganisationId: wire.VerifiedEventTopicId(topic).Organisation(), ProjectId: project}
	var generation *wire.ProjectEventLeaseGeneration
	if release {
		if lease := p.s.records.Project(project).Events.Lease; lease != nil {
			generation = new(wire.ProjectEventLeaseGeneration(lease.Generation))
		}
	}
	got, err := p.s.projectEventLease(t.Context(), host, wire.ProjectEventLeaseRequest{
		Scope: scope, FolderId: folder, Generation: generation, Release: &release,
	})
	if err != nil || !release && !got.Granted {
		t.Fatalf("lease for %s: %+v, %v", host, got, err)
	}
}

// The history follows the leader (#10629): two machines verify the inbox, the leader keeps each
// message, a handover moves where new messages go, and with no leader (or a leader that did not
// verify) the webhook is not acknowledged and nothing is kept.
func TestWhatsAppHistoryFollowsTheProjectLeader(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemory()
	p := startPlaneWith(t, st, controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	p.s.cfg.ProjectEvents = true
	var mu sync.Mutex
	kept := map[string][]string{}
	p.asked = func(host, method string, params json.RawMessage) (any, bool) {
		if method != wire.CallConnectorsWhatsAppProjectMessage.Name {
			return nil, false
		}
		var message wire.WhatsAppProjectMessage
		if json.Unmarshal(params, &message) != nil {
			return controllink.AskFailure{Code: invalidParams, Message: "invalid message"}, true
		}
		mu.Lock()
		kept[host] = append(kept[host], message.MessageId)
		mu.Unlock()
		return wire.Empty{}, true
	}
	const project = "whatsapp-leader"
	machines := map[string]string{}
	for _, name := range []string{"WA-LEADER-A", "WA-LEADER-B", "WA-LEADER-C"} {
		host := p.host(name).member.Host
		machines[name] = host
		busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, wire.ProjectsJoined{
			Folders: []wire.JoinedFolder{{Project: project, Name: "WhatsApp", Folder: wire.URL("file:///" + name)}},
		})
	}
	a, b, c := machines["WA-LEADER-A"], machines["WA-LEADER-B"], machines["WA-LEADER-C"]
	hook, secret, challenge := records.NewUUID(), records.NewUUID(), records.NewUUID()
	register := func(host string, secret string) (wire.PlatformWebhookRoute, error) {
		return p.s.registerWhatsAppPlatform(t.Context(), host, &wire.WhatsAppPlatformRegister{
			ProjectId: project, Hook: hook, BusinessAccount: "719123", PhoneNumber: "48123",
			WebhookSecret: secret, VerifyToken: challenge, AccessTokenSecret: new("WHATSAPP_TOKEN"),
		})
	}
	route, err := register(a, secret)
	if err != nil || route.TopicId == "" {
		t.Fatalf("register on the first machine: %+v, %v", route, err)
	}
	if _, err := register(b, "another-secret"); err == nil {
		t.Fatal("a machine with other verification settings joined the inbox")
	}
	if _, err := register(b, secret); err != nil {
		t.Fatalf("a second machine with the same secrets joined: %v", err)
	}
	if _, err := register(b, secret); err != nil {
		t.Fatalf("joining twice: %v", err)
	}
	endpoint, err := p.s.readWhatsAppPlatform(t.Context(), hook)
	if err != nil || endpoint == nil || !slices.Equal(endpoint.Receivers, []string{a, b}) {
		t.Fatalf("receivers: %+v, %v", endpoint, err)
	}
	user := p.s.ownerOf(a)
	link, err := records.Encode(linkRecord{Channel: "whatsapp", Identity: "15550001234", User: user, ApprovedBy: user, ApprovedAt: records.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), linkKey("whatsapp", "15550001234"), link, store.Absent); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int64
	post := func() int {
		t.Helper()
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"719123","changes":[{"field":"messages","value":{
			"metadata":{"phone_number_id":"48123"},"messages":[{"from":"15550001234","id":"wamid.m%d","timestamp":"1797907200","type":"text","text":{"body":"hello"}}]}}]}]}`, count.Add(1))
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, whatsAppIngressPath+hook, strings.NewReader(body))
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(body))
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		p.s.serveHTTP(w, r)
		return w.Code
	}
	keptBy := func(host string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(kept[host])
	}
	if got := post(); got != http.StatusServiceUnavailable || len(keptBy(a))+len(keptBy(b)) != 0 {
		t.Fatalf("no leader: status %d, kept %v %v", got, keptBy(a), keptBy(b))
	}
	if found, _ := st.List(t.Context(), projectEventSegmentPrefix); len(found) != 0 {
		t.Fatal("an event was published with no leader to keep the text")
	}
	takeProjectLease(t, p, c, project, "file:///WA-LEADER-C", route.TopicId, false)
	if got := post(); got != http.StatusServiceUnavailable || len(keptBy(c)) != 0 {
		t.Fatalf("a leader that did not verify the inbox: status %d, kept %v", got, keptBy(c))
	}
	takeProjectLease(t, p, c, project, "file:///WA-LEADER-C", route.TopicId, true)
	takeProjectLease(t, p, a, project, "file:///WA-LEADER-A", route.TopicId, false)
	if got := post(); got != http.StatusOK || len(keptBy(a)) != 1 || len(keptBy(b)) != 0 {
		t.Fatalf("leader A: status %d, kept %v %v", got, keptBy(a), keptBy(b))
	}
	takeProjectLease(t, p, a, project, "file:///WA-LEADER-A", route.TopicId, true)
	takeProjectLease(t, p, b, project, "file:///WA-LEADER-B", route.TopicId, false)
	if got := post(); got != http.StatusOK || len(keptBy(a)) != 1 || len(keptBy(b)) != 1 {
		t.Fatalf("after the handover: status %d, kept %v %v", got, keptBy(a), keptBy(b))
	}
	access := wire.WhatsAppPlatformAccess{ProjectId: project, TopicId: route.TopicId, PhoneNumber: "48123"}
	if err := p.s.whatsAppPlatformAccess(t.Context(), b, access); err != nil {
		t.Fatalf("the leader's access to the history: %v", err)
	}
	if err := p.s.whatsAppPlatformAccess(t.Context(), a, access); err == nil {
		t.Fatal("the former leader kept access to the history")
	}
}

// A member whose organisation membership is private is CONTRIBUTOR in the App's webhook
// (#10701): the plane asks the installation's executor machine, through the copy that holds
// it, and keeps the answer, so a burst of deliveries asks once.
func TestGitHubPlatformWebhookAsksTheExecutorAboutTheAuthor(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	st, key := store.NewMemory(), controllink.NewPrivateKey()
	setup := func(cfg *Config) { cfg.SecretKeeper = keeper; cfg.ProjectEvents = true }
	p, front := startCopyWith(t, st, key, setup), startCopyWith(t, st, key, setup)
	front.waitFor(func() bool { return len(front.s.mesh.peers()) == 1 }, "the executor's copy connected")
	hook := records.NewUUID()
	var asked atomic.Int32
	var broken atomic.Bool
	p.asked = func(_ string, method string, raw json.RawMessage) (any, bool) {
		var ask wire.ForgeProjectExecute
		if method != wire.CallForgeExecuteProject.Name || json.Unmarshal(raw, &ask) != nil || ask.Operation != githubmcp.AuthorWriteOperation {
			return nil, false
		}
		var request githubmcp.AuthorWriteRequest
		if json.Unmarshal(ask.Request, &request) != nil || request.Hook != hook || ask.Target == nil || *ask.Target != wire.GitHubConnectorTarget(5, 6) {
			return controllink.AskFailure{Code: invalidParams, Message: "unexpected author check"}, true
		}
		asked.Add(1)
		if broken.Load() {
			return controllink.AskFailure{Code: internalError, Message: "GitHub said 500"}, true
		}
		return githubmcp.AuthorWriteAnswer{Write: request.Login == "private-member"}, true
	}
	hostHello := fakeHello("GITHUB-APP")
	hostHello.Capabilities = append(hostHello.Capabilities, wire.CapConnectorsGithubPlatform1)
	host := p.hostSaying(hostHello, nil).member.Host
	front.waitFor(func() bool {
		return front.s.records.Host(host) != nil && front.s.router.Reaches(host) && !front.s.router.Holds(host)
	}, "the front copy can reach the executor")
	busSay[wire.MachineProjects](t, p, host, "projects/joined", wire.ProjectsJoined{Folders: []wire.JoinedFolder{
		{Project: "project", Name: "Project", Folder: "file:///project", Origin: new("https://github.com/example/repo")},
	}})
	const secret = "test-secret"
	if _, err := p.s.registerGitHubPlatform(t.Context(), host, &wire.GitHubPlatformRegister{
		Hook: hook, App: 3, Owner: 4, Installation: 5, Repositories: []int64{6},
		Repository: 6, RepositoryName: "example/repo", ProjectId: "project", WebhookSecret: secret,
	}); err != nil {
		t.Fatal(err)
	}
	post := func(id int, login, association string) int {
		t.Helper()
		payload := fmt.Sprintf(`{"action":"opened","installation":{"id":5},"organization":{"id":4},"repository":{"id":6,"full_name":"example/repo"},
		"pull_request":{"id":%d,"number":%d,"draft":false,"created_at":"2026-12-27T16:51:00Z",
		"author_association":%q,"user":{"login":%q,"type":"User"},"head":{"repo":{"id":6}}}}`, id, id, association, login)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, gitHubWebhookBase+hook, strings.NewReader(payload))
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(payload))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("X-GitHub-Event", "pull_request")
		w := httptest.NewRecorder()
		front.s.serveHTTP(w, req)
		return w.Code
	}
	staged := func() int {
		t.Helper()
		entries, err := st.List(t.Context(), projectEventSegmentPrefix)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}

	if code := post(1, "public-member", "MEMBER"); code != http.StatusAccepted || asked.Load() != 0 {
		t.Fatalf("MEMBER: %d, asked %d times, want 202 without asking", code, asked.Load())
	}
	for id := 2; id <= 4; id++ {
		if code := post(id, "private-member", "CONTRIBUTOR"); code != http.StatusAccepted {
			t.Fatalf("private member: %d, want 202", code)
		}
	}
	if asked.Load() != 1 || staged() != 4 {
		t.Fatalf("asked %d times for three deliveries, staged %d, want one ask and four events", asked.Load(), staged())
	}
	if code := post(5, "stranger", "CONTRIBUTOR"); code != http.StatusNoContent || staged() != 4 {
		t.Fatalf("stranger: %d, staged %d, want 204 and nothing staged", code, staged())
	}
	broken.Store(true)
	if code := post(6, "unknown", "NONE"); code != http.StatusServiceUnavailable || staged() != 4 {
		t.Fatalf("failed check: %d, staged %d, want 503 and nothing staged", code, staged())
	}
	p.s.router.CloseLocal(host)
	if code := post(7, "someone-else", "NONE"); code != http.StatusServiceUnavailable || staged() != 4 {
		t.Fatalf("executor offline: %d, staged %d, want 503 and nothing staged", code, staged())
	}
}
