package workspacecommands

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeGitHub answers the Codespaces calls #9738 recorded on real accounts.
type fakeGitHub struct {
	mu            sync.Mutex
	said          []string
	installations int
	repositories  int // in the installation, or the person's own
	codespaces    []map[string]any
	newStatus     int    // codespaces/new's status, 200 when 0
	createStatus  int    // create's status, 201 when 0
	createSays    string // create's refusal
}

func (f *fakeGitHub) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.said...)
}

func (f *fakeGitHub) posts() int {
	n := 0
	for _, r := range f.requests() {
		if strings.HasPrefix(r, "POST /repos/") {
			n++
		}
	}
	return n
}

func (f *fakeGitHub) repos(from, to int) []any {
	out := []any{}
	for i := from; i < to && i < f.repositories; i++ {
		out = append(out, map[string]any{"full_name": fmt.Sprintf("alexec/repo-%d", i), "private": i%2 == 0,
			"default_branch": "main", "archived": i == 1})
	}
	return out
}

func (f *fakeGitHub) serve(t *testing.T) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.said = append(f.said, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(data)))
		page := 1
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		path := r.URL.Path
		write := func(status int, v any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case path == "/user/installations":
			all := make([]any, 0, f.installations)
			for i := range f.installations {
				all = append(all, map[string]any{"id": 100 + i, "account": map[string]any{"login": "alexec"}})
			}
			write(200, map[string]any{"total_count": len(all), "installations": all})
		case strings.HasPrefix(path, "/user/installations/"):
			write(200, map[string]any{"total_count": f.repositories, "repositories": f.repos((page-1)*100, page*100)})
		case path == "/user/repos":
			write(200, f.repos((page-1)*100, page*100))
		case strings.HasSuffix(path, "/codespaces/new"):
			if f.newStatus != 0 {
				write(f.newStatus, map[string]any{"message": "Resource not accessible by integration"})
				return
			}
			write(200, map[string]any{"billable_owner": map[string]any{"login": "acme"}, "defaults": map[string]any{"location": "UsWest"}})
		case strings.HasSuffix(path, "/codespaces/machines"):
			write(200, map[string]any{"total_count": 2, "machines": []any{
				map[string]any{"name": "basicLinux32gb", "display_name": "2 cores, 8 GB RAM, 32 GB storage", "cpus": 2,
					"memory_in_bytes": 8589934592, "storage_in_bytes": 34359738368, "prebuild_availability": nil},
				map[string]any{"name": "standardLinux32gb", "display_name": "4 cores, 16 GB RAM, 32 GB storage", "cpus": 4,
					"memory_in_bytes": 17179869184, "storage_in_bytes": 34359738368, "prebuild_availability": "ready"}}})
		case r.Method == http.MethodGet && (path == "/user/codespaces" || strings.HasSuffix(path, "/codespaces")):
			write(200, map[string]any{"total_count": len(f.codespaces), "codespaces": f.codespaces})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/codespaces"):
			if f.createStatus >= 400 {
				write(f.createStatus, map[string]any{"message": f.createSays})
				return
			}
			var asked map[string]any
			_ = json.Unmarshal(data, &asked)
			made := map[string]any{"name": fmt.Sprintf("fluffy-octo-%d", len(f.codespaces)+1), "display_name": asked["display_name"],
				"state": "Queued", "git_status": map[string]any{"ref": "main"}, "idle_timeout_minutes": 240}
			f.codespaces = append(f.codespaces, made)
			status := f.createStatus
			if status == 0 {
				status = http.StatusCreated
			}
			write(status, made)
		default:
			write(404, map[string]any{"message": "Not Found"})
		}
	}))
	t.Cleanup(s.Close)
	return fmt.Sprintf(`{"preset":"codespaces-api","api":%q}`, s.URL)
}

