package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

func cfgRun(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = runTo(t.Context(), args, &out, &errOut)
	return out.String(), errOut.String(), err
}

func scratchConfig(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"PROFILE", "OUTPUT", "MACHINE", "FOLDER"} {
		t.Setenv("DRAGON_"+k, "")
		t.Setenv("LOOPS_"+k, "")
	}
}

func TestConfigSetThenListShowsWhereEachValueComes(t *testing.T) {
	scratchConfig(t)
	out, _, err := cfgRun(t, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "profile") || !strings.Contains(out, "default") || !strings.Contains(out, "table") {
		t.Fatalf("no file:\n%s", out)
	}
	_, said, err := cfgRun(t, "config", "set", "output", "json")
	if err != nil || said != "output = json (profile default)\n" {
		t.Fatalf("set: %q %v", said, err)
	}
	if _, _, err := cfgRun(t, "config", "set", "machine", "alex-mac"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(configFile())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.json: %v %v", fi, err)
	}
	out, _, _ = cfgRun(t, "config", "list")
	for _, want := range []string{"profile   default   config.json", "output    json      profile default", "machine   alex-mac  profile default", "runtime   -         default"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), strings.Join(strings.Fields(want), " ")) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	if got, _, _ := cfgRun(t, "config", "get", "output"); got != "json\n" {
		t.Fatalf("get: %q", got)
	}
	if _, _, err := cfgRun(t, "config", "unset", "output"); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := cfgRun(t, "config", "get", "output"); got != "table\n" {
		t.Fatalf("unset goes back to the default: %q", got)
	}
}

func TestConfigRefusesAnUnknownKeyAndOutput(t *testing.T) {
	scratchConfig(t)
	for _, args := range [][]string{{"config", "get", "colour"}, {"config", "set", "colour", "x"}, {"config", "set", "output", "xml"}} {
		if _, _, err := cfgRun(t, args...); codeOf(err) != exitError {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := os.Stat(configFile()); err == nil {
		t.Fatal("a refused set wrote the file")
	}
}

func TestProfilesListAndUse(t *testing.T) {
	scratchConfig(t)
	h := &hosts{}
	h.put(&controllink.ClientMembership{Client: "A", URL: "wss://control.agentloops.dev"})
	if err := h.write(); err != nil {
		t.Fatal(err)
	}
	c := &config{Profiles: map[string]profile{"work": {Control: "wss://loops.acme.internal"}}}
	if err := c.write(); err != nil {
		t.Fatal(err)
	}
	out, _, err := cfgRun(t, "config", "profiles", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "* default   control.agentloops.dev") || !strings.Contains(out, "  work      loops.acme.internal") {
		t.Fatalf("list:\n%s", out)
	}
	_, said, err := cfgRun(t, "config", "profiles", "use", "work")
	if err != nil || said != "Profile: work (loops.acme.internal)\n" {
		t.Fatalf("use: %q %v", said, err)
	}
	out, _, _ = cfgRun(t, "config", "profiles", "list")
	if !strings.Contains(out, "* work") {
		t.Fatalf("work is current:\n%s", out)
	}
	if _, _, err := cfgRun(t, "config", "profiles", "use", "nope"); codeOf(err) != exitError {
		t.Fatalf("an unknown profile: %v", err)
	}
	// A command picks its control plane from the profile; --control still wins.
	o := options{}
	if err := applyProfile(&o, false); err != nil || o.control != "wss://loops.acme.internal" {
		t.Fatalf("profile control: %+v %v", o, err)
	}
	o = options{control: "x.example"}
	if err := applyProfile(&o, false); err != nil || o.control != "x.example" {
		t.Fatalf("flag wins: %+v %v", o, err)
	}
}

func TestEnvBeatsTheFileAndTheFlagBeatsEnv(t *testing.T) {
	scratchConfig(t)
	c := &config{Profile: "work", Profiles: map[string]profile{
		"default": {Machine: "mac-a"}, "work": {Machine: "mac-b", Runtime: "claude"}}}
	if err := c.write(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPS_PROFILE", "default")
	out, _, _ := cfgRun(t, "config", "list")
	if !strings.Contains(out, "LOOPS_PROFILE") || !strings.Contains(out, "mac-a") {
		t.Fatalf("env profile:\n%s", out)
	}
	t.Setenv("DRAGON_MACHINE", "mac-env")
	out, _, _ = cfgRun(t, "config", "list")
	if !strings.Contains(out, "mac-env") || !strings.Contains(out, "DRAGON_MACHINE") {
		t.Fatalf("env machine:\n%s", out)
	}
	out, _, _ = cfgRun(t, "config", "list", "--profile", "work", "--machine", "mac-flag")
	if !strings.Contains(out, "mac-flag") || !strings.Contains(out, "--machine") || !strings.Contains(out, "--profile") {
		t.Fatalf("flags:\n%s", out)
	}
	o := options{profile: "work", machine: "mac-flag"}
	if err := applyProfile(&o, false); err != nil || o.machine != "mac-flag" || o.runtime != "claude" {
		t.Fatalf("applied: %+v %v", o, err)
	}
	if err := applyProfile(&options{profile: "nope"}, false); codeOf(err) != exitError {
		t.Fatalf("unknown profile: %v", err)
	}
}

func TestConfigLimitsAndBadFile(t *testing.T) {
	scratchConfig(t)
	c := &config{Profiles: map[string]profile{}}
	for i := range maxProfiles + 1 {
		c.Profiles[strings.Repeat("p", 1)+string(rune('A'+i%26))+string(rune('a'+i/26))] = profile{}
	}
	if err := c.write(); codeOf(err) != exitError {
		t.Fatalf("51 profiles: %v", err)
	}
	c.Profiles = map[string]profile{"big": {Machine: strings.Repeat("m", maxConfigBytes)}}
	if err := c.write(); codeOf(err) != exitError {
		t.Fatalf("over 64 KB: %v", err)
	}
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"{not json", strings.Repeat(" ", maxConfigBytes+1)} {
		if err := os.WriteFile(configFile(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"config", "list"}, {"sessions", "list"}} {
			_, _, err := cfgRun(t, args...)
			if codeOf(err) != exitError || !strings.Contains(err.Error(), configFile()) {
				t.Errorf("%v on %.12q: %v", args, body, err)
			}
		}
	}
}

func TestAuthLoginKeepsThePairingInTheProfile(t *testing.T) {
	scratchConfig(t)
	activeProfile = "work"
	t.Cleanup(func() { activeProfile = defaultProfile })
	if err := keepInProfile("wss://loops.acme.internal"); err != nil {
		t.Fatal(err)
	}
	c, err := readConfig()
	if err != nil || c.Profile != "work" || c.Profiles["work"].Control != "wss://loops.acme.internal" {
		t.Fatalf("%+v %v", c, err)
	}
	activeProfile = defaultProfile
	if err := keepInProfile("wss://one.example"); err != nil {
		t.Fatal(err)
	}
	c, _ = readConfig()
	if c.Profile != "work" || c.Profiles["default"].Control != "wss://one.example" {
		t.Fatalf("a login to another profile keeps the current one: %+v", c)
	}
}
