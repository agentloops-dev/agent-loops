package agentsd

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachineSmokeUsesAutoOnThisHost(t *testing.T) {
	flaky.UnderLoad(t, "#8839")
	t.Parallel()
	for _, tc := range []struct {
		name        string
		unavailable bool
		want        []string
	}{
		{"first runtime unavailable", true, []string{"codex"}},
		{"first runtime exhausts allowance", false, []string{"claude", "codex"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkMachineSmoke(t, tc.unavailable, tc.want)
		})
	}
}

func checkMachineSmoke(t *testing.T, unavailable bool, want []string) {
	t.Helper()
	fakeRuntimes(t)
	testHooksOf(t).change(func(h *testHooks) {
		locate := h.opts.locate
		h.opts.locate = func(rt *runtimeDef) (string, []string, []string) {
			if unavailable && rt.ID == "claude" {
				return "", nil, nil
			}
			return locate(rt)
		}
		h.opts.attach = func(l acp.Launch) (acp.Attached, error) {
			if l.Name == "Claude" {
				l.Env = append(l.Env, "AGENTS_FAKE_SMOKE_SPENT=1")
			}
			return attachFakeRuntime(l)
		}
	})
	home := t.TempDir()
	layout := hostsetup.LayoutOf(home)
	d, _ := start(t, layout.Root)
	d.SettingsDir = t.TempDir()
	if _, err := d.setAutoSettings(wire.AutoSettings{Order: []string{"claude", "codex"},
		Excluded: []string{"cursor", "copilot", "grok", "opencode", "antigravity"}}); err != nil {
		t.Fatal(err)
	}
	rep, err := hostsetup.NewReporter(layout.Root)
	if err != nil {
		t.Fatal(err)
	}
	var ids []wire.UUID
	// Smoke waits on the session's state. Its bound only catches a hang: under load the
	// move from a spent runtime to the next one took more than 5 s (#8839).
	deps := hostsetup.Deps{Poll: time.Millisecond, SmokeWait: waitLimit(t), Call: func(method string, params any) (json.RawMessage, error) {
		raw, err := d.callOwn(method, params)
		if err == nil && method == wire.CallAgentsStart.Name {
			var id wire.UUID
			mustUnmarshal(t, raw, &id)
			ids = append(ids, id)
		}
		return raw, err
	}}
	if err := hostsetup.Smoke(t.Context(), hostsetup.Options{Home: home, Runtimes: []string{"claude", "codex"}}, deps, rep, t.Logf); err != nil {
		t.Fatal(err)
	}
	var picked []string
	for _, id := range ids {
		a := d.Store.Agent(id)
		if a == nil || a.Auto == nil || a.State != wire.AgentStateArchived {
			t.Fatalf("expected an archived Auto session, got %+v", a)
		}
		picked = append(picked, a.RuntimeID)
	}
	if !slices.Equal(picked, want) {
		t.Fatalf("Auto started %v, want %v", picked, want)
	}
	if _, err := os.Stat(hostsetup.ScratchProjectOf(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch project still exists: %v", err)
	}
}