func TestCodespacesWithTheAppListTheInstallationsRepositoriesInPages(t *testing.T) {
	f := &fakeGitHub{installations: 1, repositories: 150}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghu_test")
	first, err := p.Config.codespaces.repositories(p, "")
	if err != nil {
		t.Fatal(err)
	}
	listed, _ := first["repositories"].([]any)
	// repo-1 is archived: it can't have a codespace.
	if first["method"] != "app" || first["state"] != "connected" || len(listed) != 99 || first["next"] != "0:2" || first["blank"] != nil {
		t.Fatalf("%v", first)
	}
	second, err := p.Config.codespaces.repositories(p, "0:2")
	if listed, _ := second["repositories"].([]any); err != nil || len(listed) != 50 || second["next"] != nil {
		t.Fatalf("%v %v", err, second)
	}
	if !contains(f.requests(), "GET /user/installations/100/repositories?per_page=100&page=2") {
		t.Errorf("%q", f.requests())
	}
	if _, err := p.Config.codespaces.repositories(p, "x"); err == nil {
		t.Error("a cursor that is not one was read")
	}
}

func TestCodespacesWithTheAppAndNoInstallationSayNotInstalled(t *testing.T) {
	f := &fakeGitHub{}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghu_test")
	got, err := p.Config.codespaces.repositories(p, "")
	if err != nil || got["state"] != "not_installed" || got["install"] != codespacesAppInstall {
		t.Fatalf("%v %v", err, got)
	}
	// The form is the plain one.
	form := p.Config.Making.Form(p)
	if at(form, "properties.repository.default") != BlankCodespace {
		t.Errorf("%v", form)
	}
}

func TestCodespacesWithAClassicTokenListTheOwnRepositoriesAndTheBlankTemplate(t *testing.T) {
	f := &fakeGitHub{repositories: 3}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghp_test")
	got, err := p.Config.codespaces.repositories(p, "")
	if listed, _ := got["repositories"].([]any); err != nil || got["method"] != "token" || len(listed) != 2 ||
		got["blank"] != BlankCodespace || got["next"] != nil {
		t.Fatalf("%v %v", err, got)
	}
	if f.requests()[0] != "GET /user/repos?per_page=100&page=1&sort=pushed" {
		t.Errorf("%q", f.requests())
	}
}

func TestACodespaceRepositorySaysWhoPaysAndItsMachines(t *testing.T) {
	f := &fakeGitHub{installations: 1, repositories: 1}
	s := NewServer(config(t, f.serve(t)), quick, nil, "test")
	s.Provider.Env = func(name string) (string, bool) { return "ghu_test", name == GitHubSecret }
	out := call(t, s, "codespaces_repository", `{"repository":"acme/api"}`)
	got := at(out, "structuredContent")
	if at(got, "billableOwner") != "acme" || at(got, "location") != "UsWest" || at(got, "canCreate") != true ||
		at(got, "machines[1].title") != "4 cores · 16 GB RAM · 32 GB disk" || at(got, "machines[1].prebuild") != true {
		t.Fatalf("%v", out)
	}
	// A repository the person can only read: GitHub's words, and no create (#9738).
	f.newStatus = http.StatusForbidden
	got = at(call(t, s, "codespaces_repository", `{"repository":"agentloops-dev/agent-loops"}`), "structuredContent")
	if at(got, "canCreate") != false || fmt.Sprint(at(got, "status")) != "403" ||
		!strings.Contains(fmt.Sprint(at(got, "refused")), "Resource not accessible by integration") {
		t.Fatalf("%v", got)
	}
}

