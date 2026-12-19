package mcpcatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/skillcatalog"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// PersonalFile is <home>/.agents/mcp.json; FolderFile is <folder>/.agents/mcp.json.
func PersonalFile(home string) string { return filepath.Join(home, ".agents", "mcp.json") }
func FolderFile(folder string) string { return filepath.Join(folder, ".agents", "mcp.json") }

// FileProblem is an mcp.json that is there and cannot be taken as it is.
type FileProblem struct{ Message string }

func (p FileProblem) Error() string { return p.Message }

// LoadFile is mcp.json in its own order, or an empty one where there is none. One that is
// there and does not read is refused, never taken as empty: the next write would drop every
// hand-written server.
func LoadFile(path string) (skillcatalog.Value, error) {
	empty := skillcatalog.Object(skillcatalog.Pair{Key: "mcpServers", Value: skillcatalog.Object()})
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		if b, err = os.ReadFile(path); err != nil {
			return skillcatalog.Value{}, FileProblem{"mcp.json could not be read."}
		}
	}
	if strings.TrimSpace(string(b)) == "" {
		return empty, nil
	}
	root, err := skillcatalog.Parse(b)
	if err != nil || root.Kind != 'o' {
		return skillcatalog.Value{}, FileProblem{"mcp.json is not valid JSON."}
	}
	if servers, ok := root.Get("mcpServers"); ok && servers.Kind != 'o' {
		return skillcatalog.Value{}, FileProblem{"\"mcpServers\" in mcp.json should be an object, one entry per server."}
	}
	return root, nil
}

// Entry is one server's entry, if it is there.
func Entry(path, name string) (skillcatalog.Value, bool, error) {
	root, err := LoadFile(path)
	if err != nil {
		return skillcatalog.Value{}, false, err
	}
	servers, _ := root.Get("mcpServers")
	e, ok := servers.Get(name)
	return e, ok, nil
}

// Upsert puts name under mcpServers, in its place or at the end.
func Upsert(path, name string, entry skillcatalog.Value) error { //nolint:gocritic // hugeParam: exported, and internal/agentsd (#9334's lane) calls it with values
	root, err := LoadFile(path)
	if err != nil {
		return err
	}
	servers, ok := root.Get("mcpServers")
	if !ok {
		servers = skillcatalog.Object()
	}
	servers.Set(name, entry)
	root.Set("mcpServers", servers)
	return write(&root, path)
}

// Remove takes name out.
func Remove(path, name string) error {
	root, err := LoadFile(path)
	if err != nil {
		return err
	}
	servers, ok := root.Get("mcpServers")
	if !ok {
		return nil
	}
	servers.Remove(name)
	root.Set("mcpServers", servers)
	return write(&root, path)
}

// MostBytes is the largest mcp.json the app writes. A file that is larger already can shrink.
const MostBytes = 1 << 20

// WriteError is what a person is told of an mcp.json that was not written.
func WriteError(path string, err error) *Error {
	if errors.Is(err, store.ErrLimit) {
		return Failed(err.Error())
	}
	return Unreadable(path)
}

// write is whole and renamed over the old one, keeping the file's own permissions.
func write(root *skillcatalog.Value, path string) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	b := []byte(root.Stringified() + "\n")
	if len(b) > MostBytes {
		if info, err := os.Stat(path); err != nil || int64(len(b)) > info.Size() {
			return fmt.Errorf("%s: %d bytes, at most %d: %w", path, len(b), MostBytes, store.ErrLimit)
		}
	}
	// store-bounds: kind=key-value; size=1MiB a file; count=1; age=until-deleted; applied=on write (refused)
	return store.WriteAtomically(path, b, mode)
}

// Sidecar is catalog-mcp.json in the daemon's root: which servers the app added, from the
// registry or by hand.
type Sidecar struct {
	Version int               `json:"version"`
	Servers map[string]Record `json:"servers"`
}

type Record struct {
	RegistryName string    `json:"registryName"`
	Version      string    `json:"version"`
	Run          string    `json:"run"`
	AddedAt      time.Time `json:"addedAt"`
	ByHand       *bool     `json:"byHand,omitempty"`
	// GoneSince is when the hourly sweep first found the server not in its mcp.json.
	GoneSince *time.Time `json:"goneSince,omitempty"`
}

// Key is personal/<name>, or <folder>/<name>.
func Key(d wire.SkillDestination, name string) string { return skillcatalog.SidecarKey(d, name) }

// LoadSidecar reads it; one that does not decode is set aside and this starts empty.
func LoadSidecar(path string) Sidecar {
	empty := Sidecar{Version: 1, Servers: map[string]Record{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return empty
	}
	var s Sidecar
	if json.Unmarshal(b, &s) != nil {
		aside := fmt.Sprintf("%s.unreadable-%d", path, time.Now().Unix())
		if err := os.Rename(path, aside); err != nil {
			log.Printf("%s: could not set it aside: %v", filepath.Base(path), err)
		}
		store.TrimSetAsides(path)
		log.Printf("%s: unreadable; kept as %s; servers added from the registry show as written by hand",
			filepath.Base(path), filepath.Base(aside))
		return empty
	}
	if s.Servers == nil {
		s.Servers = map[string]Record{}
	}
	return s
}

// UpdateSidecar changes the records and writes the file, if they changed.
func UpdateSidecar(path string, change func(map[string]Record)) error {
	skillcatalog.SidecarMu.Lock()
	defer skillcatalog.SidecarMu.Unlock()
	s := LoadSidecar(path)
	if changed, err := skillcatalog.ChangeRecords(s.Servers, change); !changed || err != nil {
		return err
	}
	return s.save(path)
}

func (s Sidecar) save(path string) error {
	for k, r := range s.Servers {
		r.AddedAt = r.AddedAt.UTC().Truncate(time.Second)
		s.Servers[k] = r
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=2000; size=8KiB a server; age=until-deleted; applied=on write (refused), and hourly sweep
	return store.WriteAtomically(path, b, 0o644)
}
