package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The settings for agents that stayed when policy went (#10659): commitTrailers,
// connectorTools, noticeLimits and helpers.mostNotArchived. Yours are agent-settings.json in
// the settings folder; a folder's are the same keys in its .agents/folder.json, which the
// guard (guarded.go) holds back while a change from outside the app waits. A folder's value
// comes before yours, and yours before the default (agentsettings.Pair). noticeLimits is
// yours only: a folder does not set how often you are told.

const (
	agentSettingsFile = "agent-settings.json"
	// oldYourPolicyFile is the signed file of the policy's You layer, read once for the four
	// settings when agent-settings.json is not there yet.
	oldYourPolicyFile        = "policy-yours.json"
	agentSettingsMostBytes   = 64 << 10
	folderAgentSettingsWords = "The settings were not changed: "
)

// folderSettingKeys are the keys of AgentSettings a folder's .agents/folder.json may hold.
var folderSettingKeys = []string{"commitTrailers", "connectorTools", "helpers"}

// agentSettingsBook is the Daemon's copy of your settings, embedded in Daemon.
type agentSettingsBook struct {
	agentSettingsMu   sync.Mutex
	agentSettingsRead bool
	// agentSettingsNow is your settings, for lock-free reads from another lock's critical
	// section. Stored under agentSettingsMu.
	agentSettingsNow atomic.Pointer[wire.AgentSettings]
}

func (d *Daemon) agentSettingsPath() string { return filepath.Join(d.SettingsDir, agentSettingsFile) }

// yourSettings is your settings, or none set.
func (d *Daemon) yourSettings() wire.AgentSettings {
	if s := d.agentSettingsNow.Load(); s != nil {
		return *s
	}
	d.agentSettingsMu.Lock()
	defer d.agentSettingsMu.Unlock()
	d.readYourSettingsLocked()
	return *d.agentSettingsNow.Load()
}

func (d *Daemon) readYourSettingsLocked() {
	if d.agentSettingsRead && d.agentSettingsNow.Load() != nil {
		return
	}
	d.agentSettingsRead = true
	var s wire.AgentSettings
	b, err := os.ReadFile(d.agentSettingsPath())
	switch {
	case err == nil:
		if json.Unmarshal(b, &s) != nil || agentsettings.Validate(&s) != nil {
			log.Printf("agent settings: %s does not read; the defaults apply", agentSettingsFile)
			s = wire.AgentSettings{}
		}
	case errors.Is(err, os.ErrNotExist):
		s = d.oldYourPolicySettings()
	}
	d.agentSettingsNow.Store(&s)
}

// oldYourPolicySettings is the four settings from the policy's You layer, when this machine
// still has the file: the one time agent-settings.json is first made.
func (d *Daemon) oldYourPolicySettings() wire.AgentSettings {
	b, err := os.ReadFile(filepath.Join(d.SettingsDir, oldYourPolicyFile))
	if err != nil {
		return wire.AgentSettings{}
	}
	// The layer's other rules are not fields of AgentSettings, and decoding leaves them out.
	var kept struct {
		Policy struct {
			Rules wire.AgentSettings `json:"rules"`
		} `json:"policy"`
	}
	if json.Unmarshal(b, &kept) != nil || agentsettings.Validate(&kept.Policy.Rules) != nil {
		return wire.AgentSettings{}
	}
	return kept.Policy.Rules
}

// saveYourSettings writes your settings and tells every client.
func (d *Daemon) saveYourSettings(next wire.AgentSettings) error {
	if err := agentsettings.Validate(&next); err != nil {
		return Invalid("%v", err)
	}
	b, err := storeJSON(next)
	if err != nil {
		return Invalid("%v", err)
	}
	if err := tooLarge(agentSettingsFile, b, agentSettingsMostBytes); err != nil {
		return Invalid("%v", err)
	}
	d.agentSettingsMu.Lock()
	if err := os.MkdirAll(d.SettingsDir, 0o700); err != nil {
		d.agentSettingsMu.Unlock()
		return &Error{Code: CodeInternal, Message: agentSettingsFile + " could not be written: " + err.Error()}
	}
	// store-bounds: kind=document; count=1; size=64KiB; age=until-deleted; applied=on write (refused)
	if err := store.WriteAtomically(d.agentSettingsPath(), b, 0o600); err != nil {
		d.agentSettingsMu.Unlock()
		return &Error{Code: CodeInternal, Message: agentSettingsFile + " could not be written: " + err.Error()}
	}
	d.agentSettingsRead = true
	d.agentSettingsNow.Store(&next)
	d.agentSettingsMu.Unlock()
	Broadcast(d, wire.NotifyAgentSettingsChanged, wire.AgentSettingsChanged{})
	return nil
}

func cloneSettings(s wire.AgentSettings) wire.AgentSettings { //nolint:gocritic // hugeParam: a copy is the point
	b, _ := json.Marshal(s)
	var out wire.AgentSettings
	_ = json.Unmarshal(b, &out)
	return out
}

// folderSettings is a folder's settings, from its .agents/folder.json as last approved; none
// when it has none or the file does not read.
func (d *Daemon) folderSettings(folder string) wire.AgentSettings {
	if folder == "" {
		return wire.AgentSettings{}
	}
	m, err := d.approvedConfig(folder)
	if err != nil {
		return wire.AgentSettings{}
	}
	return folderSettingsFrom(m)
}

func folderSettingsFrom(m map[string]any) wire.AgentSettings {
	four := map[string]any{}
	for _, k := range folderSettingKeys {
		if v, ok := m[k]; ok {
			four[k] = v
		}
	}
	var s wire.AgentSettings
	b, _ := json.Marshal(four)
	if json.Unmarshal(b, &s) != nil || agentsettings.Validate(&s) != nil {
		return wire.AgentSettings{}
	}
	return s
}

// settingsPair is a folder's settings and yours, for agentsettings' readers.
func (d *Daemon) settingsPair(folder string) agentsettings.Pair {
	yours := d.yourSettings()
	f := d.folderSettings(folder)
	return agentsettings.Pair{Folder: &f, Yours: &yours}
}

// setFolderSettings is agentSettings/setFolder: the folder's keys written into its
// .agents/folder.json, approved.
func (d *Daemon) setFolderSettings(r *wire.SetFolderAgentSettingsRequest) error {
	folder := store.FolderPath(r.Folder)
	if _, ok := d.summaryFor(folder); !ok {
		return noSuchFolder(folder + " is not a folder.")
	}
	if r.Settings.NoticeLimits != nil {
		return Invalid("noticeLimits is yours only: a folder does not set it.")
	}
	if err := agentsettings.Validate(&r.Settings); err != nil {
		return Invalid("%v", err)
	}
	if !isDir(folder) {
		return noSuchFolder(folder + " is not there, so its settings cannot be written.")
	}
	if !d.settled(folder, ".agents/folder.json") {
		return guardedRefusal(".agents/folder.json", folderAgentSettingsWords)
	}
	d.admission.rulesMu.Lock()
	defer d.admission.rulesMu.Unlock()
	was := d.folderSettings(folder)
	if err := d.sendHelperRulesToProject(folder, was.Helpers, r.Settings.Helpers); err != nil {
		return err
	}
	err := func() error {
		defer d.approveWrite(folder, ".agents/folder.json")
		values := map[string]any{}
		if len(r.Settings.CommitTrailers) > 0 {
			values["commitTrailers"] = r.Settings.CommitTrailers
		}
		if len(r.Settings.ConnectorTools) > 0 {
			values["connectorTools"] = r.Settings.ConnectorTools
		}
		if h := r.Settings.Helpers; h != nil && h.MostNotArchived != nil {
			values["helpers"] = h
		}
		return setFolderConfigKeys(folder, folderSettingKeys, values)
	}()
	if err != nil {
		return configWriteError(err)
	}
	d.guardedFilesMoved(folder)
	d.folderSettingsChanged(folder)
	return nil
}

// folderSettingsChanged tells the clients watching folder that its settings changed.
func (d *Daemon) folderSettingsChanged(folder string) {
	f := string(store.FolderURL(folder))
	BroadcastIn(d, projectOfFolder(folder), wire.NotifyAgentSettingsChanged, wire.AgentSettingsChanged{Folder: &f})
	_, _ = d.sendFolder(folder)
}

// settingsCallerRefusal refuses a change of settings from the agent socket role: an agent,
// an MCP tool and a workflow all come that way. Only the person's own clients change them.
func settingsCallerRefusal(c *Client) error {
	if c != nil && (c.Role == RoleControl || c.Role == RoleDevice) {
		return nil
	}
	return &Error{Code: CodeNotPermitted, Message: "Only your own clients can change your settings for agents."}
}

func (d *Daemon) agentSettingsState(folder string) (wire.AgentSettingsState, error) {
	out := wire.AgentSettingsState{Yours: d.yourSettings()}
	if folder == "" {
		return out, nil
	}
	if _, ok := d.summaryFor(folder); !ok {
		return out, noSuchFolder(folder + " is not a folder.")
	}
	f := d.folderSettings(folder)
	out.Folder = &f
	for _, c := range d.guardedChanges(folder) {
		if c.Path == ".agents/folder.json" {
			c := c
			out.Pending = &c
		}
	}
	return out, nil
}

func (d *Daemon) registerAgentSettings() {
	On(d, wire.CallAgentSettingsGet, func(_ context.Context, _ *Client, r wire.AgentSettingsRequest) (wire.AgentSettingsState, error) {
		folder := ""
		if r.Folder != nil {
			folder = store.FolderPath(*r.Folder)
		}
		return d.agentSettingsState(folder)
	})
	On(d, wire.CallAgentSettingsSetYours, func(_ context.Context, c *Client, r wire.SetAgentSettingsRequest) (wire.AgentSettingsState, error) {
		if err := settingsCallerRefusal(c); err != nil {
			return wire.AgentSettingsState{}, err
		}
		if err := d.saveYourSettings(r.Settings); err != nil {
			return wire.AgentSettingsState{}, err
		}
		return d.agentSettingsState("")
	})
	On(d, wire.CallAgentSettingsSetFolder, func(_ context.Context, c *Client, r wire.SetFolderAgentSettingsRequest) (wire.AgentSettingsState, error) {
		if err := settingsCallerRefusal(c); err != nil {
			return wire.AgentSettingsState{}, err
		}
		if err := d.setFolderSettings(&r); err != nil {
			return wire.AgentSettingsState{}, err
		}
		return d.agentSettingsState(store.FolderPath(r.Folder))
	})
}
