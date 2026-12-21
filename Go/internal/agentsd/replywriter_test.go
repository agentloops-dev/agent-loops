package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestReplyWriterNamesModelAndEffort(t *testing.T) {
	cat := "model"
	eff := "thought_level"
	a := &wire.Agent{RuntimeID: "claude", AdvertisedOptions: []wire.ConfigOption{
		{ID: "model", Name: "Model", Type: "select", Category: &cat, CurrentValue: wire.JSONValue(`"opus"`),
			Options: wire.JSONValue(`[{"value":"opus","name":"Opus 5.5"}]`)},
		{ID: "effort", Name: "Effort", Type: "select", Category: &eff, CurrentValue: wire.JSONValue(`"high"`),
			Options: wire.JSONValue(`[{"value":"high","name":"high"}]`)},
	}}
	runtime, model, effort := replyWriter(a)
	if runtime != "claude" || model != "Opus 5.5" || effort != "high" {
		t.Fatalf("got %q %q %q", runtime, model, effort)
	}
	a.StartOptions.Values = map[string]wire.JSONValue{"model": wire.JSONValue(`"gone"`)}
	if _, model, _ = replyWriter(a); model != "gone" {
		t.Fatalf("an unknown value keeps its value, got %q", model)
	}
	if r, m, e := replyWriter(&wire.Agent{RuntimeID: "x"}); r != "x" || m != "" || e != "" {
		t.Fatalf("got %q %q %q", r, m, e)
	}
}