func TestTheCodespaceFormIsReadFromTheAccountAndTheMakeSaysWhatItAskedFor(t *testing.T) {
	f := &fakeGitHub{installations: 1, repositories: 1}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghu_test")
	form := p.Config.Making.Form(p)
	if at(form, "properties.repository.default") != "alexec/repo-0" || at(form, "properties.repository.x-billableOwner") != "acme" ||
		at(form, "properties.machine.default") != "basicLinux32gb" || at(form, "properties.idleTimeout.default") != CodespaceIdleTimeout {
		t.Fatalf("%v", form)
	}
	made, said, err := p.Create("agents-1", map[string]any{"machine": "standardLinux32gb"}, "")
	if err != nil || made.ID != "fluffy-octo-1" || made.Name != "agents-1" {
		t.Fatalf("%v %+v", err, made)
	}
	if !contains(f.requests(), `POST /repos/alexec/repo-0/codespaces {"display_name":"agents-1","idle_timeout_minutes":240,"machine":"standardLinux32gb"}`) {
		t.Errorf("%q", f.requests())
	}
	if !contains(said, "Asked GitHub for codespace agents-1 (alexec/repo-0, 4 cores · 16 GB RAM · 32 GB disk, paid by acme).") {
		t.Errorf("%q", said)
	}
}

// GitHub's create has no idempotency key: the list is read before each try, and a codespace
// with the new one's display name is the one an earlier try made (#9740).
func TestACodespaceMakeRetriedAfterALostAnswerMakesNoSecond(t *testing.T) {
	f := &fakeGitHub{codespaces: []map[string]any{{"name": "fluffy-octo-1", "display_name": "agents-3", "state": "Available",
		"git_status": map[string]any{"ref": "main"}}}}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghp_test")
	made, said, err := p.Create("agents-3", map[string]any{"repository": "alexec/agents"}, "")
	if err != nil || made.ID != "fluffy-octo-1" || f.posts() != 0 || len(said) != 1 || !strings.Contains(said[0], "no second one is made") {
		t.Fatalf("%v %+v %q %q", err, made, said, f.requests())
	}
}

// A 202 is GitHub retrying the create itself: the make takes its codespace and sends no
// second create.
func TestACodespaceCreateGitHubRetriesIsTheOneMade(t *testing.T) {
	f := &fakeGitHub{createStatus: http.StatusAccepted}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghp_test")
	made, _, err := p.Create("agents-4", map[string]any{"repository": "alexec/agents"}, "")
	if err != nil || made.ID != "fluffy-octo-1" || made.Name != "agents-4" || made.State != Starting || f.posts() != 1 {
		t.Fatalf("%v %+v %q", err, made, f.requests())
	}
	// A machine left out is the form's first.
	if !contains(f.requests(), `POST /repos/alexec/agents/codespaces {"display_name":"agents-4","idle_timeout_minutes":240,"machine":"basicLinux32gb"}`) {
		t.Errorf("%q", f.requests())
	}
}

// GitHub's words as they come, with the status, matched to no words (U4, #9738).
func TestACodespaceRefusalIsGitHubsOwnWords(t *testing.T) {
	f := &fakeGitHub{createStatus: http.StatusBadRequest,
		createSays: "Machine 'premiumLinux' is not available, Machine 'premiumLinux' is not allowed for this repository"}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghp_test")
	_, _, err := p.Create("agents-5", map[string]any{"repository": "alexec/agents", "machine": "premiumLinux"}, "")
	if err == nil || !strings.Contains(err.Error(), "answered 400: Machine 'premiumLinux' is not available") ||
		!strings.HasSuffix(err.Error(), codespacesNotMade) {
		t.Fatalf("%v", err)
	}
	if _, _, err := p.Create("agents-6", map[string]any{"repository": "alexec/agents", "machine": "a b"}, ""); err == nil ||
		!strings.HasPrefix(err.Error(), "Choose a machine type") {
		t.Errorf("%v", err)
	}
}

// The App can't be installed on GitHub's blank template (U3, #9738): the make is refused
// before any create.
func TestTheAppMakesNoCodespaceFromTheBlankTemplate(t *testing.T) {
	f := &fakeGitHub{}
	p, _ := apiProvider(t, f.serve(t), GitHubSecret, "ghu_test")
	_, _, err := p.Create("agents-7", map[string]any{"repository": BlankCodespace}, "")
	if err == nil || !strings.Contains(err.Error(), "needs a classic token") || f.posts() != 0 {
		t.Fatalf("%v %q", err, f.requests())
	}
}
