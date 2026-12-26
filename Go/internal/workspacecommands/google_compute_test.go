package workspacecommands

// Compute Engine's set-up calls (#9933, specs/7796-gce-guided-setup §4, §5, §6) against the
// fake Google of google_test.go, with the bodies the live proof recorded on #7793.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// atPacific puts this machine's clock in Pacific time, for the nearest zones first.
func atPacific(t *testing.T) {
	t.Helper()
	before := localOffset
	localOffset = func() float64 { return -8 }
	t.Cleanup(func() { localOffset = before })
}

func TestComputeOptionsAreTheProjectsZonesAndTheRecommendedTypes(t *testing.T) {
	atPacific(t)
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	form := p.Config.Making.Form(p)
	properties := form["properties"].(map[string]any)
	zone := properties["zone"].(map[string]any)
	// The provider's zone first, then the nearest; a zone that is down is left out.
	if fmt.Sprint(zone["enum"]) != "[us-west1-b us-central1-a europe-west1-b]" || zone["default"] != "us-west1-b" ||
		zone["x-titles"].(map[string]any)["us-west1-b"] != "us-west1-b (Oregon)" {
		t.Errorf("%+v", zone)
	}
	machine := properties["machineType"].(map[string]any)
	// The recommended types the project has, smallest first; a deprecated one is left out.
	if fmt.Sprint(machine["enum"]) != "[e2-small e2-standard-2 n2d-standard-2]" || machine["default"] != "e2-standard-2" {
		t.Errorf("%+v", machine)
	}
	costs := machine["x-costs"].(map[string]any)
	if costs["e2-standard-2"] != "about $49/month" || costs["e2-small"] != "about $12/month" || costs["n2d-standard-2"] != nil {
		t.Errorf("a type out of the table shows no price: %+v", costs)
	}
	if machine["x-titles"].(map[string]any)["e2-standard-2"] != "e2-standard-2 · 2 vCPUs · 8 GB · about $49/month" {
		t.Errorf("%+v", machine["x-titles"])
	}
	sizes := machine["x-sizes"].(map[string]any)
	if fmt.Sprint(sizes["e2-standard-2"].(map[string]any)["zones"]) != "[us-west1-b us-central1-a]" ||
		fmt.Sprint(sizes["n2d-standard-2"].(map[string]any)["zones"]) != "[us-central1-a]" {
		t.Errorf("each type says the zones that are up and have it: %+v", sizes)
	}
	description, _ := machine["description"].(string)
	if !strings.Contains(description, "about $49/month while the VM runs") || !strings.Contains(description, "December 2026") ||
		!strings.Contains(description, "Google bills the exact amount.") {
		t.Errorf("%s", description)
	}
	if _, ok := properties["project"]; ok {
		t.Error("the project is on the provider, not in the form")
	}
}

func TestTheFormIsThePlainOneWhenTheProjectCannotBeRead(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, refuseFor: "/zones", refusal: `{"error":{"code":403,"message":"Required 'compute.zones.list' permission for 'projects/p'"}}`}
	p, _ := gcpProvider(t, f)
	zone := p.Config.Making.Form(p)["properties"].(map[string]any)["zone"].(map[string]any)
	if zone["default"] != "us-west1-b" || zone["enum"] != nil {
		t.Errorf("%+v", zone)
	}
}

func TestAMakeGoesToTheZoneChosenAndIsListedAndDeletedThere(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	w, said, err := p.Create("agents-1", map[string]any{"zone": "us-central1-a", "machineType": "e2-standard-2"}, "true")
	if err != nil || w.Name != "agents-1" || w.Values["zone"] != "us-central1-a" {
		t.Fatalf("%v %+v", err, w)
	}
	if len(said) != 1 || said[0] != "Asked Google for VM agents-1 (us-central1-a (Iowa), e2-standard-2 · 2 vCPUs · 8 GB · about $49/month)." {
		t.Errorf("%q", said)
	}
	made, _ := json.Marshal(f.made)
	if !strings.Contains(string(made), `"machineType":"zones/us-central1-a/machineTypes/e2-standard-2"`) ||
		!strings.Contains(string(made), `"tags":{"items":["agents-ssh"]}`) {
		t.Errorf("%s", made)
	}
	if len(f.requestIDs) != 1 || uuid.Validate(f.requestIDs[0]) != nil {
		t.Errorf("the insert's requestId is an RFC 4122 UUID: %q", f.requestIDs)
	}
	if err := p.Delete("agents-1"); err != nil || f.requests[len(f.requests)-1] != "DELETE /compute/v1/projects/p/zones/us-central1-a/instances/agents-1" {
		t.Errorf("%v %q", err, f.requests)
	}
}

