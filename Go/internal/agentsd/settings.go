package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/yamlnode"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What the window reads of the person's settings on this host, as the Swift host keeps
// them: display preferences (display.json) and each runtime's last mode (modes.json) in
// the settings folder, each new agent's options as last seen (option-cache.json, in the
// cache).

// The bounds of the settings here (#7189). They are the person's own, so one over is refused, with
// the earlier value intact; one that is over it already can be changed to one no larger.
const (
	displayMostBytes  = 256 << 10 // display.json
	displayValueMost  = 64 << 10  // one setting in it, its key and its value
	displayMostValues = 1000
	settingMostBytes  = 64 << 10 // modes.json, or a file of writeSetting
	personMostBytes   = 4 << 10
)

// settingFits refuses b as the file at path when it is over most bytes and larger than the one
// there.
func settingFits(path string, b []byte, most int) error {
	err := tooLarge(filepath.Base(path), b, most)
	if err == nil {
		return nil
	}
	if info, statErr := os.Stat(path); statErr == nil && int64(len(b)) <= info.Size() {
		return nil
	}
	return err
}

// writeDisplay writes display.json, within its bounds.
func (d *Daemon) writeDisplay(m map[string]wire.JSONValue) error {
	b, err := storeJSON(m)
	if err != nil {
		return err
	}
	if err := settingFits(d.displayFile(), b, displayMostBytes); err != nil {
		return err
	}
	if err := os.MkdirAll(d.SettingsDir, 0o700); err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=1000; size=256KiB in all, 64KiB a setting; age=until-deleted; applied=on write (refused)
	return store.WriteAtomically(d.displayFile(), b, 0o600)
}

// displayFits refuses a change that makes a setting over its largest size, or one more than the
// count.
func displayFits(m, change map[string]wire.JSONValue, count int) error {
	for k := range change {
		if size := len(k) + len(m[k]); size > displayValueMost {
			return fmt.Errorf("a setting of %d bytes, at most %d: %w", size, displayValueMost, store.ErrLimit)
		}
	}
	if len(m) > displayMostValues && len(m) > count {
		return fmt.Errorf("%d settings, at most %d: %w", len(m), displayMostValues, store.ErrLimit)
	}
	return nil
}

type settingsState struct {
	settingsMu  sync.Mutex
	seenDisplay map[string]wire.JSONValue
}

func (d *Daemon) displayFile() string { return filepath.Join(d.SettingsDir, "display.json") }
func (d *Daemon) modesFile() string   { return filepath.Join(d.SettingsDir, "modes.json") }

// readJSONMap reads a map of JSON values, {} when it is missing; a file that will not read
// is set aside as <name>.corrupt-<time>, as DisplayPreferencesStore.load does.
func readJSONMap(path string) map[string]wire.JSONValue {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]wire.JSONValue{}
	}
	var m map[string]wire.JSONValue
	if json.Unmarshal(b, &m) != nil || m == nil {
		if err := os.Rename(path, fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())); err != nil {
			log.Printf("settings: could not set the unreadable %s aside: %v", filepath.Base(path), err)
		}
		store.TrimSetAsides(path)
		return map[string]wire.JSONValue{}
	}
	return m
}

// storeJSON is StoreCoding.encoder's: sorted keys, slashes as they are, not pretty.
func storeJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return diskjson.Compact(b)
}

func (d *Daemon) preferences() map[string]wire.JSONValue {
	d.settingsMu.Lock()
	defer d.settingsMu.Unlock()
	return readJSONMap(d.displayFile())
}

// setPreferences merges: each key takes its new value, and null takes the key away.
func (d *Daemon) setPreferences(change map[string]wire.JSONValue) (map[string]wire.JSONValue, error) {
	d.settingsMu.Lock()
	m := readJSONMap(d.displayFile())
	count := len(m)
	for k, v := range change {
		if len(v) == 0 || string(v) == "null" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	err := displayFits(m, change, count)
	if err == nil {
		err = d.writeDisplay(m)
	}
	tell := false
	if err == nil {
		tell = !reflect.DeepEqual(normalized(m), normalized(d.seenDisplay))
		d.seenDisplay = m
	}
	d.settingsMu.Unlock()
	if err != nil {
		return nil, &Error{Code: wire.FailureCouldNotSave, Message: "The display settings could not be saved: " + err.Error()}
	}
	if tell {
		Broadcast(d, wire.NotifyPreferencesChanged, m)
	}
	return m, nil
}

func normalized(m map[string]wire.JSONValue) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = value(v)
	}
	return out
}

