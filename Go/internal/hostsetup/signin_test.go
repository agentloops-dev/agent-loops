package hostsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestOpenCodeSetupWaitsForChatGPTSubscription(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"opencode"}
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	binary := "/tools/OpenCode's copy/opencode"
	status := []wire.RuntimeStatus{{
		Runtime:      wire.Runtime{ID: "opencode", Name: "OpenCode"},
		Availability: wire.RuntimeAvailability{Available: &wire.RuntimeAvailabilityAvailable{Path: binary}},
	}}
	auth := filepath.Join(OpenCodeDataHome(l.Root), "opencode", "auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		t.Fatal(err)
	}
	var waitingPolls int
	d := Deps{Poll: time.Millisecond, KeyWait: time.Millisecond, Call: func(method string, _ any) (json.RawMessage, error) {
		if method != wire.CallRuntimesList.Name {
			t.Fatalf("unexpected call %s", method)
		}
		r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
		if r != nil && r.State == wire.MachineSetupStateNeedsYou {
			if r.Detail == nil || !strings.Contains(*r.Detail, openCodeLoginCommand(l.Root, binary)) ||
				!strings.Contains(*r.Detail, "ChatGPT Pro/Plus (headless)") {
				t.Fatalf("missing OpenCode sign-in instructions: %+v", r)
			}
			waitingPolls++
			switch waitingPolls {
			case 1:
				// A blank machine prompts. An API key must leave it waiting.
				if err := os.WriteFile(auth, []byte(`{"openai":{"type":"api","key":"synthetic"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
			case 2:
				if err := os.WriteFile(auth, []byte(`{"openai":{"type":"oauth","access":"synthetic","refresh":"synthetic","expires":1}}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		return json.Marshal(status)
	}}
	if err := SignIn(signInContext(t), o, d, rep, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
	if waitingPolls != 2 || r == nil || r.State != wire.MachineSetupStateDone ||
		r.Detail == nil || !strings.Contains(*r.Detail, "Choose an OpenAI model") {
		t.Fatalf("expected setup to finish after subscription sign-in: %+v", r)
	}
}

func TestOpenCodeSmokeModelUsesOnlyOpenAI(t *testing.T) {
	options := []wire.ConfigOption{{ID: "model", Type: "select", Options: wire.JSONValue(`[
		{"value":"openrouter/mini","name":"Mini"},
		{"value":"openai/codex","name":"Codex"}
	]`)}}
	if model := smokeModel(options, "openai"); model == nil || *model != "openai/codex" {
		t.Fatalf("expected OpenAI model, got %v", model)
	}
	if model := smokeModel(options, "missing"); model != nil {
		t.Fatalf("expected no model, got %q", *model)
	}
}
