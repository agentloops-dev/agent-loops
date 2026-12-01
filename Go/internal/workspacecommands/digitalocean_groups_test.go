package workspacecommands

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type poolReply struct {
	path   string
	body   string
	status int
}

func digitalOceanPoolFixture(t *testing.T, replies []poolReply) *Server {
	t.Helper()
	config, err := Parse(`{"preset":"digitalocean-api"}`)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(config, StandardTiming, nil, "test")
	server.Provider.Env = func(key string) (string, bool) { return "fixture", key == "DIGITALOCEAN_API_TOKEN" }
	server.Provider.Fetch = func(r *http.Request, _ time.Duration) (int, http.Header, []byte, error) {
		t.Helper()
		if len(replies) == 0 {
			t.Fatalf("unexpected provider request: %s", r.URL)
		}
		reply := replies[0]
		replies = replies[1:]
		if r.Method != http.MethodGet || r.URL.Host != "api.digitalocean.com" ||
			r.URL.RequestURI() != reply.path || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatalf("request = %s %s, want GET %s", r.Method, r.URL, reply.path)
		}
		status := reply.status
		if status == 0 {
			status = http.StatusOK
		}
		return status, http.Header{"Retry-After": {"60"}}, []byte(reply.body), nil
	}
	t.Cleanup(func() {
		if len(replies) != 0 {
			t.Errorf("provider requests left: %+v", replies)
		}
	})
	return server
}

func poolTool(t *testing.T, server *Server, tool string, args map[string]any) map[string]any {
	t.Helper()
	response, err := server.Handle("tools/call", map[string]any{"name": tool, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	return response.(map[string]any)
}

func expectPoolResult(t *testing.T, got map[string]any, want string) {
	t.Helper()
	var expected, actual any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encode(got["structuredContent"]), &actual); err != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("tool returned %s, want %s", encode(got), want)
	}
}

func TestDigitalOceanGroupsAndHistoryPages(t *testing.T) {
	t.Parallel()
	server := digitalOceanPoolFixture(t, []poolReply{
		{path: doPoolsPath + "?per_page=200", body: `{"autoscale_pools":[{"id":"a","name":"Pool A","status":"active","config":{"target_number_instances":0},"droplet_template":{"tags":["blue"]}}],"links":{"pages":{"next":"https://other.example/?page=2"}}}`},
		{path: doPoolsPath + "?page=2&per_page=200", body: `{"autoscale_pools":[{"id":"b","name":"Pool B","status":"deleting","config":{"min_instances":1,"max_instances":10}}]}`},
		{path: doPoolsPath + "/a/history?per_page=200", body: `{"history":[{"history_event_id":"event","created_at":"2026-11-29T12:00:00Z","current_instance_count":0,"desired_instance_count":2,"reason":"SCALE_UP","status":"success"}],"links":{"pages":{"next":"?page=2"}}}`},
		{path: doPoolsPath + "/a/history?page=2&per_page=200", body: `{"history":[]}`},
	})
	expectPoolResult(t, poolTool(t, server, "groups_list", nil),
		`{"groups":[{"id":"a","name":"Pool A","state":"running","desired":0}],"next":"2"}`)
	expectPoolResult(t, poolTool(t, server, "groups_list", map[string]any{"cursor": "2"}),
		`{"groups":[{"id":"b","name":"Pool B","state":"stopping","min":1,"max":10}]}`)
	expectPoolResult(t, poolTool(t, server, "group_history", map[string]any{"id": "a"}),
		`{"history":[{"id":"event","at":"2026-11-29T12:00:00Z","current":0,"desired":2,"reason":"SCALE_UP","state":"success"}],"next":"2"}`)
	expectPoolResult(t, poolTool(t, server, "group_history", map[string]any{"id": "a", "cursor": "2"}), `{"history":[]}`)
}

