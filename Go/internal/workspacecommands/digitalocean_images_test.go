package workspacecommands

// Tested machine images on DigitalOcean (#9619): the workspace_image tool against a fake
// DigitalOcean. No real account is reached.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type imageAPI struct {
	said    []string
	bodies  map[string]map[string]any
	answers map[string]struct {
		status int
		body   string
	}
}

func (a *imageAPI) on(route string, status int, body string) {
	a.answers[route] = struct {
		status int
		body   string
	}{status, body}
}

func imageServer(t *testing.T, scope string) (*Server, *imageAPI) {
	t.Helper()
	a := &imageAPI{bodies: map[string]map[string]any{}, answers: map[string]struct {
		status int
		body   string
	}{}}
	config, err := digitalOceanAPI(map[string]any{"api": "https://api.digitalocean.com"})
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(config, quick, nil, "test")
	s.Provider.Env = func(name string) (string, bool) {
		switch name {
		case DigitalOceanSecret:
			return "fixture", true
		case DigitalOceanScopeSecret:
			return scope, scope != ""
		}
		return "", false
	}
	s.Provider.Fetch = func(r *http.Request, _ time.Duration) (int, http.Header, []byte, error) {
		route := r.Method + " " + r.URL.RequestURI()
		a.said = append(a.said, route)
		if r.Body != nil {
			data, _ := io.ReadAll(r.Body)
			var body map[string]any
			if json.Unmarshal(data, &body) == nil {
				a.bodies[route] = body
			}
		}
		answer, ok := a.answers[route]
		if !ok {
			t.Fatalf("unexpected request %s", route)
		}
		return answer.status, http.Header{}, []byte(answer.body), nil
	}
	return s, a
}

