package agentsd

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func anAgentIn(t *testing.T, d *Daemon, folder string) wire.UUID {
	t.Helper()
	a := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(folder), State: wire.AgentStateFinished,
		EndedReason: reason(wire.EndedReasonEndTurn), AdvertisedOptions: []wire.ConfigOption{}, AvailableCommands: []wire.SlashCommand{}}
	if err := d.Store.Save(a); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func (c *conn) callErr(t *testing.T, id int, method string, params any) string {
	t.Helper()
	return c.callError(t, id, method, params).Error()
}

func TestFilesAreKeptToTheAgentsFolder(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	work, _ := store.Resolve(t.TempDir())
	must(t, os.Mkdir(filepath.Join(work, "sub"), 0o755))                                      //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(work, "README.md"), []byte("# hello\n"), 0o644))       //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(work, "pic.png"), []byte{0x89, 'P', 'N', 'G'}, 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	outside := filepath.Join(t.TempDir(), "secret")
	must(t, os.WriteFile(outside, []byte("no"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.Symlink(outside, filepath.Join(work, "link")))
	id := anAgentIn(t, d, work)

	var l wire.DirectoryListing
	mustUnmarshal(t, c.call(t, 1, "files/list", map[string]any{"agentID": id, "folder": work}), &l)
	names := make([]string, 0, len(l.Entries))
	for _, e := range l.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, " ") != "sub link pic.png README.md" || !l.Entries[0].IsDirectory {
		t.Fatalf("entries %v", names)
	}
	var r wire.FileReading
	mustUnmarshal(t, c.call(t, 2, "files/read", map[string]any{"agentID": id, "path": filepath.Join(work, "README.md")}), &r)
	if r.Kind != "text" || *r.Text != "# hello\n" {
		t.Fatalf("%+v", r)
	}
	mustUnmarshal(t, c.call(t, 3, "files/read", map[string]any{"agentID": id, "path": filepath.Join(work, "README.md"), "knownStamp": r.Stamp}), &r)
	if r.Kind != "unchanged" {
		t.Fatalf("kind %s for a file read before", r.Kind)
	}
	mustUnmarshal(t, c.call(t, 4, "files/read", map[string]any{"agentID": id, "path": filepath.Join(work, "pic.png")}), &r)
	if r.Kind != "image" || len(r.Bytes) != 4 {
		t.Fatalf("image %+v", r)
	}
	if e := c.callErr(t, 5, "files/read", map[string]any{"agentID": id, "path": filepath.Join(work, "link")}); !strings.Contains(e, "outside") {
		t.Fatalf("a link out of the folder: %s", e)
	}
	if e := c.callErr(t, 6, "files/read", map[string]any{"agentID": id, "path": "/etc/passwd"}); !strings.Contains(e, "-32602") {
		t.Fatalf("/etc/passwd: %s", e)
	}
	if e := c.callErr(t, 7, "files/read", map[string]any{"agentID": id, "path": filepath.Join(work, "gone")}); !strings.Contains(e, "-32032") {
		t.Fatalf("gone: %s", e)
	}
}

// A link is listed under its own path, not its target's (#1265); the folder's own links are resolved.
func TestBrowseListsALinkUnderItsOwnPath(t *testing.T) {
	t.Parallel()

	_, c := start(t, t.TempDir())
	real, _ := store.Resolve(t.TempDir())
	must(t, os.WriteFile(filepath.Join(real, "AGENTS.md"), []byte("# hi\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.Mkdir(filepath.Join(real, "docs"), 0o755))                            //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.Symlink(filepath.Join(real, "AGENTS.md"), filepath.Join(real, "CLAUDE.md")))
	must(t, os.Symlink(filepath.Join(real, "docs"), filepath.Join(real, "notes")))
	via := filepath.Join(t.TempDir(), "via")
	must(t, os.Symlink(real, via))

	var l wire.DirectoryListing
	mustUnmarshal(t, c.call(t, 1, "files/browse", map[string]any{"path": via}), &l)
	if l.URL != store.FolderURL(real)+"/" {
		t.Fatalf("folder %s", l.URL)
	}
	got := map[string]string{}
	for _, e := range l.Entries {
		got[e.Name] = string(e.URL)
	}
	want := map[string]string{
		"docs": string(store.PathURL(filepath.Join(real, "docs"))) + "/", "notes": string(store.PathURL(filepath.Join(real, "notes"))) + "/",
		"AGENTS.md": string(store.PathURL(filepath.Join(real, "AGENTS.md"))), "CLAUDE.md": string(store.PathURL(filepath.Join(real, "CLAUDE.md"))),
	}
	for n, u := range want {
		if got[n] != u {
			t.Fatalf("%s: %s, want %s", n, got[n], u)
		}
	}
	if len(l.Entries) != 4 || !l.Entries[0].IsDirectory || !l.Entries[1].IsDirectory {
		t.Fatalf("entries %+v", l.Entries)
	}
}

func TestAWatchSaysWhichFoldersChanged(t *testing.T) {
	prepareWatch(t)
	d, c := start(t, t.TempDir())
	work, _ := store.Resolve(t.TempDir())
	must(t, os.MkdirAll(filepath.Join(work, "src"), 0o755))               //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.MkdirAll(filepath.Join(work, "node_modules", "x"), 0o755)) //nolint:gosec // G301: the mode this folder always had; only its error is new
	id := anAgentIn(t, d, work)
	c.call(t, 1, "files/watch", map[string]any{"agentID": id, "folder": work})
	must(t, os.WriteFile(filepath.Join(work, "node_modules", "x", "ignored.js"), []byte("x"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("package main"), 0o644))       //nolint:gosec // G306: the mode this file always had; only its error is new
	// Under load FSEvents can say a change many seconds late, or a write go unsaid for a
	// while: src is written again until it is heard (#1411).
	heard := make(chan struct{})
	defer close(heard)
	go func() {
		for {
			select {
			case <-heard:
				return
			case <-time.After(time.Second):
				check(t, os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("package main // again"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
			}
		}
	}()
	c.until(t, "files/changed for src", func(method string, p json.RawMessage) bool {
		var n wire.FilesChangedNotification
		if method != "files/changed" || json.Unmarshal(p, &n) != nil {
			return false
		}
		for _, f := range n.Folders {
			if strings.Contains(f, "node_modules") {
				t.Fatalf("a build folder was heard: %v", n.Folders)
			}
		}
		// src, and perhaps work itself: under load FSEvents can say the folders made just
		// before the watch began, in the same batch (#1411).
		return n.AgentID == id && slices.Contains(n.Folders, filepath.Join(work, "src"))
	})
	c.call(t, 2, "files/unwatch", map[string]any{"agentID": id, "folder": work})
	d.mu.Lock()
	left := len(d.watches)
	d.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d watches left after the last unwatch", left)
	}
}

// callHearing makes a call and, in the same loop, waits for a notification that ok
// accepts: one the call sets off can come before its answer, and c.call reads past it. A
// call that starts a turn answers after the turn has begun on its own goroutine, so an
// in-process fake runtime (#6143) can ask its card first (#6251). It is the call's result.
func (c *conn) callHearing(t *testing.T, id int, method string, params any, what string, ok func(method string, params json.RawMessage) bool) json.RawMessage {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	c.send(string(b))
	var result json.RawMessage
	answered, heard := false, false
	for deadline := afterLimit(t); !answered || !heard; {
		select {
		case line := <-c.out:
			var m message
			mustUnmarshal(t, []byte(line), &m)
			switch {
			case string(m.ID) == strings.TrimSpace(string(mustJSON(id))):
				if m.Error != nil {
					t.Fatalf("%s: %v", method, m.Error)
				}
				result, answered = m.Result, true
			case m.Method != "" && !heard:
				heard = ok(m.Method, m.Params)
			}
		case <-deadline:
			waitFailed(t, "%s: answered %v, heard %s %v", method, answered, what, heard)
		}
	}
	return result
}

func TestATerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	work, _ := store.Resolve(t.TempDir())
	id := anAgentIn(t, d, work)
	c.call(t, 1, "shell/attach", map[string]any{"agentID": id, "shell": 0, "rows": 24, "cols": 80})
	// The shell's output and its "released" come from its pump, maybe before the
	// call's answer (#3613).
	in := base64.StdEncoding.EncodeToString([]byte("echo hello-$((40+2)) && pwd\n"))
	var seen strings.Builder
	// A failure says what the shell printed and what it and its children wait on (#6396):
	// a lost input, a stopped shell and a slow profile then look different in the log.
	defer func() {
		if t.Failed() {
			shellPostmortem(t, d.shellFor(id, 0))
		}
	}()
	c.callHearing(t, 2, "shell/input", map[string]any{"agentID": id, "shell": 0, "bytes": in}, "the shell's output", func(method string, p json.RawMessage) bool {
		var o struct {
			Bytes []byte `json:"bytes"`
		}
		if method == "shell/output" && json.Unmarshal(p, &o) == nil {
			seen.Write(o.Bytes)
		}
		return strings.Contains(seen.String(), "hello-42") && strings.Contains(seen.String(), work)
	})
	c.callHearing(t, 3, "shell/close", map[string]any{"agentID": id, "shell": 0}, "released", func(method string, p json.RawMessage) bool {
		return method == "shell/stateChanged" && strings.Contains(string(p), "released")
	})
}

// TestATerminalSaysItsShellAndAStatus: shell/attach names the shell, and the request Run
// adds to a command's last line (ShellCommand.typed) prints its exit status as an OSC the
// app reads for Tell the Agent (#9029).
func TestATerminalSaysItsShellAndAStatus(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	work, _ := store.Resolve(t.TempDir())
	id := anAgentIn(t, d, work)
	var attached struct {
		Program string `json:"program"`
	}
	if err := json.Unmarshal(c.call(t, 1, "shell/attach", map[string]any{"agentID": id, "shell": 0, "rows": 24, "cols": 80}), &attached); err != nil {
		t.Fatal(err)
	}
	if attached.Program != "sh" {
		t.Fatalf("program = %q, want sh", attached.Program)
	}
	defer func() {
		if t.Failed() {
			shellPostmortem(t, d.shellFor(id, 0))
		}
	}()
	in := base64.StdEncoding.EncodeToString([]byte("(exit 3); printf '\\033]1533;%s\\007' \"$?\"\r"))
	var seen strings.Builder
	c.callHearing(t, 2, "shell/input", map[string]any{"agentID": id, "shell": 0, "bytes": in}, "the status", func(method string, p json.RawMessage) bool {
		var o struct {
			Bytes []byte `json:"bytes"`
		}
		if method == "shell/output" && json.Unmarshal(p, &o) == nil {
			seen.Write(o.Bytes)
		}
		return strings.Contains(seen.String(), "\x1b]1533;3\a")
	})
}

// shellPostmortem logs a shell's scrollback (its whole output, also what came before the
// test read it) and, where there is a /proc, the state, wait channel and command line of
// the shell and of each process below it.
func shellPostmortem(t *testing.T, s *shell) {
	t.Helper()
	if s == nil {
		t.Log("the shell is gone")
		return
	}
	r := s.replay(nil, nil)
	t.Logf("the shell printed %q; its state is %+v", r.Scrollback, r.State)
	if s.cmd.Process == nil {
		return
	}
	pids := []int{s.cmd.Process.Pid}
	for i := 0; i < len(pids); i++ {
		pid := pids[i]
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			t.Logf("process %d: %v", pid, err)
			continue
		}
		wchan, _ := os.ReadFile(fmt.Sprintf("/proc/%d/wchan", pid))
		cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		t.Logf("process %d: %s; waits in %q; %q", pid, strings.TrimSpace(string(stat)), wchan, strings.ReplaceAll(string(cmdline), "\x00", " "))
		children, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", pid, pid))
		for _, f := range strings.Fields(string(children)) {
			var child int
			if _, err := fmt.Sscan(f, &child); err == nil {
				pids = append(pids, child)
			}
		}
	}
}
