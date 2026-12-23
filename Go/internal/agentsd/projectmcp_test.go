package agentsd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectMCPApprovalAndCredentialsStayOnTheMachine(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	home := t.TempDir()
	d.PersonalHome = home
	must(t, os.MkdirAll(filepath.Join(home, ".agents-secrets"), 0o700))
	secretFile := filepath.Join(home, ".agents-secrets", "secrets.env")
	must(t, os.WriteFile(secretFile, []byte("MAIL_USER=mail@example.com\n"), 0o600))
	folder := t.TempDir()
	const project = "p-mail"
	c.call(t, 1, "folders/add", map[string]any{"folder": store.FolderURL(folder), "project": project})
	folder = store.FolderPath(store.FolderURL(folder))
	entry := wire.ProjectConnector{Name: "mailbox", Revision: 1, Definition: wire.ProjectConnectorDefinition{
		Kind: "email", Endpoint: "imaps://imap.example.com:993", UserSecret: "MAIL_USER", PasswordSecret: "MAIL_PASSWORD",
	}}
	var held atomic.Pointer[wire.ProjectConnector]
	var mayMark atomic.Bool
	held.Store(&entry)
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1, wire.CapProjectsConnectorActions1} })
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case wire.CallProjectsConnectors.Name:
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{*held.Load()}}), nil
		case wire.CallProjectsCheckAction.Name:
			check := params.(*wire.ConnectorActionCheck)
			if check.Action.Operation.Name == emailmcp.ProjectReadMail && len(check.Containers) == 1 && check.Containers[0] == "INBOX" {
				return mustRaw(wire.ConnectorToolLevelAllow), nil
			}
			if check.Action.Operation.Name == emailmcp.ProjectMarkMail && mayMark.Load() {
				return mustRaw(wire.ConnectorToolLevelAsk), nil
			}
			return mustRaw(wire.ConnectorToolLevelOff), nil
		}
		return mustRaw(wire.Empty{}), nil
	})
	hear := func() {
		d.heardProjects(wire.MachineProjects{Projects: []wire.ProjectTools{{
			ID: project, Name: "Mail", Connectors: []wire.ProjectConnector{*held.Load()},
		}}})
	}
	hear()
	resolve := func() []sessionEntry {
		entries, _ := d.projectMCPEntries(folder, d.secrets(), nil)
		return entries
	}
	key := projectMCPApprovalPrefix + entry.Name
	wait := d.projectConnectorApprovals(folder)
	if got := resolve(); len(wait) != 1 || len(got) != 0 {
		t.Fatalf("before approval: waiting=%d, available=%d", len(wait), len(got))
	}
	if _, err := d.answerConnector(t.Context(), folder, key, wait[0].Digest, true); err != nil {
		t.Fatal(err)
	}
	if got := resolve(); len(got) != 0 {
		t.Fatal("the connector started without a password")
	}
	must(t, os.WriteFile(secretFile, []byte("MAIL_USER=mail@example.com\nMAIL_PASSWORD=test-local-value\n"), 0o600))
	entries := resolve()
	if len(entries) != 1 || entries[0].project == nil {
		t.Fatalf("approved connector with local credentials: %d", len(entries))
	}
	if got := d.hostedSwapped(entries, 4242, "", "test"); len(got) != 0 {
		t.Fatal("a project credential was passed to a runtime without a hosted token")
	}
	got := d.hostedSwapped(entries, 4242, "test-hosted-token", "test")
	if len(got) != 1 || got[0].Http == nil {
		t.Fatal("approved connector did not get a hosted route")
	}
	checkProjectMailToolGrants(t, d, folder, entries[0].project, &mayMark)
	revised := entry
	revised.Revision = 2
	held.Store(&revised)
	hear()
	if len(resolve()) != 0 || len(d.projectConnectorApprovals(folder)) != 1 {
		t.Fatal("a new revision reused the old approval")
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, got[0].Http.Url, nil)
	request.Header.Set("Authorization", "Bearer test-hosted-token")
	reply := httptest.NewRecorder()
	d.serveHosted(reply, request)
	if reply.Code != http.StatusNotFound {
		t.Fatalf("the old session's route returned %d after revision", reply.Code)
	}
}

func checkProjectMailToolGrants(t *testing.T, d *Daemon, folder string, connector *projectMCPUse, mayMark *atomic.Bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const token = "mail-session-token"
	id := store.NewUUID()
	must(t, d.Store.Save(wire.Agent{ID: id, Cwd: store.FolderURL(folder)}))
	d.appMu.Lock()
	d.appTokens = map[string]*appGrant{token: {agent: id}}
	d.appMu.Unlock()
	call := func(method, params string) error {
		_, err := d.authorizeProjectTool(ctx, token, connector, &message{Method: method, Params: json.RawMessage(params)})
		return err
	}
	if err := call("tools/call", `{"name":"read_message","arguments":{"id":"INBOX:1:2"}}`); err != nil {
		t.Fatalf("read with a grant: %v", err)
	}
	for _, req := range []string{
		`{"name":"read_message","arguments":{"id":"Archive:1:2"}}`,
		`{"name":"mark_read","arguments":{"id":"INBOX:1:2"}}`,
		`{"name":"move_message","arguments":{"id":"INBOX:1:2","folder":"Archive"}}`,
		`{"name":"list_folders","arguments":{}}`,
	} {
		if err := call("tools/call", req); err == nil {
			t.Fatalf("accepted an Email action outside the grant: %s", req)
		}
	}
	if err := call("events/poll", `{}`); err == nil {
		t.Fatal("the hosted tool endpoint let a session poll the mailbox")
	}
	mayMark.Store(true)
	done := make(chan error, 1)
	go func() { done <- call("tools/call", `{"name":"mark_read","arguments":{"id":"INBOX:1:2","read":false}}`) }()
	live := d.live(id)
	var card wire.UUID
	waitFor(t, "the project Email approval", func() bool {
		card = firstPending(live)
		return card != ""
	})
	mayMark.Store(false)
	if !live.answer(card, "allow") {
		t.Fatal("could not answer the Email approval")
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "grant does not cover") {
			t.Fatalf("the revoked mark grant passed after approval: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the Email action did not finish after approval")
	}
}