func imageTool(t *testing.T, s *Server, args map[string]any) (map[string]any, bool) {
	t.Helper()
	response, err := s.Handle("tools/call", map[string]any{"name": "workspace_image", "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	out := response.(map[string]any)
	failed, _ := out["isError"].(bool)
	content, _ := out["structuredContent"].(map[string]any)
	if failed {
		content = map[string]any{"words": fmt.Sprint(out["content"])}
	}
	return content, failed
}

const testFingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// A build makes a builder of the smallest size, with its own tag (never a workspace), the
// build script and its fingerprint, and no ssh key from here when no folder is given.
func TestImageBuildMakesATaggedBuilder(t *testing.T) {
	t.Parallel()
	s, a := imageServer(t, "droplet:create image:create image:delete")
	a.on("POST /v2/droplets", http.StatusAccepted, `{"droplet":{"id":631039043}}`)
	out, failed := imageTool(t, s, map[string]any{"action": "build", "name": "agentloops-image-0123456789abcdef",
		"region": "nyc3", "base": "ubuntu-24-04-x64", "fingerprint": testFingerprint})
	if failed || out["id"] != "631039043" {
		t.Fatalf("%v", out)
	}
	body := a.bodies["POST /v2/droplets"]
	if body["size"] != imageBuilderSize || fmt.Sprint(body["tags"]) != "["+imageBuilderTag+"]" ||
		!strings.Contains(fmt.Sprint(body["user_data"]), testFingerprint) || strings.Contains(fmt.Sprint(body["user_data"]), "${") {
		t.Fatalf("builder body %v", body)
	}
}

// A connection without the image scopes makes no builder: it could never be snapshotted.
func TestImageBuildNeedsTheImageScopes(t *testing.T) {
	t.Parallel()
	s, a := imageServer(t, "droplet:create droplet:read")
	out, failed := imageTool(t, s, map[string]any{"action": "build", "name": "agentloops-image-0123456789abcdef",
		"region": "nyc3", "fingerprint": testFingerprint})
	if !failed || len(a.said) != 0 {
		t.Fatalf("a build without image:create asked the provider: %v %v", out, a.said)
	}
	if _, failed := imageTool(t, s, map[string]any{"action": "build", "name": "not-ours", "region": "nyc3",
		"fingerprint": testFingerprint}); !failed {
		t.Fatal("a name outside the image prefix is refused")
	}
}

// A snapshot is only of a builder, and only once it is off.
func TestImageSnapshotOnlyOfAnOffBuilder(t *testing.T) {
	t.Parallel()
	s, a := imageServer(t, "")
	a.on("GET /v2/droplets/42", http.StatusOK, `{"droplet":{"status":"active","tags":["agentloops-image-builder"]}}`)
	if _, failed := imageTool(t, s, map[string]any{"action": "snapshot", "id": "42", "name": "agentloops-image-ab"}); !failed {
		t.Fatal("a builder still on was snapshotted")
	}
	a.on("GET /v2/droplets/43", http.StatusOK, `{"droplet":{"status":"off","tags":["agents"]}}`)
	if _, failed := imageTool(t, s, map[string]any{"action": "snapshot", "id": "43", "name": "agentloops-image-ab"}); !failed {
		t.Fatal("a workspace that is not a builder was snapshotted")
	}
	a.on("GET /v2/droplets/44", http.StatusOK, `{"droplet":{"status":"off","tags":["agentloops-image-builder"]}}`)
	a.on("POST /v2/droplets/44/actions", http.StatusCreated, `{"action":{"id":7}}`)
	out, failed := imageTool(t, s, map[string]any{"action": "snapshot", "id": "44", "name": "agentloops-image-ab"})
	if failed || out["action"] != "7" || a.bodies["POST /v2/droplets/44/actions"]["type"] != "snapshot" {
		t.Fatalf("%v %v", out, a.bodies)
	}
	a.on("GET /v2/droplets/45", http.StatusOK, `{"droplet":{"status":"off","tags":["agentloops-image-builder"]}}`)
	a.on("POST /v2/droplets/45/actions", http.StatusForbidden, `{"id":"forbidden","message":"You are missing the required permission image:create."}`)
	out, failed = imageTool(t, s, map[string]any{"action": "snapshot", "id": "45", "name": "agentloops-image-ab"})
	if !failed || !strings.Contains(fmt.Sprint(out), "image:create") {
		t.Fatalf("a refusal names the scope: %v", out)
	}
}

// The inventory is the account's Agent Loops snapshots and builders only; a delete of one
// already gone is no failure, and a snapshot that is not ours is never deleted.
func TestImageInventoryAndDeletes(t *testing.T) {
	t.Parallel()
	s, a := imageServer(t, "")
	a.on("GET /v2/snapshots?resource_type=droplet&per_page=200", http.StatusOK, `{"snapshots":[
		{"id":"11","name":"agentloops-image-ab","created_at":"2026-12-17T10:00:00Z","size_gigabytes":2.4},
		{"id":"12","name":"my-own-backup","created_at":"2026-12-17T10:00:00Z"}]}`)
	a.on("GET /v2/droplets?per_page=200&tag_name=agentloops-image-builder", http.StatusOK,
		`{"droplets":[{"id":44,"name":"agentloops-image-ab","status":"off"}]}`)
	out, failed := imageTool(t, s, map[string]any{"action": "inventory"})
	if failed || len(out["images"].([]any)) != 1 || len(out["builders"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
	a.on("GET /v2/snapshots/12", http.StatusOK, `{"snapshot":{"name":"my-own-backup"}}`)
	if _, failed := imageTool(t, s, map[string]any{"action": "delete_image", "id": "12"}); !failed {
		t.Fatal("a snapshot that is not ours was deleted")
	}
	a.on("GET /v2/snapshots/13", http.StatusNotFound, `{"id":"not_found"}`)
	if out, failed := imageTool(t, s, map[string]any{"action": "delete_image", "id": "13"}); failed || out["deleted"] != true {
		t.Fatalf("one already gone: %v", out)
	}
	a.on("GET /v2/snapshots/11", http.StatusOK, `{"snapshot":{"name":"agentloops-image-ab"}}`)
	a.on("DELETE /v2/snapshots/11", http.StatusNoContent, ``)
	if out, failed := imageTool(t, s, map[string]any{"action": "delete_image", "id": "11"}); failed || out["deleted"] != true {
		t.Fatalf("%v", out)
	}
}

// A create from a tested image sends its ID as a number, and only a verifier runs the check
// first in its user data; a plain create runs none.
func TestImageCreateNumbersTheImageAndChecksOnlyVerifiers(t *testing.T) {
	t.Parallel()
	body := map[string]any{"image": "${image}", "user_data": digitalOceanFirstBoot}
	request := &Request{Body: body}
	values := map[string]string{"image": "214587123"}
	made := imageCreate(request, values)
	if made.Body.(map[string]any)["image"] != json.Number("214587123") || values["imageCheck"] != "" {
		t.Fatalf("%v %q", made.Body, values["imageCheck"])
	}
	values = map[string]string{"image": "ubuntu-24-04-x64", "verifyImage": "true"}
	made = imageCreate(request, values)
	if made.Body.(map[string]any)["image"] != "${image}" || values["imageCheck"] != ImageCheckScript {
		t.Fatalf("%v", made.Body)
	}
	filled := Fill(digitalOceanFirstBoot, values, false)
	if !strings.HasPrefix(filled, "#!/bin/sh\n"+ImageCheckScript) {
		t.Fatalf("the check is not first: %.200s", filled)
	}
	for _, script := range []string{ImageBuildScript, ImageCheckScript} {
		if strings.Contains(script, "${") {
			t.Fatal("a script holds ${, which a request would fill in")
		}
	}
	if len(ImageSetupDigest()) != 64 {
		t.Fatal("the set-up digest is a sha256")
	}
}
