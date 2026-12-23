package agentsd

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestCodexAllowanceScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, limitID, turn, prompt string
		wantOut                     bool
	}{
		{"premium", "premium", "quota-turn", "codex typed limit", false},
		{"sign-in", "codex", "quota-turn", "codex typed limit", true},
		{"earlier turn", "premium", "old-turn", "codex typed limit", true},
		// Codex ACP refuses the prompt with an error that carries the failure (#10229).
		{"sign-in as an error", "codex", "quota-turn", "codex typed limit as an error", true},
		{"premium as an error", "premium", "quota-turn", "codex typed limit as an error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeRuntimes(t)
			home := t.TempDir()
			testHooksOf(t).change(func(h *testHooks) {
				h.opts.runtimeEnv = append(h.opts.runtimeEnv, "CODEX_HOME="+home)
			})
			dir := filepath.Join(home, "sessions", "2026", "12", "01")
			must(t, os.MkdirAll(dir, 0o700))
			rollout := fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_started","turn_id":%q}}
{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":%q}}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":%q,"error":{"codex_error_info":"usage_limit_exceeded"}}}
`, tc.turn, tc.limitID, tc.turn)
			must(t, os.WriteFile(filepath.Join(dir, "rollout-test-fake-session.jsonl"), []byte(rollout), 0o600))
			d, c := start(t, t.TempDir())
			var id wire.UUID
			mustUnmarshal(t, c.call(t, 1, "agents/start", map[string]any{
				"runtimeID": "codex", "cwd": "file://" + t.TempDir(), "prompt": tc.prompt,
			}), &id)
			c.until(t, "stopped", ended(id, wire.AgentStateStopped))
			wantReason := wire.EndedReasonRuntimeError
			if tc.wantOut {
				wantReason = wire.EndedReasonAllowanceSpent
			}
			a := d.Store.Agent(id)
			if a.EndedReason == nil || *a.EndedReason != wantReason {
				t.Fatalf("ending = %v, want %s", a.EndedReason, wantReason)
			}
			_, notes := saidIn(d, id)
			if !strings.Contains(strings.Join(notes, "\n"), "Codex: You’ve hit your usage limit.") {
				t.Fatalf("missing runtime refusal: %v", notes)
			}
			allowance := d.runtimeAllowances()
			isOut := slices.ContainsFunc(allowance.Rows, func(row wire.RuntimeAllowancesRow) bool {
				return row.CredentialKey == ownKey("codex") && row.State.Status.Out != nil
			})
			if isOut != tc.wantOut {
				t.Fatalf("out = %t, want %t", isOut, tc.wantOut)
			}
		})
	}
}
