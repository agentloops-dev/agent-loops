package workspacecommands

import (
	"net/http"
	"testing"
	"time"
)

func TestCommandProviderGroupTools(t *testing.T) {
	t.Parallel()
	config, err := Parse(`{
		"workspaces":[{"id":"one","start":"true","stop":"true"}],
		"groups":{"command":"list-pools ${cursor}","json":{"items":"pools","id":"key","desired":"size","next":"next"}},
		"members":{"request":{"url":"https://example.test/pools/${id}?cursor=${cursor}"},
			"json":{"items":"nodes","id":"id","name":"label","ip":"address","ssh":"ssh"}}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(config, StandardTiming, func(command string, _ time.Duration) Outcome {
		if command != "list-pools 'a b'" {
			t.Fatalf("command = %q", command)
		}
		return Outcome{Output: []byte(`{"pools":[{"key":"pool","size":0}],"next":"done"}`)}
	}, "test")
	server.Provider.Fetch = func(request *http.Request, _ time.Duration) (int, http.Header, []byte, error) {
		if got := request.URL.RequestURI(); got != "/pools/pool%2Fone?cursor=a+b" {
			t.Fatalf("address = %s", got)
		}
		return http.StatusOK, nil, []byte(`{"nodes":[{"id":"one","label":"Host","address":"192.0.2.5","ssh":"user@192.0.2.5"}]}`), nil
	}
	expectPoolResult(t, poolTool(t, server, "groups_list", map[string]any{"cursor": "a b"}),
		`{"groups":[{"id":"pool","name":"pool","state":"unknown","desired":0}],"next":"done"}`)
	expectPoolResult(t, poolTool(t, server, "group_members", map[string]any{"id": "pool/one", "cursor": "a b"}),
		`{"members":[{"id":"one","name":"Host","state":"unknown","addresses":["192.0.2.5"],"ssh":"user@192.0.2.5","tunnel":false}]}`)
	if _, err := server.Handle("tools/call", map[string]any{"name": "group_history"}); err == nil {
		t.Fatal("the custom provider offered history")
	}
}