func TestARetriedMakeSendsTheSameRequestIDAndMakesOneVM(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, unavailable: 1}
	p, _ := gcpProvider(t, f)
	options := map[string]any{"zone": "us-west1-b", "machineType": "e2-small"}
	if _, _, err := p.Create("agents-1", options, "true"); err == nil {
		t.Fatal("a 503 is a failed try")
	}
	if _, _, err := p.Create("agents-1", options, "true"); err != nil {
		t.Fatal(err)
	}
	if len(f.requestIDs) != 2 || f.requestIDs[0] != f.requestIDs[1] || len(f.inserts) != 1 {
		t.Errorf("a retry is the same insert: %q %v", f.requestIDs, f.inserts)
	}
	// Made and deleted, a make of the name is a new insert, with a new requestId.
	if err := p.Delete("agents-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Create("agents-1", options, "true"); err != nil {
		t.Fatal(err)
	}
	if len(f.requestIDs) != 3 || f.requestIDs[2] == f.requestIDs[0] || len(f.inserts) != 2 {
		t.Errorf("%q", f.requestIDs)
	}
}

func TestAMakeAdoptsTheLabelledVMOfItsName(t *testing.T) {
	// The same first boot as the earlier try: the VM is the one it made.
	f := &fakeGoogle{states: map[string]string{"agents-1": "RUNNING"},
		metadataOf: map[string][]any{"agents-1": {map[string]any{"key": gceFirstBootKey, "value": firstBootID("true")}}}}
	p, _ := gcpProvider(t, f)
	w, said, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "true")
	if err != nil || w.ID != "agents-1" || len(said) != 1 || !strings.Contains(said[0], "an earlier try made") {
		t.Fatalf("%v %+v %q", err, w, said)
	}
	if len(f.requestIDs) != 0 {
		t.Errorf("nothing is made: %q", f.requestIDs)
	}
}

func TestAForeignVMsNameIsRefusedWithAnotherName(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, foreign: map[string]bool{"agents-1": true}}
	p, _ := gcpProvider(t, f)
	_, _, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "true")
	if err == nil || err.Error() != "A VM called agents-1 already exists in us-west1-b (alreadyExists). Choose another name, such as agents-2. No VM was made." {
		t.Fatalf("%v", err)
	}
	// The refusal is over: a new name is a new insert.
	if _, _, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "true"); err == nil || f.requestIDs[0] == f.requestIDs[1] {
		t.Errorf("%v %q", err, f.requestIDs)
	}
}

func TestAZoneWithNoRoomIsSaidFromTheOperation(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{},
		opError: `{"code":"ZONE_RESOURCE_POOL_EXHAUSTED","message":"The zone 'projects/p/zones/us-west1-b' does not have enough resources available to fulfill the request."}`}
	p, _ := gcpProvider(t, f)
	_, _, err := p.Create("agents-1", map[string]any{"zone": "us-west1-b", "machineType": "e2-standard-2"}, "true")
	if err == nil || err.Error() != "Google has no room for e2-standard-2 in us-west1-b now (ZONE_RESOURCE_POOL_EXHAUSTED). Choose another zone or machine type. No VM was made." {
		t.Fatalf("%v", err)
	}
	if f.requests[len(f.requests)-1] != "POST /compute/v1/projects/p/zones/us-west1-b/operations/op-1/wait" {
		t.Errorf("%q", f.requests)
	}
	f.opError = ""
	if _, _, err := p.Create("agents-1", map[string]any{"zone": "us-central1-a", "machineType": "e2-standard-2"}, "true"); err != nil {
		t.Fatal(err)
	}
}

func TestAUsedUpQuotaSaysToChooseAnotherZone(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, refuseFor: "/zones/us-west1-b/instances",
		refusal: `{"error":{"code":403,"message":"Quota 'CPUS' exceeded.  Limit: 8.0 in region us-west1.","errors":[{"reason":"quotaExceeded"}]}}`}
	p, _ := gcpProvider(t, f)
	_, _, err := p.Create("agents-1", map[string]any{"zone": "us-west1-b", "machineType": "e2-standard-8"}, "true")
	if err == nil || !strings.HasPrefix(err.Error(), "The project's quota in us-west1 is used up (QUOTA_EXCEEDED): ") ||
		!strings.Contains(err.Error(), "Quota 'CPUS' exceeded.") || !strings.HasSuffix(err.Error(), "Choose another zone, or ask for more quota in Google Cloud ▸ IAM & Admin ▸ Quotas. No VM was made.") {
		t.Fatalf("%v", err)
	}
	if code := GoogleRefusalCode(err.Error()); code != "" {
		t.Errorf("a quota is not a credential state: %s", code)
	}
}

func TestAMakeChecksItsZoneAndMachineType(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	if _, _, err := p.Create("agents-1", map[string]any{"zone": "us-west1-b/../x", "machineType": "e2-small"}, "true"); err == nil ||
		!strings.HasPrefix(err.Error(), "Choose a zone") {
		t.Errorf("%v", err)
	}
	if len(f.requestIDs) != 0 {
		t.Error("nothing is sent")
	}
}

