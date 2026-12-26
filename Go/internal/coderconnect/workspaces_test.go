package coderconnect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeWorkspaces is a Coder deployment's workspace and template API as v2.39.7 answered
// #7795 and #9828: a member in one organization, workspaces paged by limit and offset,
// templates as one array, authcheck by template, a create that is 409 for a name taken.
type fakeWorkspaces struct {
	mu         sync.Mutex
	workspaces []Workspace
	templates  []Template
	canCreate  bool
	canUse     map[string]bool
	quota      [2]int64 // consumed, budget; budget 0: Community, no quota route
	creates    int
	calls      []string
	// loseCreate makes the next create's answer a 502 after Coder made it.
	loseCreate bool
	// refuseChecks makes every authcheck a 400.
	refuseChecks bool
	server       *httptest.Server
}

const (
	member = "u-member"
	org    = "o-default"
)

func newFakeWorkspaces(t *testing.T) *fakeWorkspaces {
	t.Helper()
	f := &fakeWorkspaces{canCreate: true, canUse: map[string]bool{"t-docker": true, "t-gpu": false}}
	for i := range 120 {
		f.workspaces = append(f.workspaces, Workspace{ID: fmt.Sprintf("w-%03d", i), Name: fmt.Sprintf("ws-%03d", i), OwnerID: member,
			OrganizationID: org, TemplateID: "t-docker", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	}
	f.templates = []Template{
		{ID: "t-docker", Name: "docker", OrganizationID: org, OrganizationName: "coder", ActiveVersionID: "v-docker"},
		{ID: "t-gpu", Name: "gpu", OrganizationID: org, ActiveVersionID: "v-gpu"},
		{ID: "t-old", Name: "old", OrganizationID: org, ActiveVersionID: "v-old", Deprecated: true},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeWorkspaces) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.Header.Get("Coder-Session-Token") != "k1-scoped" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := r.URL.Path
	switch {
	case path == "/api/v2/workspaces":
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		end := min(offset+limit, len(f.workspaces))
		page := []Workspace{}
		if offset < end {
			page = f.workspaces[offset:end]
		}
		write(map[string]any{"workspaces": page, "count": len(f.workspaces)})
	case path == "/api/v2/users/me":
		write(map[string]any{"id": member, "username": "member", "organization_ids": []string{org}})
	case path == "/api/v2/organizations/"+org+"/templates":
		write(f.templates)
	case path == "/api/v2/authcheck":
		f.authcheck(w, r)
	case strings.HasSuffix(path, "/workspace-quota"):
		if f.quota[1] == 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		write(map[string]int64{"credits_consumed": f.quota[0], "budget": f.quota[1]})
	case path == "/api/v2/templateversions/v-docker/rich-parameters":
		write([]map[string]any{
			{"name": "region", "type": "string", "form_type": "dropdown", "required": true,
				"options": []map[string]string{{"name": "EU", "value": "eu"}}},
			{"name": "files", "type": "list(string)", "form_type": "multi-select", "required": false},
		})
	case path == "/api/v2/templateversions/v-docker/external-auth":
		write([]map[string]any{{"id": "github", "display_name": "GitHub", "authenticated": true}})
	case path == "/api/v2/organizations/"+org+"/members/"+member+"/workspaces" && r.Method == http.MethodPost:
		var body struct {
			Name       string `json:"name"`
			TemplateID string `json:"template_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for i := range f.workspaces {
			if f.workspaces[i].Name == body.Name {
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		f.creates++
		made := Workspace{ID: "w-new-" + strconv.Itoa(f.creates), Name: body.Name, OwnerID: member, OrganizationID: org,
			TemplateID: body.TemplateID, CreatedAt: time.Now()}
		made.LatestBuild.ID, made.LatestBuild.Status = "b-1", "pending"
		f.workspaces = append(f.workspaces, made)
		if f.loseCreate {
			f.loseCreate = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
		write(made)
	case strings.HasPrefix(path, "/api/v2/users/"+member+"/workspace/"):
		name := strings.TrimPrefix(path, "/api/v2/users/"+member+"/workspace/")
		for i := range f.workspaces {
			if f.workspaces[i].Name == name {
				write(f.workspaces[i])
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case strings.HasPrefix(path, "/api/v2/workspaces/"):
		id := strings.TrimPrefix(path, "/api/v2/workspaces/")
		for i := range f.workspaces {
			if f.workspaces[i].ID == id {
				write(f.workspaces[i])
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// authcheck answers by organization and template, and refuses a batch that uses
// resource_id more than 10 times, as Coder v2.39.7 does (#10556).
func (f *fakeWorkspaces) authcheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Checks map[string]authCheck `json:"checks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	// Coder v2.39.7 takes resource_id at most 10 times in one batch (#10556).
	ids := 0
	for _, c := range body.Checks {
		if c.Object.ResourceID != "" {
			ids++
		}
	}
	if ids > 10 || f.refuseChecks {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"message": fmt.Sprintf("Endpoint only supports using \"resource_id\" field 10 times, found %d usages", ids)})
		return
	}
	out := map[string]bool{}
	for k, c := range body.Checks {
		switch c.Object.ResourceType {
		case "workspace":
			out[k] = f.canCreate && c.Object.OrganizationID == org
		case "template":
			out[k] = f.canUse[c.Object.ResourceID]
		}
	}
	writeJSON(w, out)
}

func writeJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

func (f *fakeWorkspaces) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// connected is a carrier with provider p connected to f with a scoped token.
func connected(t *testing.T, f *fakeWorkspaces) *Carrier {
	t.Helper()
	store := &memStore{}
	cred := Credential{Method: MethodToken, Deployment: f.server.URL, UserID: member, Username: "member", OrgIDs: []string{org}}
	values, err := cred.secrets("k1-scoped")
	must(t, err)
	must(t, store.Set("p", values))
	return NewCarrier(store)
}

// Options lists the workspaces first, a page of 50 at a time, then the templates the account
// may use, from one authcheck batch, with the chosen template's inputs (#9830).
func TestOptionsPagesWorkspacesThenTemplates(t *testing.T) {
	f := newFakeWorkspaces(t)
	c := connected(t, f)
	ctx := context.Background()
	first, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	if len(first.Workspaces) != 50 || deref(first.NextCursor) != "50" || first.Workspaces[0].ID != "w-000" {
		t.Fatalf("first page: %d %v", len(first.Workspaces), first.NextCursor)
	}
	last, err := c.Options(ctx, "p", OptionsAsk{Cursor: "100"})
	must(t, err)
	if len(last.Workspaces) != 20 || last.NextCursor != nil {
		t.Fatalf("last page: %d %v", len(last.Workspaces), last.NextCursor)
	}
	if !first.Create.Allowed || len(first.Templates) != 1 || first.Templates[0].ID != "t-docker" || first.Template != nil {
		t.Fatalf("templates: %+v %+v", first.Create, first.Templates)
	}
	if n := f.count("POST /api/v2/authcheck"); n != 2 {
		t.Fatalf("one authcheck a page, not one a row: %d", n)
	}
	chosen, err := c.Options(ctx, "p", OptionsAsk{Template: "t-docker"})
	must(t, err)
	in := chosen.Template
	if in == nil || in.VersionId != "v-docker" || len(in.Parameters) != 2 || !in.Parameters[0].Supported ||
		in.Parameters[1].Supported || in.OpenInCoder != nil {
		t.Fatalf("inputs: %+v", in)
	}
	// A template it may not use is refused, not shown.
	if _, err := c.Options(ctx, "p", OptionsAsk{Template: "t-gpu"}); code(err) != NeedsPermission {
		t.Fatalf("gpu: %v", err)
	}
	// No create permission: no templates, said as no_permission, never read from an empty list.
	f.canCreate = false
	none, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	if none.Create.Allowed || deref(none.Create.Reason) != NoPermission || len(none.Templates) != 0 || len(none.Workspaces) != 50 {
		t.Fatalf("no create: %+v", none.Create)
	}
	// A narrow scope lists no templates (200 []): authcheck still says create is allowed.
	f.canCreate, f.templates = true, nil
	empty, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	if !empty.Create.Allowed || len(empty.Templates) != 0 {
		t.Fatalf("empty: %+v", empty.Create)
	}
	// A spent quota stops create before Coder is asked.
	f.quota = [2]int64{10, 10}
	spent, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	if spent.Create.Allowed || deref(spent.Create.Reason) != Quota || spent.Create.QuotaBudget == nil || *spent.Create.QuotaBudget != 10 {
		t.Fatalf("quota: %+v", spent.Create)
	}
}

// An organization with more than 10 templates: authcheck goes in batches of at most 10
// resource checks, so a page of 50 is shown; a refused authcheck still shows the workspaces,
// with the reason the templates are not (#10556).
func TestOptionsChecksManyTemplatesInBatches(t *testing.T) {
	f := newFakeWorkspaces(t)
	for i := range 57 {
		id := fmt.Sprintf("t-%02d", i)
		f.templates = append(f.templates, Template{ID: id, Name: id, OrganizationID: org, ActiveVersionID: "v-" + id})
		f.canUse[id] = i%2 == 0
	}
	c := connected(t, f)
	ctx := context.Background()
	first, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	// 59 live templates: the first page is t-docker, t-gpu and t-00…t-47 (24 usable).
	if !first.Create.Allowed || len(first.Templates) != 25 || deref(first.NextTemplateCursor) != "50" || len(first.Workspaces) != 50 {
		t.Fatalf("first: %+v %d %v", first.Create, len(first.Templates), first.NextTemplateCursor)
	}
	if n := f.count("POST /api/v2/authcheck"); n != 5 {
		t.Fatalf("authcheck batches for 50 templates: %d, want 5", n)
	}
	// The chosen template, off the page of 49, is the 50th check, in the last batch.
	chosen, err := c.Options(ctx, "p", OptionsAsk{TemplateCursor: "10", Template: "t-docker"})
	must(t, err)
	if chosen.Template == nil || chosen.Template.VersionId != "v-docker" || f.count("POST /api/v2/authcheck") != 10 {
		t.Fatalf("chosen: %+v", chosen.Template)
	}
	f.refuseChecks = true
	refused, err := c.Options(ctx, "p", OptionsAsk{})
	must(t, err)
	if refused.Create.Allowed || deref(refused.Create.Reason) != TemplatesUnread || len(refused.Templates) != 0 || len(refused.Workspaces) != 50 {
		t.Fatalf("refused: %+v %d", refused.Create, len(refused.Workspaces))
	}
}

// One create per operation: a repeated create of the reserved name is 409 and adopts the
// workspace by an exact lookup; a lost answer is said lost, then a lookup adopts it; a
// workspace with the name that this operation did not make is a mismatch (#9830).
func TestCreateAdoptsByExactLookup(t *testing.T) {
	f := newFakeWorkspaces(t)
	c := connected(t, f)
	ctx := context.Background()
	began := time.Now()
	ask := CreateAsk{Operation: "op-12345678", Choice: "template", Name: ReservedName("build box", "op-12345678"),
		Template: "t-docker", IntentAt: began, Parameters: []wire.CoderParameterValue{{Name: "region", Value: "eu"}}}
	if !strings.HasPrefix(ask.Name, "build-box-") || len(ask.Name) > NameMost {
		t.Fatalf("name %q", ask.Name)
	}
	made := c.Create(ctx, "p", &ask)
	if made.Outcome != Created || !made.Sent || made.Workspace == nil || made.Organization != org || made.BuildID != "b-1" {
		t.Fatalf("create: %+v", made)
	}
	again := c.Create(ctx, "p", &ask)
	if again.Outcome != Adopted || again.Workspace.ID != made.Workspace.ID || f.creates != 1 {
		t.Fatalf("repeat: %+v, %d creates", again, f.creates)
	}

	lost := ask
	lost.Operation, lost.Name = "op-lost-0001", ReservedName("build box", "op-lost-0001")
	f.loseCreate = true
	gone := c.Create(ctx, "p", &lost)
	if gone.Outcome != Lost || !gone.Sent || gone.Code != Unknown {
		t.Fatalf("lost: %+v", gone)
	}
	found := c.Lookup(ctx, "p", &lost)
	if found.Outcome != Adopted || found.Workspace == nil || f.creates != 2 {
		t.Fatalf("lookup: %+v", found)
	}

	old := ask
	old.Operation, old.Name = "op-old-00001", "ws-007"
	if m := c.Create(ctx, "p", &old); m.Outcome != Mismatch || m.Workspace.ID != "w-007" || f.creates != 2 {
		t.Fatalf("mismatch: %+v", m)
	}
	missing := ask
	missing.Operation, missing.Name = "op-none-0001", "nobody"
	if m := c.Lookup(ctx, "p", &missing); m.Outcome != Missing || m.Code != Unknown {
		t.Fatalf("missing: %+v", m)
	}

	// Refused before a create is sent: no permission, a template it may not use, a quota.
	f.canCreate = false
	if r := c.Create(ctx, "p", &lost); r.Outcome != Refused || r.Sent || r.Code != NeedsPermission {
		t.Fatalf("no create: %+v", r)
	}
	f.canCreate = true
	gpu := ask
	gpu.Template = "t-gpu"
	if r := c.Create(ctx, "p", &gpu); r.Outcome != Refused || r.Code != NeedsPermission {
		t.Fatalf("gpu: %+v", r)
	}
	f.quota = [2]int64{3, 3}
	if r := c.Create(ctx, "p", &lost); r.Outcome != Refused || r.Code != Quota {
		t.Fatalf("quota: %+v", r)
	}
	if f.creates != 2 {
		t.Fatalf("%d creates", f.creates)
	}

	// An existing workspace is checked by its UUID and is the account's own.
	pick := c.Create(ctx, "p", &CreateAsk{Operation: "op-pick-0001", Choice: "existing", Workspace: "w-003"})
	if pick.Outcome != Selected || pick.Workspace.Name != "ws-003" || pick.Sent {
		t.Fatalf("existing: %+v", pick)
	}
}

func TestReservedNameIsStableAndCodersForm(t *testing.T) {
	for _, tc := range []struct{ asked, prefix string }{
		{"", "agents-"}, {"My Box!", "my-box-"}, {"42", "agents-42-"},
		{strings.Repeat("long", 20), "longlonglonglonglonglongl-"},
	} {
		got := ReservedName(tc.asked, "op-abcdefgh")
		if got != ReservedName(tc.asked, "op-abcdefgh") || !strings.HasPrefix(got, tc.prefix) || len(got) > NameMost ||
			got == ReservedName(tc.asked, "op-other-01") {
			t.Fatalf("%q: %q", tc.asked, got)
		}
	}
}
