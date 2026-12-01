package providers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// groupStandIn is a provider whose Check says groups only once its carrier is updated.
type groupStandIn struct {
	*standIn
	mu     sync.Mutex
	groups bool
	checks int
}

func (g *groupStandIn) Check() (Checked, error) {
	checked, err := g.standIn.Check()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checks++
	if g.groups {
		checked.Capabilities = append(checked.Capabilities, "groups")
	}
	return checked, err
}

func (g *groupStandIn) GroupPage(tool, _, _ string) (json.RawMessage, error) {
	if tool != "groups_list" {
		return json.RawMessage(`{"members":[]}`), nil
	}
	return json.RawMessage(`{"groups":[{"id":"pool-1","name":"web","state":"active","desired":2}]}`), nil
}

// A provider kept before groups has no groups capability. Discovery checks it again by the
// same Check an update runs, keeps what it says, and lists the pools.
func TestGroupDiscoveryChecksAStaleProviderAgain(t *testing.T) {
	h := newHarness(t)
	provider := &groupStandIn{standIn: h.provider}
	h.providers.hooks.Connect = func(ProviderRecord, map[string]string) (Provider, error) { return provider, nil }
	id := h.add()
	if record, _ := h.providers.record(id); slices.Contains(record.Capabilities, "groups") {
		t.Fatal("the old carrier's provider said groups")
	}
	ctx := context.Background()
	if _, err := h.providers.ListGroups(ctx, "", wire.ProviderID(id), ""); err == nil ||
		!strings.Contains(err.Error(), "does not list machine groups") {
		t.Fatalf("a provider with no groups listed pools: %v", err)
	}
	provider.mu.Lock()
	provider.groups = true
	provider.mu.Unlock()
	page, err := h.providers.ListGroups(ctx, "", wire.ProviderID(id), "")
	if err != nil || len(page.Groups) != 1 || page.Groups[0].ID != "pool-1" || deref(page.Groups[0].Desired) != 2 {
		t.Fatalf("pools = %+v, %v", page, err)
	}
	record, _ := h.providers.record(id)
	if !slices.Contains(record.Capabilities, "groups") {
		t.Fatalf("capabilities kept = %v", record.Capabilities)
	}
	if summary := summaryOf(t, h, id); !slices.Contains(summary.Capabilities, "groups") {
		t.Fatalf("summary capabilities = %v", summary.Capabilities)
	}
	stored, err := h.store.Get(ctx, ProviderKey(id))
	must(t, err)
	if !strings.Contains(string(stored.Data), `"groups"`) {
		t.Fatalf("the store kept %s", stored.Data)
	}
	checks := provider.checks
	if _, err := h.providers.ListGroupMembers(ctx, "", wire.ProviderID(id), "pool-1", ""); err != nil {
		t.Fatal(err)
	}
	if provider.checks != checks {
		t.Fatal("a provider with groups was checked again")
	}
}

// A person who can no longer use the provider lists none of its pools.
func TestGroupCallsRefuseAPersonWhoCannotUseTheProvider(t *testing.T) {
	h := newHarness(t)
	provider := &groupStandIn{standIn: h.provider, groups: true}
	h.providers.hooks.Connect = func(ProviderRecord, map[string]string) (Provider, error) { return provider, nil }
	id := h.add()
	h.providers.hooks.IsAdmin = func(person string) bool { return person == "admin" }
	if _, err := h.providers.ListGroups(context.Background(), "someone", wire.ProviderID(id), ""); err == nil ||
		!strings.Contains(err.Error(), "can no longer use") {
		t.Fatalf("a person without the provider listed its pools: %v", err)
	}
	if _, err := h.providers.ListGroups(context.Background(), "admin", wire.ProviderID(id), ""); err != nil {
		t.Fatal(err)
	}
}
