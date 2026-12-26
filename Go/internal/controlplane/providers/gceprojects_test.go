package providers

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A Compute Engine provider's projects and project check through providers/discover
// (#10602). The carrier is a fake: the preset's own tests check gcp_projects and gcp_check
// against the fake Google server.

// gceReadCarrier answers gcp_projects and gcp_check with answers by call, and keeps each
// call with its options.
func gceReadCarrier(h *harness, answers map[string]any, asked *[]string) {
	var mu sync.Mutex
	h.router.asking = func(_, method string, params json.RawMessage) json.RawMessage {
		var carry wire.ProviderCarry
		_ = json.Unmarshal(params, &carry)
		answer, ok := answers[carry.Call]
		if method != wire.CallProvidersCarry.Name || !ok {
			return rawOf(wire.ProviderCarried{})
		}
		mu.Lock()
		*asked = append(*asked, carry.Call+" "+string(carry.Options))
		mu.Unlock()
		return rawOf(wire.ProviderCarried{Result: rawOf(answer)})
	}
}

func (h *harness) googleRead(params map[string]any) (wire.ProviderDiscovered, error) {
	params["preset"] = GooglePreset
	out, err := h.call(MethodProvidersDiscover, params)
	if err != nil {
		return wire.ProviderDiscovered{}, err
	}
	return out.(wire.ProviderDiscovered), nil
}

func TestAGoogleProvidersProjectsArePagedWithACursorBoundToThePersonAndTheProvider(t *testing.T) {
	h := newHarness(t)
	id := addGoogle(h)
	var asked []string
	gceReadCarrier(h, map[string]any{"gcp_projects": map[string]any{
		"projects": []any{map[string]any{"id": "p", "name": "P", "number": "12"}, map[string]any{"name": "no id"}},
		"next":     "1:tok"}}, &asked)
	first, err := h.googleRead(map[string]any{"provider": id, "read": ReadProjects})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Projects) != 1 || first.Projects[0].ID != "p" || deref(first.Projects[0].Number) != "12" ||
		deref(first.Provider) != wire.ProviderID(id) || deref(first.Machine) != carrier || first.Check != nil {
		t.Fatalf("%+v", first)
	}
	cursor := deref(first.NextCursor)
	if cursor == "" || strings.Contains(cursor, "tok") {
		t.Fatalf("the carrier's cursor is wrapped: %q", cursor)
	}
	gceReadCarrier(h, map[string]any{"gcp_projects": map[string]any{"projects": []any{}, "more": true}}, &asked)
	second, err := h.googleRead(map[string]any{"provider": id, "read": ReadProjects, "cursor": cursor})
	if err != nil {
		t.Fatal(err)
	}
	if second.Projects == nil || len(second.Projects) != 0 || second.NextCursor != nil || !deref(second.More) {
		t.Errorf("an empty page is a page, and past 200 says more: %+v", second)
	}
	if len(asked) != 2 || asked[0] != "gcp_projects {}" || asked[1] != `gcp_projects {"cursor":"1:tok"}` {
		t.Errorf("%q", asked)
	}
	other := string(h.must(MethodProvidersAdd, map[string]any{"name": "Google 2", "kind": "commands", "commands": gcpCommands("q"),
		"secrets": map[string]string{"GOOGLE_SERVICE_ACCOUNT_KEY": googleKey}}).(ProviderSummary).ID)
	if _, err := h.googleRead(map[string]any{"provider": other, "read": ReadProjects, "cursor": cursor}); err == nil ||
		!strings.Contains(err.Error(), "not one of this provider’s") {
		t.Errorf("another provider's cursor: %v", err)
	}
	if gceBind("a", id) == gceBind("b", id) {
		t.Error("the cursor is bound to the person")
	}
	stale := gceCursor{Bind: gceBind(h.caller.Person, id), Next: "1:tok", Until: 1}
	if _, err := h.googleRead(map[string]any{"provider": id, "read": ReadProjects, "cursor": stale.encode()}); err == nil ||
		!strings.Contains(err.Error(), "10 minutes") {
		t.Errorf("a stale cursor: %v", err)
	}
	if len(asked) != 2 {
		t.Errorf("a refused cursor asks nothing: %q", asked)
	}
}

func TestAGoogleProvidersCheckSaysTheAdminsAction(t *testing.T) {
	h := newHarness(t)
	id := addGoogle(h)
	var asked []string
	gceReadCarrier(h, map[string]any{"gcp_check": map[string]any{"project": "p", "state": "api_disabled", "createProven": false,
		"reason": "Compute Engine is not turned on in “p”.", "action": "Turn It On in Google Cloud, then Check Again.",
		"page": "https://console.cloud.google.com/apis/library/compute.googleapis.com?project=p", "message": "Please turn on"}}, &asked)
	out, err := h.googleRead(map[string]any{"provider": id, "read": ReadCheck})
	if err != nil {
		t.Fatal(err)
	}
	c := out.Check
	if c == nil || c.Project != "p" || c.State != StateAPIDisabled || c.CreateProven || !strings.HasPrefix(deref(c.Page), "https://console.cloud.google.com/") ||
		deref(c.Message) != "Please turn on" || out.Projects != nil {
		t.Fatalf("%+v", out)
	}
	if len(asked) != 1 || asked[0] != "gcp_check {}" {
		t.Errorf("%q", asked)
	}
}

func TestAGoogleProvidersReadIsRefusedWhenItCannotBeAsked(t *testing.T) {
	h := newHarness(t)
	id := addGoogle(h)
	coder := h.add()
	var asked []string
	gceReadCarrier(h, map[string]any{"gcp_check": map[string]any{"project": "p", "state": "connected"}}, &asked)
	for _, c := range []struct {
		params map[string]any
		said   string
	}{
		{map[string]any{"provider": id}, "projects or check"},
		{map[string]any{"provider": id, "read": "zones"}, ""},
		{map[string]any{"provider": coder, "read": ReadCheck}, "isn’t a Google Compute Engine provider"},
		{map[string]any{"provider": "nope", "read": ReadCheck}, "no such provider"},
	} {
		if _, err := h.googleRead(c.params); err == nil || !strings.Contains(err.Error(), c.said) {
			t.Errorf("%v: %v", c.params, err)
		}
	}
	if _, err := h.call(MethodProvidersDiscover, map[string]any{"preset": "coder-api", "provider": id, "read": ReadCheck}); err == nil {
		t.Error("only gcp-compute-api reads a provider")
	}
	// A carrier too old to read them says to update it.
	h.router.mu.Lock()
	if h.router.lacks == nil {
		h.router.lacks = map[string]bool{}
	}
	h.router.lacks[carrier+" "+wire.CapProvidersCarry15] = true
	h.router.mu.Unlock()
	if _, err := h.googleRead(map[string]any{"provider": id, "read": ReadCheck}); err == nil || !strings.Contains(err.Error(), "update Dragon Rider") {
		t.Errorf("%v", err)
	}
	if len(asked) != 0 {
		t.Errorf("%q", asked)
	}
}
