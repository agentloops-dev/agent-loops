package modelprices

import (
	"encoding/json"
	"math"
	"testing"
)

func TestTableReads(t *testing.T) {
	var tb table
	if err := json.Unmarshal(pricesJSON, &tb); err != nil {
		t.Fatalf("prices.json: %v", err)
	}
	if len(tb.Models) < 50 {
		t.Fatalf("prices.json has %d models, want the chat models of six providers", len(tb.Models))
	}
	for name, p := range tb.Models {
		if p.Input < 0 || p.Output < 0 || (p.Input == 0 && p.Output == 0) {
			t.Errorf("%s: %+v is not a price", name, p)
		}
	}
}

func TestLookupNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string // the table's name; "" for none
	}{
		{"gpt-5-codex", "gpt-5-codex"},
		{"gpt-5-codex/high", "gpt-5-codex"},
		{"GPT-5-Codex", "gpt-5-codex"},
		{"anthropic/claude-sonnet-4-5", "claude-sonnet-4-5"},
		{"claude-sonnet-4.5", "claude-sonnet-4-5"},
		{"claude-sonnet-4-5[1m]", "claude-sonnet-4-5"},
		{"openai/gpt-5-codex-preview-2099", "gpt-5-codex"},
		{"no-such-model", ""},
		{"", ""},
		{"default", ""},
	} {
		got, ok := Lookup(tc.name)
		if tc.want == "" {
			if ok {
				t.Errorf("Lookup(%q) = %+v, want no price", tc.name, got)
			}
			continue
		}
		want, wok := models()[tc.want]
		if !wok {
			t.Fatalf("the table has no %s", tc.want)
		}
		if !ok || got.Input != want.Input || got.Output != want.Output {
			t.Errorf("Lookup(%q) = %+v, %v; want %s's %+v", tc.name, got, ok, tc.want, want)
		}
	}
}

func TestUSD(t *testing.T) {
	read, write := 0.3, 3.75
	p := Price{Input: 3, Output: 15, CacheRead: &read, CacheWrite: &write}
	// 1M fresh in, 2M read, 0.1M written, 0.5M out: 3 + 0.6 + 0.375 + 7.5.
	if got := p.USD(1_000_000, 2_000_000, 100_000, 500_000); math.Abs(got-11.475) > 1e-9 {
		t.Errorf("USD = %v, want 11.475", got)
	}
	// No cache prices: cache tokens cost what input does.
	q := Price{Input: 1, Output: 2}
	if got := q.USD(0, 1_000_000, 1_000_000, 0); math.Abs(got-2) > 1e-9 {
		t.Errorf("USD = %v, want 2", got)
	}
	if got := q.USD(-5, 0, 0, 0); got != 0 {
		t.Errorf("negative tokens cost %v", got)
	}
}
