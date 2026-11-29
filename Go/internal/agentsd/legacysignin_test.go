package agentsd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeRemovesOldSignInFiles(t *testing.T) {
	root := t.TempDir()
	oldFiles := []string{"runtimes/relays.json", "runtimes/codex-relay-home/auth.json", "relay/granted.json"}
	ownSignIn := filepath.Join(root, "runtimes", "codex", "home", "auth.json")
	for _, path := range oldFiles {
		file := filepath.Join(root, path)
		must(t, os.MkdirAll(filepath.Dir(file), 0o700))
		must(t, os.WriteFile(file, []byte("old sign-in"), 0o600))
	}
	must(t, os.MkdirAll(filepath.Dir(ownSignIn), 0o700))
	must(t, os.WriteFile(ownSignIn, []byte("own sign-in"), 0o600))

	d, _ := start(t, root)
	defer d.Shutdown()

	for _, path := range oldFiles {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatalf("%s: want file removed, got %v", path, err)
		}
	}
	data, err := os.ReadFile(ownSignIn)
	must(t, err)
	if string(data) != "own sign-in" {
		t.Fatal("the server's own sign-in changed")
	}
}
