// Package modelprices is the price table that gives a turn an estimated cost when its runtime
// reports tokens and no price (#5524): Codex, OpenCode and Copilot.
//
// prices.json is made by scripts/model-prices.py from LiteLLM's
// model_prices_and_context_window.json (MIT, Copyright (c) 2023 Berri AI) at a pinned commit,
// trimmed to the chat models of the providers those runtimes use and four prices a model. A
// figure from it is a list price, not what the person paid, so Spend marks it Estimated.
package modelprices

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed prices.json
var pricesJSON []byte

// Price is one model's list price, in US dollars a million tokens.
type Price struct {
	Input      float64  `json:"input"`
	Output     float64  `json:"output"`
	CacheRead  *float64 `json:"cacheRead,omitempty"`
	CacheWrite *float64 `json:"cacheWrite,omitempty"`
}

type table struct {
	Models map[string]Price `json:"models"`
}

var models = sync.OnceValue(func() map[string]Price {
	var t table
	if err := json.Unmarshal(pricesJSON, &t); err != nil {
		// The file is embedded and checked by the tests: it cannot fail in a build.
		return map[string]Price{}
	}
	return t.Models
})

// Lookup is the price of a model as a runtime names it: "gpt-5-codex", "gpt-5-codex/high"
// (Codex's effort after a slash), "anthropic/claude-sonnet-4-5" (OpenCode's provider before
// it), "claude-sonnet-4.5" (Copilot's dot), "claude-sonnet-4-5-20250929" (a dated
// release) or "claude-sonnet-4-5[1m]". A name not in the table has no price.
func Lookup(model string) (Price, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	if i := strings.IndexByte(model, '['); i > 0 {
		model = model[:i]
	}
	if model == "" {
		return Price{}, false
	}
	t := models()
	parts := strings.Split(model, "/")
	for _, part := range parts {
		for _, name := range []string{part, strings.ReplaceAll(part, ".", "-")} {
			if p, ok := t[name]; ok {
				return p, true
			}
		}
	}
	// A longer name of a model the table has ("gpt-5-codex-latest", a date): its words
	// dropped from the end, keeping at least two.
	for _, part := range parts {
		for _, name := range []string{part, strings.ReplaceAll(part, ".", "-")} {
			words := strings.Split(name, "-")
			for n := len(words) - 1; n >= 2; n-- {
				if p, ok := t[strings.Join(words[:n], "-")]; ok {
					return p, true
				}
			}
		}
	}
	return Price{}, false
}

// USD is what the tokens cost at this price: fresh input, cache reads, cache writes and
// output (with thoughts). A cache price the table lacks is the input price.
func (p Price) USD(fresh, cacheRead, cacheWrite, output int64) float64 {
	read, write := p.Input, p.Input
	if p.CacheRead != nil {
		read = *p.CacheRead
	}
	if p.CacheWrite != nil {
		write = *p.CacheWrite
	}
	sum := float64(max(0, fresh))*p.Input + float64(max(0, cacheRead))*read +
		float64(max(0, cacheWrite))*write + float64(max(0, output))*p.Output
	return sum / 1_000_000
}