func TestDigitalOceanMemberPagesReuseAccountInventory(t *testing.T) {
	t.Parallel()
	server := digitalOceanPoolFixture(t, []poolReply{
		{path: doPoolsPath + "?per_page=200", body: `{"autoscale_pools":[{"id":"a","name":"A","droplet_template":{}},{"id":"b","name":"B","droplet_template":{}}]}`},
		{path: doPoolsPath + "/a/members?per_page=200", body: `{"droplets":[{"droplet_id":1,"status":"active"},{"droplet_id":2,"status":"provisioning"}],"links":{"pages":{"next":"?page=2"}}}`},
		{path: "/v2/droplets?per_page=200", body: `{"droplets":[{"id":8,"name":"Unrelated"}],"links":{"pages":{"next":"?page=2"}}}`},
		{path: "/v2/droplets?page=2&per_page=200", body: `{"droplets":[{"id":1,"name":"One","networks":{"v4":[{"type":"private","ip_address":"10.0.0.1"},{"type":"public","ip_address":"192.0.2.1"}]}},{"id":3,"name":"Three"}]}`},
		{path: doPoolsPath + "/a/members?page=2&per_page=200", body: `{"droplets":[{"droplet_id":3,"status":"off"}]}`},
		{path: doPoolsPath + "/b/members?per_page=200", body: `{"droplets":[{"droplet_id":1,"status":"deleting"}]}`},
	})
	poolTool(t, server, "groups_list", nil)
	expectPoolResult(t, poolTool(t, server, "group_members", map[string]any{"id": "a"}),
		`{"members":[{"id":"1","name":"One","state":"running","ssh":"agents@192.0.2.1","addresses":["192.0.2.1"],"tunnel":false},{"id":"2","name":"Droplet 2","state":"starting","tunnel":false}],"next":"2"}`)
	expectPoolResult(t, poolTool(t, server, "group_members", map[string]any{"id": "a", "cursor": "2"}),
		`{"members":[{"id":"3","name":"Three","state":"stopped","tunnel":false}]}`)
	expectPoolResult(t, poolTool(t, server, "group_members", map[string]any{"id": "b"}),
		`{"members":[{"id":"1","name":"One","state":"stopping","ssh":"agents@192.0.2.1","addresses":["192.0.2.1"],"tunnel":false}]}`)
}

func TestDigitalOceanGroupRefusals(t *testing.T) {
	t.Parallel()
	for _, f := range []struct {
		name, body, want string
		status           int
	}{
		{"absent members", `{}`, "incomplete list", 0},
		{"short members", `{"droplets":[],"meta":{"total":2}}`, "incomplete list", 0},
		{"looping next", `{"droplets":[{"droplet_id":1}],"links":{"pages":{"next":"?page=1"}}}`, "incomplete list", 0},
		{"large pool", `{"droplets":[{"droplet_id":1}],"meta":{"total":501},"links":{"pages":{"next":"?page=2"}}}`, "more than 500", 0},
		{"forbidden", `{"message":"Scope required"}`, "Scope required", http.StatusForbidden},
		{"rate limit", `{"message":"API rate limit exceeded"}`, "Try again later", http.StatusTooManyRequests},
	} {
		t.Run(f.name, func(t *testing.T) {
			server := digitalOceanPoolFixture(t, []poolReply{
				{path: doPoolsPath + "/a/members?per_page=200", body: f.body, status: f.status},
			})
			args := map[string]any{"id": "a"}
			got := poolTool(t, server, "group_members", args)
			if got["isError"] != true || !strings.Contains(string(encode(got)), f.want) {
				t.Fatalf("tool result = %s", encode(got))
			}
			if f.status == http.StatusTooManyRequests {
				got = poolTool(t, server, "group_members", args)
				if got["isError"] != true {
					t.Fatalf("cooldown result = %s", encode(got))
				}
			}
		})
	}
}

func TestDigitalOceanMemberLookupUsesTemplateTag(t *testing.T) {
	t.Parallel()
	server := digitalOceanPoolFixture(t, []poolReply{
		{path: doPoolsPath + "/a/members?per_page=200", body: `{"droplets":[{"droplet_id":1,"status":"active"}]}`},
		{path: doPoolsPath + "/a", body: `{"autoscale_pool":{"id":"a","droplet_template":{"tags":["first:blue","second"]}}}`},
		{path: "/v2/droplets?per_page=200&tag_name=first%3Ablue", body: `{"droplets":[]}`},
	})
	expectPoolResult(t, poolTool(t, server, "group_members", map[string]any{"id": "a"}),
		`{"members":[{"id":"1","name":"Droplet 1","state":"running","tunnel":false}]}`)
}
