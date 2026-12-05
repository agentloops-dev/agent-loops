package agentsd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
)

// machineSettingPath is inside the daemon's data root. Each installation has its own
// root and keeps its identity in root-id.json.
func (d *Daemon) machineSettingPath(name string) string {
	return filepath.Join(d.Store.Loc.Root, "machine-settings", name)
}

// readMachineSetting imports only this root's entry from the old shared file. The caller
// holds the store's lock. The old files stay available for older builds and other roots.
func (d *Daemon) readMachineSetting(name, older string) (json.RawMessage, error) {
	path := d.machineSettingPath(name)
	b, err := readSettingObject(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return b, err
	}

	shared := filepath.Join(d.SettingsDir, name)
	var entries map[string]json.RawMessage
	raw, err := os.ReadFile(shared)
	if err == nil {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("%s could not be read: %w", shared, err)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	b = entries[d.Store.RootID]
	if b != nil {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(b, &object); err != nil || object == nil {
			return nil, fmt.Errorf("%s: the setting for this root must be a JSON object", shared)
		}
	} else if older != "" {
		b, err = readSettingObject(older)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if b == nil {
		return nil, nil
	}
	// store-bounds: not a store: migration copies the existing record unchanged; its store checks new writes.
	if err := store.WriteAtomically(path, b, 0o600); err != nil {
		return b, fmt.Errorf("copy %s into the machine data root: %w", name, err)
	}
	return b, nil
}

func readSettingObject(path string) (json.RawMessage, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, fmt.Errorf("%s: expected a JSON object", path)
	}
	return b, nil
}

// settingStamp tells a changed file from the one read before; the zero stamp is no file.
type settingStamp struct {
	at   time.Time
	size int64
}

func stampOf(path string) settingStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return settingStamp{}
	}
	return settingStamp{at: fi.ModTime(), size: fi.Size()}
}

// moveSetting moves old to file once, and says which of the two to use: old only when it could
// not be moved. A file that is there already wins, as one another machine wrote to a shared
// folder, and old is then kept as <old>.moved.
func moveSetting(old, file string) string {
	if old == "" {
		return file
	}
	b, err := os.ReadFile(old)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("settings: could not read %s: %v", old, err)
		}
		return file
	}
	_, err = os.Stat(file)
	switch {
	case err == nil:
		setMovedAside(old)
		return file
	case !errors.Is(err, fs.ErrNotExist):
		log.Printf("settings: could not move %s: %v", old, err)
		return old
	}
	// store-bounds: not a store: the file itself, in its new place; its own writes declare it
	if err := store.WriteAtomically(file, b, 0o600); err != nil {
		log.Printf("settings: could not move %s: %v", old, err)
		return old
	}
	if err := os.Remove(old); err != nil {
		log.Printf("settings: could not remove %s: %v", old, err)
	}
	log.Printf("settings: moved %s to %s", old, file)
	return file
}

// setMovedAside keeps a file that is not read any more as <old>.moved.
func setMovedAside(old string) {
	if err := os.Rename(old, old+".moved"); err != nil { //nolint:gosec // G703: a fixed name in the daemon's own data folder
		log.Printf("settings: could not set aside %s: %v", old, err) //nolint:gosec // G706: the same path
		return
	}
	log.Printf("settings: kept %s.moved; the one in the settings folder is used", old) //nolint:gosec // G706: the same path
}

// tooLarge refuses a record over the largest its store declares.
func tooLarge(name string, b []byte, most int) error {
	if len(b) <= most {
		return nil
	}
	return fmt.Errorf("%s: %d bytes, at most %d: %w", name, len(b), most, store.ErrLimit)
}
