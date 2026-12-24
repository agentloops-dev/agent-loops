package agentsd

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ready-made workflows (#1342, #1633) are copied to the person's workflow folder once, from
// the copy of agentloops-dev/dotagents that dotagents.go fetched (#5091). After that, the files
// belong to the person, except that a copy the person did not edit takes a newer ready-made
// version (#4048), which waits for the person's approval as any changed workflow does.

// pushesToForge is whether a folder's git config names a GitHub or GitLab remote: github.com,
// or a host with gitlab in its name. It reads the config, never runs git: the scan that asks
// runs often.
func pushesToForge(folder string) bool {
	gitDir := filepath.Join(folder, ".git")
	if fi, err := os.Stat(gitDir); err != nil {
		return false
	} else if !fi.IsDir() {
		// A worktree: .git says where its git folder is, and that says where the shared one is.
		b, err := os.ReadFile(gitDir)
		line, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
		if err != nil || !ok {
			return false
		}
		if !filepath.IsAbs(line) {
			line = filepath.Join(folder, line)
		}
		gitDir = line
		if c, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
			common := strings.TrimSpace(string(c))
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitDir, common)
			}
			gitDir = common
		}
	}
	b, err := os.ReadFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == "url" &&
			(strings.Contains(strings.TrimSpace(v), "github.com") || strings.Contains(strings.ToLower(v), "gitlab")) {
			return true
		}
	}
	return false
}

// The ready-made state files in ~/.agents/settings (#7349): removed-workflows.json,
// ready-made-updated.json, ready-made-workflows.json, ready-made-kept.json and
// ready-made-skills.json, each a set of ids or a value by id. An id stays after its item goes
// from the catalogue, so each file is bounded: readyMadeIDsMost ids of readyMadeIDMost bytes. A
// new id past either is not kept, with a log line, and the file stays as it was.
const (
	readyMadeIDsMost = 1000
	readyMadeIDMost  = 256
)

// keepsReadyMadeID says whether a state file that holds n ids, none of them id, can take id.
func keepsReadyMadeID(file, id string, n int) error {
	if len(id) <= readyMadeIDMost && n < readyMadeIDsMost {
		return nil
	}
	err := fmt.Errorf("%s keeps %d ready-made ids of %d bytes at most: %w", filepath.Base(file), readyMadeIDsMost, readyMadeIDMost, store.ErrLimit)
	log.Printf("workflows: a ready-made id of %d bytes is not kept: %v", len(id), err)
	return err
}

// removedReadyMadePath keeps the IDs of built-in workflows that the person deleted.
func removedReadyMadePath(home string) string {
	return filepath.Join(home, ".agents", "settings", "removed-workflows.json")
}

func markReadyMadeRemoved(home, id string) error {
	if !loadReadyMade(home).has(id) {
		return nil
	}
	path := removedReadyMadePath(home)
	ids := make([]string, 0, 1)
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &ids)
	}
	for _, existing := range ids {
		if existing == id {
			return nil
		}
	}
	if err := keepsReadyMadeID(path, id, len(ids)); err != nil {
		return err
	}
	ids = append(ids, id)
	sort.Strings(ids)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=1_000; size=256B an id; age=until-deleted; applied=on write (one more is refused) (#7349)
	return store.WriteAtomically(path, data, 0o600)
}

// updatedReadyMadePath keeps when the daemon last wrote a newer version over each unedited
// copy, by id, so its row and page can say so (#4071). Only the last readyMadeUpdatedFor is
// read, so an older one goes at the next write (#7349).
func updatedReadyMadePath(home string) string {
	return filepath.Join(home, ".agents", "settings", "ready-made-updated.json")
}

func markReadyMadeUpdated(home, id string, at time.Time) {
	updated := map[string]wire.Date{}
	if data, err := os.ReadFile(updatedReadyMadePath(home)); err == nil {
		_ = json.Unmarshal(data, &updated)
	}
	for was, when := range updated {
		if at.Sub(when.Time()) >= readyMadeUpdatedFor {
			delete(updated, was)
		}
	}
	if _, had := updated[id]; !had && keepsReadyMadeID(updatedReadyMadePath(home), id, len(updated)) != nil {
		return
	}
	updated[id] = wire.DateOf(at)
	if data, err := json.Marshal(updated); err == nil {
		// store-bounds: kind=key-value; count=1_000; size=256B an id; age=7d; applied=on write (one more is refused) (#7349)
		_ = store.WriteAtomically(updatedReadyMadePath(home), data, 0o600)
	}
}

// readyMadeUpdatedFor is how long a copy's row says the daemon updated it.
const readyMadeUpdatedFor = 7 * 24 * time.Hour

// madeReadyMadePath keeps the readyMadeDigest of each copy the daemon made, by id.
func madeReadyMadePath(home string) string {
	return filepath.Join(home, ".agents", "settings", "ready-made-workflows.json")
}

func madeReadyMade(home string) map[string]string {
	made := map[string]string{}
	if data, err := os.ReadFile(madeReadyMadePath(home)); err == nil {
		_ = json.Unmarshal(data, &made)
	}
	return made
}

func markReadyMadeMade(home, id, digest string) {
	made := madeReadyMade(home)
	if made[id] == digest {
		return
	}
	if _, had := made[id]; !had && keepsReadyMadeID(madeReadyMadePath(home), id, len(made)) != nil {
		return
	}
	made[id] = digest
	data, err := json.Marshal(made)
	if err == nil && os.MkdirAll(filepath.Dir(madeReadyMadePath(home)), 0o755) == nil {
		// store-bounds: kind=key-value; count=1_000; size=256B an id; age=until-deleted; applied=on write (one more is refused) (#7349)
		_ = store.WriteAtomically(madeReadyMadePath(home), data, 0o600)
	}
}
