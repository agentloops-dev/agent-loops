package main

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The frame self-registers today's commands; the root does not change when one is added.
func TestRootRegistersTodaysCommands(t *testing.T) {
	root := newApp(context.Background(), io.Discard).root()
	var got []string
	for _, c := range root.Commands() {
		if c.Name() != "help" && !c.Hidden {
			got = append(got, c.Name())
		}
	}
	sort.Strings(got)
	want := []string{"api", "auth", "cards", "completion", "config", "folders", "issues", "machines", "sessions", "workflows"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands: %v, want %v", got, want)
	}
	var b bytes.Buffer
	if err := run(context.Background(), []string{"--help"}, &b); err != nil {
		t.Fatal(err)
	}
	help := b.String()
	for _, s := range []string{"USAGE", "COMMANDS", "GLOBAL FLAGS", "EXAMPLES"} {
		if !strings.Contains(help, s) {
			t.Errorf("help is missing %s:\n%s", s, help)
		}
	}
	for _, future := range []string{"-o, --output", "--filter", "--limit"} {
		if strings.Contains(help, future) {
			t.Errorf("help has a noun or flag that does not exist yet: %s", future)
		}
	}
	for _, flag := range []string{"--folder", "--machine", "--control", "--all", "--runtime", "--mode", "--debug", "-c, --continue", "-r, --resume", "-p, --print", "--no-input", "--detach", "--json", "--on-ask", "--timeout", "--profile", "config"} {
		if !strings.Contains(help, flag) {
			t.Errorf("help is missing today's flag %s", flag)
		}
	}
}

func TestBareLoopsNeedsATerminalToPickASession(t *testing.T) {
	old := terminalAvailable
	t.Cleanup(func() { terminalAvailable = old })
	terminalAvailable = func() bool { return false }
	err := run(context.Background(), []string{}, &bytes.Buffer{})
	if err != errNoTerminal || codeOf(err) != exitError || err.Error() != `dragon needs a terminal to choose a session. Use: dragon -c, dragon -r <id>, or dragon "…"` {
		t.Fatalf("no terminal: %v", err)
	}
}

func TestNoInputStopsThePickerInATerminal(t *testing.T) {
	old := terminalAvailable
	t.Cleanup(func() { terminalAvailable = old })
	terminalAvailable = func() bool { return true }
	err := run(context.Background(), []string{"--no-input"}, &bytes.Buffer{})
	if err != errNoTerminal || codeOf(err) != exitError {
		t.Fatalf("--no-input: %v", err)
	}
	o, rest, err := parse([]string{"--no-input"})
	if err != nil || !o.noInput || len(rest) != 0 {
		t.Fatalf("the flag parses: %+v %v %v", o, rest, err)
	}
}

func TestBareLoopsInATerminalStillConnects(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := terminalAvailable
	t.Cleanup(func() { terminalAvailable = old })
	terminalAvailable = func() bool { return true }
	err := run(context.Background(), []string{}, &bytes.Buffer{})
	if codeOf(err) != exitNotPair || !strings.Contains(err.Error(), "dragon auth login '<code>'") {
		t.Fatalf("a terminal reaches the pairing check: %v", err)
	}
}

func TestCommandsSayTheirOwnShape(t *testing.T) {
	for _, tc := range []struct {
		args []string
		help []string
		msg  string
	}{
		{[]string{"auth"}, []string{"auth", "--help"}, "dragon auth <login|logout|status>"},
		{[]string{"folders"}, []string{"folders", "add", "--help"}, "dragon folders add [dir]"},
	} {
		err := run(context.Background(), tc.args, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%v: %v, want %q", tc.args, err, tc.msg)
		}
		var b bytes.Buffer
		if err := run(context.Background(), tc.help, &b); err != nil || !strings.Contains(b.String(), tc.msg) {
			t.Errorf("%v: %v\n%s", tc.help, err, b.String())
		}
	}
}

func TestSessionsCommandsSayTheirShape(t *testing.T) {
	err := run(context.Background(), []string{"sessions"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "dragon sessions <list|get|create|follow|send|stop|archive|rename|branch|log|delete>") {
		t.Fatalf("sessions: %v", err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"sessions", "list", "--help"}, "dragon sessions list"},
		{[]string{"sessions", "create", "--help"}, `dragon sessions create ["prompt"]`},
		{[]string{"sessions", "follow", "--help"}, "dragon sessions follow [<id>]"},
	} {
		var b bytes.Buffer
		if err := run(context.Background(), tc.args, &b); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%v: %v\n%s", tc.args, err, b.String())
		}
	}
}
