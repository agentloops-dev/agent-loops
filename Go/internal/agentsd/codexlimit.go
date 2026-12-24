package agentsd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
)

const codexLimitTailBytes = 1 << 20

// Codex ACP reports a typed quota failure but drops the limit ID. Its local
// session record still pairs the provider's limit snapshot with the failed turn.
// Only a confirmed premium refusal changes the credential-wide fallback, and only while
// the sign-in's own codex window is not spent: Codex also reports a sign-in-wide refusal
// under the premium limit ID (#10482).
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
			return codexPremiumTurn(home, matches[0], turn) && !codexWindowSpent(home, time.Now())
		}
	}
	return false
}

func codexPremiumTurn(home, path, turn string) bool {
	tail := codexRolloutTail(home, path)
	if tail == nil {
		return false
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

// codexRolloutTail is the last codexLimitTailBytes of a rollout under home, from its first
// whole line; nil when it is not a regular file there or cannot be read.
func codexRolloutTail(home, path string) []byte {
	relative, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsLocal(relative) {
		return nil
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil
	}
	f, err := root.Open(relative)
	if err != nil {
		return nil
	}
	defer f.Close()
	size := min(info.Size(), codexLimitTailBytes)
	tail := make([]byte, size)
	if _, err := f.ReadAt(tail, info.Size()-size); err != nil {
		return nil
	}
	if size < info.Size() {
		_, tail, _ = bytes.Cut(tail, []byte("\n"))
	}
	return tail
}

// Bounds on the search for the sign-in's last codex window: Codex files rollouts by day,
// and its longest window is a week.
const (
	codexWindowDays  = 8
	codexWindowFiles = 20
)

// codexWindowSpent says whether the newest codex-limit report in the sign-in's recent
// rollouts has a window at 100% that resets after now (#10482). A new session's rollout
// has only the premium report of its refusal, so the sign-in's own window is in an
// earlier one.
func codexWindowSpent(home string, now time.Time) bool {
	days, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*"))
	if err != nil {
		return false
	}
	slices.Sort(days)
	slices.Reverse(days)
	read := 0
	for _, day := range days[:min(len(days), codexWindowDays)] {
		files, err := filepath.Glob(filepath.Join(day, "rollout-*.jsonl"))
		if err != nil {
			return false
		}
		// The names start with the time the rollout began.
		slices.Sort(files)
		slices.Reverse(files)
		for _, file := range files {
			if read == codexWindowFiles {
				return false
			}
			read++
			if spent, found := codexWindowIn(codexRolloutTail(home, file), now); found {
				return spent
			}
		}
	}
	return false
}

// codexWindowIn reads the last codex-limit report in a rollout's tail: found when there is
// one, spent when a window in it is at 100% and resets after now.
func codexWindowIn(tail []byte, now time.Time) (spent, found bool) {
	type window struct {
		UsedPercent float64 `json:"used_percent"`
		ResetsAt    int64   `json:"resets_at"`
	}
	for line := range bytes.Lines(tail) {
		if line[len(line)-1] != '\n' {
			break
		}
		var entry struct {
			Type    string
			Payload struct {
				Type       string
				RateLimits *struct {
					LimitID   string  `json:"limit_id"`
					Primary   *window `json:"primary"`
					Secondary *window `json:"secondary"`
				} `json:"rate_limits"`
			}
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" || entry.Payload.Type != "token_count" {
			continue
		}
		r := entry.Payload.RateLimits
		if r == nil || r.LimitID != "codex" {
			continue
		}
		found, spent = true, false
		for _, w := range []*window{r.Primary, r.Secondary} {
			if w != nil && w.UsedPercent >= 100 && w.ResetsAt > now.Unix() {
				spent = true
			}
		}
	}
	return spent, found
}
