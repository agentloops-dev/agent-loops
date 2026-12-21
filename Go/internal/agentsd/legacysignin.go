package agentsd

import (
	"errors"
	"log"
	"os"
)

// removeOldSignInFiles removes the files that older hosts used to share a sign-in.
func (d *Daemon) removeOldSignInFiles() {
	loc := d.Store.Loc
	removeOldFiles(loc.Root, []string{
		"runtimes/relays.json",
		"runtimes/model-relay-ca.pem",
		"runtimes/claude-relay-ca.pem",
		"runtimes/codex-relay-ca.pem",
		"runtimes/codex-relay-home/auth.json",
		"runtimes/codex-relay-home/config.toml",
		"relay/granted.json",
		"relay/ca.pem",
		"relay/ca-key.pem",
		"relay/relay-cert.pem",
		"relay/relay-key.pem",
	})
	removeOldFiles(loc.Logs, []string{"host-relay.log", "host-relay.previous.log"})
}

func removeOldFiles(dir string, paths []string) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("old sign-in files: %v", err)
		return
	}
	defer root.Close()
	for _, path := range paths {
		if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("old sign-in files: %v", err)
		}
	}
}
