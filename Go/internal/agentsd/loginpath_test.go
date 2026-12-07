package agentsd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A bare command is found on the given PATH, not this process's (#1382): launchd starts
// agentsd with the system's folders only, where no node or npx is.
func TestLoginCommandFindsABareNameOnTheGivenPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tool := filepath.Join(dir, "some-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=/h", "PATH=/nowhere:" + dir}
	cmd := loginCommand(env, "some-tool", "a")
	if cmd.Path != tool {
		t.Fatalf("Path = %q, want %q", cmd.Path, tool)
	}
	if !slices.Equal(cmd.Env, env) {
		t.Fatalf("Env = %v, want %v", cmd.Env, env)
	}
	if got := loginCommand(env, "/bin/sh").Path; got != "/bin/sh" {
		t.Fatalf("a path stays as given, got %q", got)
	}
}

func TestLoginEnvironmentHasTheUsualFolders(t *testing.T) {
	t.Parallel()

	for _, kv := range loginEnvironment() {
		if dirs, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, want := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"} {
				if !slices.Contains(strings.Split(dirs, ":"), want) {
					t.Fatalf("PATH %s has no %s", dirs, want)
				}
			}
			return
		}
	}
	t.Fatal("no PATH")
}

// A shipped MCP server is named by its bare name in .agents/mcp.json: the folder beside
// agentsd is first on an MCP server's PATH, ahead of a stale copy elsewhere (#1389).
func TestAnMCPServersPathStartsBesideAgentsd(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range mcpServerEnvironment(context.Background()) {
		if dirs, ok := strings.CutPrefix(kv, "PATH="); ok {
			if got := strings.Split(dirs, ":"); got[0] != filepath.Dir(self) || slices.Contains(got[1:], filepath.Dir(self)) {
				t.Fatalf("PATH %s", dirs)
			}
			return
		}
	}
	t.Fatal("no PATH")
}

func TestPrependPathMovesTheFolderFirst(t *testing.T) {
	t.Parallel()

	env := prependPath([]string{"HOME=/h", "PATH=/a:/ours:/b"}, "/ours")
	if env[1] != "PATH=/ours:/a:/b" {
		t.Fatalf("%v", env)
	}
	if env := prependPath([]string{"HOME=/h"}, "/ours"); env[1] != "PATH=/ours:/usr/bin:/bin" {
		t.Fatalf("%v", env)
	}
}

// A check the host stops does not wait for the login shell (#6886): searchPathsContext gives
// the usual folders at once when its context ends while the shell is read, and the read
// still fills the PATH for the next look.
func TestSearchPathsDoesNotWaitForTheShellOnceStopped(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	swap := func(look func(string) []string) func(string) []string {
		shellPath.Lock()
		defer shellPath.Unlock()
		old := loginShellPath
		loginShellPath, shellPath.key, shellPath.reading = look, "", nil
		return old
	}
	oldShell := swap(func(string) []string {
		<-release
		return []string{"/from/the/login/shell"}
	})
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		_ = searchPaths() // waits for the read under way, so it ends before the fake goes
		swap(oldShell)
	})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	got := make(chan []string, 1)
	go func() { got <- searchPathsContext(ctx) }()
	select {
	case dirs := <-got:
		if !slices.Contains(dirs, "/usr/bin") || slices.Contains(dirs, "/from/the/login/shell") {
			t.Fatalf("dirs %v", dirs)
		}
	case <-afterLimit(t):
		t.Fatal("searchPathsContext waited for the login shell after its context ended")
	}

	once.Do(func() { close(release) })
	if dirs := searchPaths(); dirs[0] != "/from/the/login/shell" {
		t.Fatalf("after the read: %v", dirs)
	}
}

// A turn that still waits for the login environment must end when Shutdown stops it.
func TestShutdownStopsATurnWaitingForTheLoginShell(t *testing.T) {
	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	dir := t.TempDir()

	entered := make(chan struct{})
	release := make(chan struct{})
	searchPaths() // finish any earlier read before replacing the shell
	shellPath.Lock()
	oldShell := loginShellPath
	loginShellPath = func(string) []string {
		close(entered)
		<-release
		return nil
	}
	shellPath.key = ""
	shellPath.Unlock()
	defer func() {
		close(release)
		searchPaths()
		shellPath.Lock()
		loginShellPath, shellPath.key = oldShell, ""
		shellPath.Unlock()
	}()

	c.call(t, 1, "agents/start", startParams(dir, "claude", nil))
	select {
	case <-entered:
	case <-afterLimit(t):
		t.Fatal("the turn did not read the login shell")
	}
	d.Shutdown()
	if jobs := d.liveJobs(); len(jobs) != 0 {
		t.Fatalf("jobs still running while the login shell is blocked: %v", jobs)
	}
}