// modes is ModeStore.remembered: each runtime's mode, from {"mode", "chosenAt"} entries.
func (d *Daemon) modes() map[string]wire.JSONValue {
	out := map[string]wire.JSONValue{}
	for runtime, raw := range readJSONMap(d.modesFile()) {
		var e struct {
			Mode wire.JSONValue `json:"mode"`
		}
		if json.Unmarshal(raw, &e) == nil && len(e.Mode) > 0 {
			out[runtime] = e.Mode
		}
	}
	return out
}

// modeOption is ModeMemory.modeOption: the first select in the mode category, else the
// one called mode.
func modeOption(options []wire.ConfigOption) *wire.ConfigOption {
	for _, o := range options {
		if o.Type == "select" && o.Category != nil && *o.Category == "mode" {
			return &o
		}
	}
	for _, o := range options {
		if o.ID == "mode" {
			return &o
		}
	}
	return nil
}

// rememberMode keeps the runtime's mode when the option set is its mode, and says
// modes/changed (DaemonCore.rememberMode).
func (d *Daemon) rememberMode(runtimeID, optionID string, v wire.JSONValue, options []wire.ConfigOption) {
	mo := modeOption(options)
	if mo == nil || mo.ID != optionID {
		return
	}
	d.settingsMu.Lock()
	all := readJSONMap(d.modesFile())
	var old struct {
		Mode wire.JSONValue `json:"mode"`
	}
	// No mode yet, or one not readable, is none: the new one is written.
	_ = json.Unmarshal(all[runtimeID], &old)
	if reflect.DeepEqual(value(old.Mode), value(v)) {
		d.settingsMu.Unlock()
		return
	}
	entry, _ := json.Marshal(map[string]any{"mode": v, "chosenAt": diskjson.FormatDate(now())})
	all[runtimeID] = entry
	b, err := storeJSON(all)
	if err == nil {
		err = settingFits(d.modesFile(), b, settingMostBytes)
	}
	if err == nil {
		if err = os.MkdirAll(d.SettingsDir, 0o700); err == nil {
			// store-bounds: kind=key-value; count=1; size=64KiB; age=until-deleted; applied=on write (refused)
			err = store.WriteAtomically(d.modesFile(), b, 0o600)
		}
	}
	d.settingsMu.Unlock()
	if err != nil {
		log.Printf("settings: the mode of %s was not remembered: %v", runtimeID, err)
		return
	}
	Broadcast(d, wire.NotifyModesChanged, d.modes())
}

// rememberedOptions is OptionCache: the options a runtime last showed for a folder.
func (d *Daemon) rememberedOptions(r wire.RememberedOptionsRequest) []wire.ConfigOption {
	b, err := os.ReadFile(filepath.Join(d.Store.Loc.Cache, "option-cache.json"))
	if err != nil {
		return []wire.ConfigOption{}
	}
	var cache map[string]struct {
		Options  []wire.ConfigOption `json:"options"`
		Commands []json.RawMessage   `json:"commands"`
	}
	if json.Unmarshal(b, &cache) != nil {
		return []wire.ConfigOption{}
	}
	e, ok := cache[r.RuntimeID+"\t"+filepath.Clean(store.FolderPath(r.Cwd))+"\t"]
	if !ok || (len(e.Options) == 0 && len(e.Commands) == 0) || e.Options == nil {
		return []wire.ConfigOption{}
	}
	return e.Options
}

// regularFileBytes is WorkflowFile.bytes: a regular file with one link, never followed.
func regularFileBytes(path string) ([]byte, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || links(fi) != 1 {
		return nil, false
	}
	b, err := os.ReadFile(path)
	return b, err == nil
}

