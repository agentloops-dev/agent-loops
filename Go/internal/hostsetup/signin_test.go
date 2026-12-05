package hostsetup

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestOpenCodeSetupSkipsSignIn(t *testing.T) {
	o, l := options(t)
	o.Runtimes = []string{"opencode"}
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	rep, err := NewReporter(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Call: func(method string, _ any) (json.RawMessage, error) {
		t.Fatalf("OpenCode setup tried to check sign-in through %s", method)
		return nil, nil
	}}
	if err := SignIn(signInContext(t), o, d, rep, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	r := lastOf(reports(t, l), wire.MachineSetupStepIDSignIn)
	if r == nil || r.State != wire.MachineSetupStateDone {
		t.Fatalf("expected setup to skip sign-in: %+v", r)
	}
}

func TestOpenCodeSmokeModelUsesOnlyOpenCode(t *testing.T) {
	options := []wire.ConfigOption{{ID: "model", Type: "select", Options: wire.JSONValue(`[
		{"value":"openai/codex-mini","name":"Codex Mini"},
		{"value":"opencode/model","name":"OpenCode Model"}
	]`)}}
	if model := OpenCodeSmokeModel(options); model == nil || *model != "opencode/model" {
		t.Fatalf("expected an OpenCode model, got %v", model)
	}
}
