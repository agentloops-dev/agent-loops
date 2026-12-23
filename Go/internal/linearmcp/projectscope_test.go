package linearmcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectLinearChecksTheCurrentWorkspaceBeforePolling(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Query string `json:"query"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || !strings.Contains(request.Query, "organization { urlKey }") {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		workspace := "other"
		if r.Header.Get("Authorization") == "allowed" {
			workspace = "acme"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"organization":{"urlKey":%q}}}`, workspace)
	}))
	defer server.Close()
	key := "allowed"
	endpoint := NewRealLinear(server.URL, func() string { return key })
	references := &mcpevents.ProjectReferences{}
	bindProjectWorkspace(references, endpoint, "acme")
	if workspace, err := references.Target(t.Context()); err != nil || workspace != "acme" {
		t.Fatalf("approved Linear workspace: %q, %v", workspace, err)
	}
	if ref, ok := references.ScopeRef(wire.Ref{Topic: "eng"}, nil); !ok || ref.Topic != "acme/eng" {
		t.Fatalf("the reference lost its workspace: %v", ref)
	}
	key = "other"
	if _, err := references.Target(t.Context()); err == nil {
		t.Fatal("the connector accepted a replacement token for another workspace")
	}
}
