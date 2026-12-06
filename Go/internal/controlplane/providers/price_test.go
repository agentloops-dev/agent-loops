package providers

import (
	"encoding/json"
	"testing"
)

// A workspace's structured list price is read whole, or not at all (#5525).
func TestAWorkspacesPriceIsReadWholeOrNotAtAll(t *testing.T) {
	item := func(price any) map[string]any {
		return map[string]any{"id": "d1", "name": "devbox", "price": price}
	}
	good := map[string]any{"amount": json.Number("0.03571"), "currency": "USD", "per": "hour", "while": "exists"}
	w := ContractMapping.Workspace(item(good))
	if w.Price == nil || *w.Price != (MachinePrice{Amount: 0.03571, Currency: "USD", Per: "hour", While: "exists"}) {
		t.Fatalf("%+v", w.Price)
	}
	for name, bad := range map[string]map[string]any{
		"no amount":     {"currency": "USD", "per": "hour", "while": "exists"},
		"zero":          {"amount": 0.0, "currency": "USD", "per": "hour", "while": "exists"},
		"negative":      {"amount": -1.0, "currency": "USD", "per": "hour", "while": "exists"},
		"text amount":   {"amount": "0.03", "currency": "USD", "per": "hour", "while": "exists"},
		"lower code":    {"amount": 1.0, "currency": "usd", "per": "hour", "while": "exists"},
		"long code":     {"amount": 1.0, "currency": "USDT", "per": "hour", "while": "exists"},
		"per day":       {"amount": 1.0, "currency": "USD", "per": "day", "while": "exists"},
		"while stopped": {"amount": 1.0, "currency": "USD", "per": "hour", "while": "stopped"},
	} {
		if w := ContractMapping.Workspace(item(bad)); w.Price != nil {
			t.Errorf("%s: %+v", name, w.Price)
		}
	}
	if w := ContractMapping.Workspace(item("$0.04/hour")); w.Price != nil {
		t.Errorf("text: %+v", w.Price)
	}
}

// A linked workspace with a price is metered, also when it is stopped: a droplet is billed
// while it exists (#5525).
func TestALinkedStoppedWorkspaceWithAPriceIsPriced(t *testing.T) {
	price := MachinePrice{Amount: 0.03571, Currency: "USD", Per: "hour", While: "exists"}
	h := newHarness(t, func(o *harnessOptions) {
		o.workspaces = []MachineInfo{{ID: "agents-devbox", Name: "agents-devbox", State: "stopped", Price: &price},
			{ID: "unlinked", Name: "unlinked", State: "running", Price: &price}}
	})
	h.link(h.add(), devbox, "agents-devbox")
	got := h.providers.Priced()
	if len(got) != 1 || got[0].Host != devbox || got[0].Workspace != "agents-devbox" || got[0].Running || got[0].Price != price {
		t.Fatalf("%+v", got)
	}
}
