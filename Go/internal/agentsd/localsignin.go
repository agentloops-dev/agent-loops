package agentsd

import (
	"os"
	"path/filepath"
)

func ownCodexSignIn() bool {
	if os.Getenv("OPENAI_API_KEY") != "" {
		return true
	}
	home, _ := os.UserHomeDir()
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	return codexSignInIn(codexHome)
}

func codexSignInIn(codexHome string) bool {
	_, err := os.Stat(filepath.Join(codexHome, "auth.json")) //nolint:gosec // G703: the host operator sets CODEX_HOME.
	return err == nil
}

// ownCodexSignIn reads this server's sign-in from the daemon-owned home. The Mac keeps its
// own Codex home, and added accounts have their own folders.
func (d *Daemon) ownCodexSignIn() bool {
	if os.Getenv("OPENAI_API_KEY") != "" || macToolsHome != "" || d.Store == nil {
		return ownCodexSignIn()
	}
	return codexSignInIn(filepath.Join(d.Store.Loc.Root, "runtimes", "codex", "home"))
}

func (d *Daemon) ensureCodexHome() (string, error) {
	if d.Store == nil {
		return os.Getenv("CODEX_HOME"), nil
	}
	home := filepath.Join(d.Store.Loc.Root, "runtimes", "codex", "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(home, 0o700); err != nil { //nolint:gosec // G302: a folder needs its x bit; 0700 is owner only
		return "", err
	}
	return home, nil
}

// signedIn says whether this machine has Claude's own sign-in.
func ownClaudeSignIn() bool {
	if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" || os.Getenv("ANTHROPIC_API_KEY") != "" {
		return true
	}
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, ".claude", ".credentials.json")); err == nil {
		return true
	}
	return false
}

// SetJoinedControl marks this host as enrolled in a control plane.
func (d *Daemon) SetJoinedControl() { d.joinedControl.Store(true) }