func TestTheRequestIDsKeptAreBounded(t *testing.T) {
	g := &gce{}
	first := g.requestFor("z/agents-0")
	for i := 1; i <= gceRequestsMost; i++ {
		g.requestFor(fmt.Sprintf("z/agents-%d", i))
	}
	if len(g.requests) != gceRequestsMost {
		t.Errorf("%d kept", len(g.requests))
	}
	if g.requestFor("z/agents-0") == first {
		t.Error("the oldest went first")
	}
}

func TestTheProjectCheckSaysItCanBeUsed(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	out, err := p.Config.google.check(p)
	if err != nil || out["state"] != "connected" || out["computeOn"] != true || out["canList"] != true || out["createProven"] != false {
		t.Errorf("%v %+v", err, out)
	}
}

func TestTheProjectCheckGivesTheAdminsAction(t *testing.T) {
	cases := []struct {
		refusal, state, page, message string
	}{
		// The bodies proved on #9931 (#7793).
		{`{"error":{"code":403,"message":"Compute Engine API has not been used in project p before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/compute.googleapis.com/overview?project=p then retry.","errors":[{"reason":"accessNotConfigured"}],"status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED"}]}}`,
			"api_disabled", "https://console.cloud.google.com/apis/library/compute.googleapis.com?project=p", "Please turn on the Compute Engine API in the Google Cloud project p"},
		{`{"error":{"code":403,"message":"Required 'compute.machineTypes.list' permission for 'projects/p'","errors":[{"reason":"forbidden"}]}}`,
			"permission_denied", "https://console.cloud.google.com/iam-admin/iam?project=p", "Google said it is missing the permission compute.machineTypes.list."},
		{`{"error":{"code":403,"message":"Request had insufficient authentication scopes.","status":"PERMISSION_DENIED"}}`,
			"scope_missing", "", ""},
		{`{"error":{"code":403,"message":"This API method requires billing to be enabled. Please enable billing on project p: the billing account for the owning project is disabled."}}`,
			"billing_disabled", "https://console.cloud.google.com/billing/linkedaccount?project=p", "Please link a billing account to the Google Cloud project p"},
	}
	for _, c := range cases {
		f := &fakeGoogle{states: map[string]string{}, refuseFor: "/machineTypes", refusal: c.refusal}
		p, _ := gcpProvider(t, f)
		out, err := p.Config.google.check(p)
		if err != nil || out["state"] != c.state || fmt.Sprint(out["action"]) == "" {
			t.Errorf("%s: %v %+v", c.state, err, out)
			continue
		}
		if page, _ := out["page"].(string); page != c.page {
			t.Errorf("%s: %q", c.state, page)
		}
		if message, _ := out["message"].(string); !strings.Contains(message, c.message) {
			t.Errorf("%s: %q", c.state, message)
		}
	}
}

func TestTheProjectsArePagedToTwoHundred(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	for i := range 260 {
		f.projects = append(f.projects, fmt.Sprintf("project-%03d", i))
	}
	p, _ := gcpProvider(t, f)
	cursor, seen := "", 0
	for range 10 {
		page, err := p.Config.google.projects(p, cursor)
		if err != nil {
			t.Fatal(err)
		}
		projects := page["projects"].([]any)
		seen += len(projects)
		if seen == 50 && projects[0].(map[string]any)["id"] != "project-000" || projects[0].(map[string]any)["number"] == nil {
			t.Errorf("%+v", projects[0])
		}
		next, _ := page["next"].(string)
		if next == "" {
			if page["more"] != true {
				t.Error("past 200, it says there are more, to type")
			}
			break
		}
		cursor = next
	}
	if seen != gceProjectsMost {
		t.Errorf("%d projects", seen)
	}
	// The projects are read with the Resource Manager's read-only scope.
	if f.projectsAuth != "Bearer ya29.projects" { //nolint:gosec // G101: a test's fake token
		t.Errorf("%q", f.projectsAuth)
	}
	if _, err := p.Config.google.projects(p, "200:x"); err == nil {
		t.Error("a cursor past 200 is refused")
	}
}

func TestNoProjectIsAnEmptyList(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	page, err := p.Config.google.projects(p, "")
	if err != nil || fmt.Sprint(page) != "map[projects:[]]" {
		t.Errorf("%v %+v", err, page)
	}
}

func TestTheServerOffersTheSetUpCalls(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	s := NewServer(p.Config, quick, p.Run, "test")
	s.Provider = p
	answer, err := s.Handle("tools/call", map[string]any{"name": "gcp_check", "arguments": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if state := answer.(map[string]any)["structuredContent"].(map[string]any)["state"]; state != "connected" {
		t.Errorf("%+v", answer)
	}
	if _, err := s.Handle("tools/call", map[string]any{"name": "gcp_projects", "arguments": map[string]any{}}); err != nil {
		t.Error(err)
	}
}

func TestNextNames(t *testing.T) {
	for name, want := range map[string]string{"agents-1": "agents-2", "agents-9": "agents-10", "devbox": "devbox-2", "vm2": "vm2-2"} {
		if got := nextName(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