// workflowSettings is WorkflowFile.settings(from:).
func workflowSettings(m map[string]yamlnode.Node) (wire.WorkflowSettings, error) {
	s := wire.WorkflowSettings{Options: map[string]string{}}
	setting := func(key string) (*string, error) {
		n, ok := m[key]
		if !ok {
			return nil, nil
		}
		v, ok := n.Text()
		if !ok {
			return nil, &yamlnode.Failure{Message: "`" + key + ":` must be a single value"}
		}
		if v == "" {
			return nil, nil
		}
		return &v, nil
	}
	var err error
	for key, to := range map[string]**string{"permission-mode": &s.PermissionMode, "runtime": &s.RuntimeID,
		"model": &s.Model, "effort": &s.Effort, "permission-requests": &s.PermissionRequests, "sandbox": &s.Sandbox} {
		if *to, err = setting(key); err != nil {
			return s, err
		}
	}
	// The shared words (#2658): `runtime: auto` takes only them, and the two keys that
	// have no runtime's own values take only theirs.
	runtimeID, model, requests, box := "", "", "", ""
	for to, from := range map[*string]*string{&runtimeID: s.RuntimeID, &model: s.Model, &requests: s.PermissionRequests, &box: s.Sandbox} {
		if from != nil {
			*to = *from
		}
	}
	if _, _, _, _, err := fileLevels(runtimeID, model, s.PermissionMode, requests, box); err != nil {
		return s, &yamlnode.Failure{Message: err.(*Error).Message}
	}
	if err := workflowSettingsOptions(m, s.Options); err != nil {
		return s, err
	}
	return s, nil
}

// workflowSettingsOptions puts the keys under `options:` into options.
func workflowSettingsOptions(m map[string]yamlnode.Node, options map[string]string) error {
	n, ok := m["options"]
	if !ok {
		return nil
	}
	if v, isText := n.Text(); isText && v == "" {
		return nil
	}
	if !n.IsMapping() {
		return &yamlnode.Failure{Message: "`options:` must be a list of keys, like `fast: true`"}
	}
	for id, value := range n.Mapping {
		text, ok := value.Text()
		if !ok {
			return &yamlnode.Failure{Message: "`" + id + ":` under `options:` must be a single value"}
		}
		if text != "" {
			options[id] = text
		}
	}
	return nil
}

func (d *Daemon) registerSettings() {
	On(d, wire.CallPreferencesGet, func(ctx context.Context, c *Client, _ wire.Empty) (map[string]wire.JSONValue, error) {
		return d.preferences(), nil
	})
	On(d, wire.CallPreferencesSet, func(ctx context.Context, c *Client, r map[string]wire.JSONValue) (map[string]wire.JSONValue, error) {
		m, err := d.setPreferences(r)
		if err == nil {
			// The old notice-limit and archive-switch keys also change your layer (#2957,
			// FR-023): display.json is kept too, so the window's old panes keep working
			// until slice 4 moves them to Agents ▸ Policy. m is what setPreferences just
			// wrote, so the fresh values, not your layer's stale ones, go in.
			_, burstChanged := r[noticeBurstKey]
			_, cooldownChanged := r[noticeCooldownKey]
			if burstChanged || cooldownChanged {
				d.mirrorNoticeLimitsFrom(m)
			}
			d.baselineChanged(r)
			if v, ok := r[agentsMayArchiveMyChatsKey]; ok {
				var on bool
				if json.Unmarshal(v, &on) == nil {
					if err := d.setYourArchiveMyChats(on); err != nil {
						log.Printf("settings: could not save agentsMayArchiveMyChats into your policy: %v", err)
					}
				}
			}
		}
		return m, err
	})
	On(d, wire.CallModesRemembered, func(ctx context.Context, c *Client, _ wire.Empty) (map[string]wire.JSONValue, error) {
		return d.modes(), nil
	})
	On(d, wire.CallOptionsRemembered, func(ctx context.Context, c *Client, r wire.RememberedOptionsRequest) ([]wire.ConfigOption, error) {
		return d.rememberedOptions(r), nil
	})
}
