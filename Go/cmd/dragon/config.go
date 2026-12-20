package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// config is ~/.config/dragon/config.json (mode 0600), beside hosts.json (#6690): the
// current profile and the profiles. A profile names a pairing by its control plane URL
// and carries the defaults that go with it. With no file there is one profile, "default",
// on hosts.json's default.
type config struct {
	Profile  string             `json:"profile,omitempty"`
	Profiles map[string]profile `json:"profiles,omitempty"`
}

type profile struct {
	Control string `json:"control,omitempty"`
	Output  string `json:"output,omitempty"`
	Machine string `json:"machine,omitempty"`
	Runtime string `json:"runtime,omitempty"`
}

// The most that config.json holds.
const (
	maxConfigBytes = 64 << 10
	maxProfiles    = 50
	defaultProfile = "default"
	defaultOutput  = "table"
)

// configKeys are the keys config get, set and unset take.
var configKeys = []string{"output", "machine", "runtime"}

// outputs are the values of output (-o).
var outputs = []string{"table", "json", "yaml", "id"}

func configFile() string { return filepath.Join(configDir(), "config.json") }

// activeProfile is the profile this run uses, set once the flags are read; auth login
// keeps its pairing there.
var activeProfile = defaultProfile

func configErr(err error) error {
	return &exit{code: exitError, msg: fmt.Sprintf("%s: %v\nFix or delete that file.", configFile(), err)}
}

// readConfig reads the file; a missing file is no profiles, not an error. A file that is
// too large, bad or over the limits is an error that names it.
func readConfig() (*config, error) {
	if err := migrateConfig(); err != nil {
		return nil, &exit{code: exitError, msg: err.Error()}
	}
	f, err := os.Open(configFile())
	if errors.Is(err, fs.ErrNotExist) {
		return &config{}, nil
	}
	if err != nil {
		return nil, configErr(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, configErr(err)
	}
	if len(b) > maxConfigBytes {
		return nil, configErr(fmt.Errorf("it is over %d KB", maxConfigBytes>>10))
	}
	var c config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, configErr(err)
	}
	if len(c.Profiles) > maxProfiles {
		return nil, configErr(fmt.Errorf("it has %d profiles, at most %d", len(c.Profiles), maxProfiles))
	}
	return &c, nil
}

// write saves the file whole through a file of mode 0600 renamed over it, as hosts.json.
func (c *config) write() error {
	if len(c.Profiles) > maxProfiles {
		return &exit{code: exitError, msg: fmt.Sprintf("There are %d profiles, the most %s holds.", len(c.Profiles), configFile())}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if len(b) > maxConfigBytes {
		return &exit{code: exitError, msg: fmt.Sprintf("%s would be over %d KB.", configFile(), maxConfigBytes>>10)}
	}
	dir := configDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// store-bounds: kind=config; count=50 profiles; size=64KiB; age=until-deleted; applied=before every write
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), configFile())
}

// source says where a value came from, as the FROM column of config list.
type source string

// choice is the current profile's name and where it came from: --profile, the env var,
// config.json or the default.
func (c *config) choice(flag string, env func(string) string) (name string, from source) {
	if flag != "" {
		return flag, "--profile"
	}
	for _, p := range []string{"DRAGON_", "LOOPS_"} {
		if v := env(p + "PROFILE"); v != "" {
			return v, source(p + "PROFILE")
		}
	}
	if c.Profile != "" {
		return c.Profile, "config.json"
	}
	return defaultProfile, "default"
}

// has is whether the profile exists: one in the file, or the implicit default.
func (c *config) has(name string) bool {
	_, ok := c.Profiles[name]
	return ok || name == defaultProfile
}

// names are the profiles, the default included, in order.
func (c *config) names() []string {
	n := make([]string, 0, len(c.Profiles)+1)
	for k := range c.Profiles {
		n = append(n, k)
	}
	if !slices.Contains(n, defaultProfile) {
		n = append(n, defaultProfile)
	}
	sort.Strings(n)
	return n
}

// unknown is the error for a profile that is not there.
func (c *config) unknown(name string) error {
	return &exit{code: exitError, msg: fmt.Sprintf("There is no profile %q. The profiles: %s.", name, strings.Join(c.names(), ", "))}
}

// value reads one key of a profile (key is one of configKeys).
func (p profile) value(key string) string {
	switch key {
	case "output":
		return p.Output
	case "machine":
		return p.Machine
	case "runtime":
		return p.Runtime
	}
	return ""
}

func (p *profile) set(key, v string) {
	switch key {
	case "output":
		p.Output = v
	case "machine":
		p.Machine = v
	case "runtime":
		p.Runtime = v
	}
}

// resolved is a value and where it came from.
type resolved struct {
	value string
	from  source
}

// resolve is the precedence of the frame for one key: the flag, then the env var, then
// the profile, then the default.
func (c *config) resolve(key, name, flag string, env func(string) string) resolved {
	if flag != "" {
		return resolved{flag, source("--" + key)}
	}
	if key != "runtime" { // stage 3 names no env var for the runtime
		for _, p := range []string{"DRAGON_", "LOOPS_"} {
			if v := env(p + strings.ToUpper(key)); v != "" {
				return resolved{v, source(p + strings.ToUpper(key))}
			}
		}
	}
	if v := c.Profiles[name].value(key); v != "" {
		return resolved{v, source("profile " + name)}
	}
	if key == "output" {
		return resolved{defaultOutput, "default"}
	}
	return resolved{"", "default"}
}

// applyProfile fills the options the flags left empty from the env and the current
// profile (mayCreate: auth login, which makes a profile that is not there), in the precedence of the frame (flag, env, profile, folder). It also sets
// activeProfile.
func applyProfile(o *options, mayCreate bool) error {
	c, err := readConfig()
	if err != nil {
		return err
	}
	name, _ := c.choice(o.profile, os.Getenv)
	if !c.has(name) && !mayCreate {
		return c.unknown(name)
	}
	activeProfile = name
	if o.control == "" {
		o.control = c.Profiles[name].Control
	}
	o.machine = c.resolve("machine", name, o.machine, os.Getenv).value
	o.runtime = c.resolve("runtime", name, o.runtime, os.Getenv).value
	if o.folder == "" {
		o.folder = dragonEnv(os.Getenv, "FOLDER")
	}
	return nil
}

// keepInProfile makes the current profile (or "default") name the pairing, and the
// current one when none is (#6690).
func keepInProfile(control string) error {
	c, err := readConfig()
	if err != nil {
		return err
	}
	if c.Profiles == nil {
		c.Profiles = map[string]profile{}
	}
	p := c.Profiles[activeProfile]
	p.Control = control
	c.Profiles[activeProfile] = p
	if c.Profile == "" {
		c.Profile = activeProfile
	}
	return c.write()
}
