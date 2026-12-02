package agentsd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
)

const codexLimitTailBytes = 1 << 20

// Codex ACP reports a typed quota failure but drops the limit ID. Its local
// session record still pairs the provider's limit snapshot with the failed turn.
// Only a confirmed premium refusal changes the credential-wide fallback.
func codexPremiumRefusal(s *acp.Session, failure *sessionFailure) bool {
	if failure == nil {
		return false
	}
	turn, suffix, ok := strings.Cut(failure.ID, ":")
	session := string(s.ID)
	if !ok || suffix != "error" || !sessionIDShape.MatchString(turn) || !sessionIDShape.MatchString(session) {
		return false
	}
	env := []string{"HOME=" + s.Getenv("HOME"), "CODEX_HOME=" + s.Getenv("CODEX_HOME")}
	home := envHome(env, "CODEX_HOME", ".codex")
	patterns := runtimeFilePatterns("codex", session, env)
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil || len(matches) > 1 {
			return false
		}
		if len(matches) == 1 {
			return codexPremiumTurn(home, matches[0], turn)
		}
	}
	return false
}

func codexPremiumTurn(home, path, turn string) bool {
	relative, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsLocal(relative) {
		return false
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	f, err := root.Open(relative)
	if err != nil {
		return false
	}
	defer f.Close()
	size := min(info.Size(), codexLimitTailBytes)
	tail := make([]byte, size)
	if _, err := f.ReadAt(tail, info.Size()-size); err != nil {
		return false
	}
	if size < info.Size() {
		_, tail, _ = bytes.Cut(tail, []byte("\n"))
	}
	limitID, premium := "", false
	for line := range bytes.Lines(tail) {
		if line[len(line)-1] != '\n' {
			break
		}
		var entry struct {
			Type    string
			Payload struct {
				Type       string
				TurnID     string `json:"turn_id"`
				RateLimits *struct {
					LimitID string `json:"limit_id"`
				} `json:"rate_limits"`
				Error struct {
					Code string `json:"codex_error_info"`
				}
			}
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" {
			continue
		}
		p := entry.Payload
		switch p.Type {
		case "task_started":
			limitID, premium = "", false
		case "token_count":
			if p.RateLimits != nil {
				limitID = p.RateLimits.LimitID
			}
		case "task_complete":
			premium = p.TurnID == turn && p.Error.Code == "usage_limit_exceeded" && limitID == "premium"
			limitID = ""
		}
	}
	return premium
}
