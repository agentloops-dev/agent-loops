package agentsd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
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
	held.Store(&entry)
	d.SetControlCapabilities(func() []string { return []string{wire.CapProjectsConnectors1} })
	d.SetControlAsk(func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == wire.CallProjectsConnectors.Name {
			return mustRaw(wire.ProjectConnectors{Connectors: []wire.ProjectConnector{*held.Load()}}), nil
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
