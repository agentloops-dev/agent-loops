package coderconnect

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSetup is a Coder deployment's workspace build and agent API as v2.39.7 answers it: one
// workspace w-1 called dev-box, whose start build runs and connects its agent "main".
type fakeSetup struct {
	mu        sync.Mutex
	workspace setupWorkspace
	// byName is the UUID the name dev-box resolves to: another one is a replaced workspace.
	byName string
	// failStart makes a start build fail with Coder's own words.
	failStart string
	starts    int
	server    *httptest.Server
}

func newFakeSetup(t *testing.T, status, transition string) *fakeSetup {
	t.Helper()
	f := &fakeSetup{byName: "w-1"}
	f.workspace = setupWorkspace{ID: "w-1", Name: "dev-box", OwnerID: member, TemplateName: "docker"}
	f.setBuild(1, status, transition)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

// setBuild makes the latest build number n; a running start has its agent connected.
func (f *fakeSetup) setBuild(n int, status, transition string) {
	b := buildInfo{ID: "b-" + strconv.Itoa(n), BuildNumber: n, Status: status, Transition: transition}
	agent := agentInfo{ID: "a-1", Name: "main", Status: "disconnected"}
	if status == "running" && transition == "start" {
		agent.Status = "connected"
	}
	b.Resources = append(b.Resources, struct {
		Agents []agentInfo `json:"agents"`
	}{Agents: []agentInfo{agent}})
	f.workspace.LatestBuild = b
}

func (f *fakeSetup) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Coder-Session-Token") != "k1-scoped" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == "/api/v2/workspaces/w-1/builds" && r.Method == http.MethodPost:
		var body struct {
			Transition string `json:"transition"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Transition != "start" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.starts++
		n := f.workspace.LatestBuild.BuildNumber + 1
		if f.failStart != "" {
			f.setBuild(n, "failed", "start")
			f.workspace.LatestBuild.Job.Error = f.failStart
		} else {
			f.setBuild(n, "running", "start")
		}
		w.WriteHeader(http.StatusCreated)
		write(f.workspace.LatestBuild)
	case r.URL.Path == "/api/v2/workspaces/w-1":
		write(f.workspace)
	case r.URL.Path == "/api/v2/users/"+member+"/workspace/dev-box":
		write(Workspace{ID: f.byName, Name: "dev-box", OwnerID: member})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// fakeCoderCLI is a coder that keeps, for each run, its arguments, its environment, what it
// read on stdin and whether its CLI config folder was there; it runs the check's echo and
// reads the install script. With fail-check in its folder, every run fails as a disconnected
// agent does.
func fakeCoderCLI(t *testing.T) (cli, runs string) {
	t.Helper()
	dir := t.TempDir()
	runs = filepath.Join(dir, "runs")
	must(t, os.Mkdir(runs, 0o700))
	script := `#!/bin/sh
d="` + runs + `/$$"
mkdir -p "$d"
printf '%s\n' "$@" > "$d/args"
env > "$d/env"
[ -d "$CODER_CONFIG_DIR" ] && echo yes > "$d/config"
if [ -f "` + dir + `/fail-check" ]; then echo "workspace agent main is not connected" >&2; exit 1; fi
last=""
for a in "$@"; do last="$a"; done
case "$last" in
  "sh -s") cat > "$d/stdin"; echo ` + installBegan + ` ;;
  *) sh -c "$last" ;;
esac
`
	cli = filepath.Join(dir, "coder")
	must(t, os.WriteFile(cli, []byte(script), 0o700)) //nolint:gosec // G306: a fake coder must be executable
	return cli, runs
}

type cliRun struct{ args, env, stdin, config string }

func cliRuns(t *testing.T, runs string) []cliRun {
	t.Helper()
	entries, err := os.ReadDir(runs)
	must(t, err)
	out := make([]cliRun, 0, len(entries))
	for _, e := range entries {
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(runs, e.Name(), name))
			return string(b)
		}
		out = append(out, cliRun{read("args"), read("env"), read("stdin"), read("config")})
	}
	return out
}

func setupCarrier(t *testing.T, f *fakeSetup, cli string) *Carrier {
	t.Helper()
	store := &memStore{}
	cred := Credential{Method: MethodToken, Deployment: f.server.URL, UserID: member, Username: "member", OrgIDs: []string{org}}
	values, err := cred.secrets("k1-scoped")
	must(t, err)
	must(t, store.Set("p", values))
	c := NewCarrier(store)
	c.Poll = time.Millisecond
	c.CLI = func() string { return cli }
	return c
}

var setupAsk = SetupAsk{Operation: "op-1", Workspace: "w-1", Name: "dev-box", Owner: member}

// A stopped workspace is started once, then waited for until its agent connects (#9831).
func TestReadyStartsAStoppedWorkspaceOnce(t *testing.T) {
	f := newFakeSetup(t, "stopped", "stop")
	c := setupCarrier(t, f, "")
	ask := setupAsk
	out := c.Ready(context.Background(), "p", &ask)
	if out.Reason != "" || !out.Started || out.Agent != "main" || out.Build != 2 || out.Template != "docker" {
		t.Fatalf("ready: %+v", out)
	}
	if f.starts != 1 {
		t.Fatalf("one start build: %d", f.starts)
	}
	again := c.Ready(context.Background(), "p", &ask)
	if again.Reason != "" || again.Started || f.starts != 1 {
		t.Fatalf("a running workspace is not started again: %+v, %d starts", again, f.starts)
	}
}

// A failed build says Coder's own words, and is not started again.
func TestReadySaysAFailedBuild(t *testing.T) {
	f := newFakeSetup(t, "stopped", "stop")
	f.failStart = "provisioner: no provisioner daemons available"
	c := setupCarrier(t, f, "")
	ask := setupAsk
	out := c.Ready(context.Background(), "p", &ask)
	if out.Code != BuildFailed || !strings.Contains(out.Reason, "no provisioner daemons") || f.starts != 1 {
		t.Fatalf("failed build: %+v, %d starts", out, f.starts)
	}
}

// A running build whose template makes no agent fails at once, not after ReadyWait (#10560).
func TestReadyFailsAtOnceWhenTheTemplateMakesNoAgent(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	f.workspace.LatestBuild.Resources = nil
	c := setupCarrier(t, f, "")
	ask := setupAsk
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := c.Ready(ctx, "p", &ask)
	if out.Code != NoAgent || out.Reason != NoAgentWords {
		t.Fatalf("no agent: %+v", out)
	}
}

// With UntilBuilt, Ready returns once the build runs, before its agent connects (#10560).
func TestReadyUntilBuiltReturnsBeforeTheAgent(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	f.workspace.LatestBuild.Resources[0].Agents[0].Status = "connecting"
	c := setupCarrier(t, f, "")
	ask := setupAsk
	ask.UntilBuilt = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := c.Ready(ctx, "p", &ask)
	if out.Reason != "" || !out.Built || out.Agent != "" || out.Build != 1 {
		t.Fatalf("built: %+v", out)
	}
	f.mu.Lock()
	f.workspace.LatestBuild.Resources[0].Agents[0].Status = "connected"
	f.mu.Unlock()
	if out := c.Ready(ctx, "p", &ask); !out.Built || out.Agent != "main" {
		t.Fatalf("built with its agent: %+v", out)
	}
}

// Another account's workspace is refused before anything is asked of it.
func TestReadyRefusesAnotherAccountsWorkspace(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	f.workspace.OwnerID = "someone-else"
	c := setupCarrier(t, f, "")
	ask := setupAsk
	if out := c.Ready(context.Background(), "p", &ask); out.Code != NeedsPermission || f.starts != 0 {
		t.Fatalf("another's: %+v", out)
	}
}

// The install goes over coder ssh with the deployment and token only in the child's
// environment and an isolated CLI config, --disable-autostart, the SSH check first, and the
// install line on stdin: never in argv (#9831, #7791 "Set up").
func TestInstallChecksSSHThenSendsTheLineOnStdin(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	cli, runs := fakeCoderCLI(t)
	c := setupCarrier(t, f, cli)
	ask := setupAsk
	ask.Agent = "main"
	ask.Command = "AGENTS_FIRST_BOOT=1 sh install.sh 'host-code-secret' 'dev-box'"
	out := c.Install(context.Background(), "p", &ask)
	if out.Reason != "" || !out.Checked || !out.Installing || out.Target != "member/dev-box.main" {
		t.Fatalf("install: %+v", out)
	}
	got := cliRuns(t, runs)
	if len(got) != 2 {
		t.Fatalf("two coder ssh runs, the check and the install: %d", len(got))
	}
	var install cliRun
	for _, run := range got {
		args := strings.Split(strings.TrimSpace(run.args), "\n")
		if !slices.Equal(args[:4], []string{"ssh", "--disable-autostart", "member/dev-box.main", "--"}) {
			t.Fatalf("coder ssh's arguments: %q", args)
		}
		if strings.Contains(run.args, "k1-scoped") || strings.Contains(run.args, "host-code-secret") || strings.Contains(run.args, f.server.URL) {
			t.Fatalf("a credential in argv: %q", run.args)
		}
		for _, want := range []string{"CODER_SESSION_TOKEN=k1-scoped", "CODER_URL=" + f.server.URL, "CODER_CONFIG_DIR="} {
			if !strings.Contains(run.env, want) {
				t.Fatalf("the environment has no %s: %s", want, run.env)
			}
		}
		if run.config != "yes\n" {
			t.Fatal("coder ssh had no CLI config folder of its own")
		}
		if run.stdin != "" {
			install = run
		}
	}
	if !strings.Contains(install.stdin, ask.Command) || !strings.Contains(install.stdin, "setsid") {
		t.Fatalf("the install script: %q", install.stdin)
	}
	for _, line := range strings.Split(install.env, "\n") {
		if folder, ok := strings.CutPrefix(line, "CODER_CONFIG_DIR="); ok {
			if _, err := os.Stat(folder); !os.IsNotExist(err) {
				t.Fatalf("the CLI config folder %s is still there: %v", folder, err)
			}
		}
	}
}

// A failed SSH check never begins the install, and its words have no token.
func TestAFailedSSHCheckNeverBeginsTheInstall(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	cli, runs := fakeCoderCLI(t)
	must(t, os.WriteFile(filepath.Join(filepath.Dir(runs), "fail-check"), nil, 0o600))
	c := setupCarrier(t, f, cli)
	ask := setupAsk
	ask.Command = "sh install.sh 'code'"
	out := c.Install(context.Background(), "p", &ask)
	if out.Checked || out.Installing || out.Code != SSHFailed || !strings.Contains(out.Reason, "not connected") ||
		strings.Contains(out.Reason, "k1-scoped") {
		t.Fatalf("failed check: %+v", out)
	}
	for _, run := range cliRuns(t, runs) {
		if run.stdin != "" {
			t.Fatal("the install began after a failed check")
		}
	}
}

// A workspace renamed or replaced since the operation chose it is not tunnelled to.
func TestInstallRefusesAReplacedWorkspace(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	f.byName = "w-other"
	cli, runs := fakeCoderCLI(t)
	c := setupCarrier(t, f, cli)
	ask := setupAsk
	ask.Command = "sh install.sh 'code'"
	if out := c.Install(context.Background(), "p", &ask); out.Code != Renamed || out.Checked {
		t.Fatalf("replaced: %+v", out)
	}
	if got := cliRuns(t, runs); len(got) != 0 {
		t.Fatalf("coder ssh ran for a replaced workspace: %d", len(got))
	}
}

// With no Coder CLI here, the install says so and runs nothing.
func TestInstallWithNoCLI(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	c := setupCarrier(t, f, "")
	ask := setupAsk
	ask.Command = "sh install.sh 'code'"
	if out := c.Install(context.Background(), "p", &ask); out.Code != NoCLI {
		t.Fatalf("no CLI: %+v", out)
	}
}

// workspaceCoderCLI is a coder whose ssh runs its command here, in a workspace home of its
// own, as the workspace would: the install script's line runs on its own, as it does there.
func workspaceCoderCLI(t *testing.T) (cli, home string) {
	t.Helper()
	dir := t.TempDir()
	home = filepath.Join(dir, "home")
	must(t, os.Mkdir(home, 0o700))
	script := `#!/bin/sh
last=""
for a in "$@"; do last="$a"; done
cd "` + home + `"
export HOME="` + home + `"
exec sh -c "$last"
`
	cli = filepath.Join(dir, "coder")
	must(t, os.WriteFile(cli, []byte(script), 0o700)) //nolint:gosec // G306: a fake coder must be executable
	return cli, home
}

// An install line that fails in the workspace is seen (#9892): coder_install_watch says it
// ended with its exit status, and the last line of its log is the reason.
func TestWatchSaysAFailedInstallWithItsLastLogLine(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	cli, home := workspaceCoderCLI(t)
	c := setupCarrier(t, f, cli)
	ask := setupAsk
	ask.Agent = "main"
	ask.Command = `echo "Fetching the host for aarch64-linux from https://127.0.0.1:57588…"
echo "This control plane offers no host for aarch64-linux." >&2
exit 1`
	if out := c.Install(context.Background(), "p", &ask); !out.Installing {
		t.Fatalf("install: %+v", out)
	}
	ask.Command = ""
	out := c.Watch(context.Background(), "p", &ask)
	if !out.Ended || out.Exit != 1 || out.Code != InstallFailed || out.Reason != "This control plane offers no host for aarch64-linux." ||
		out.Target != "member/dev-box.main" {
		t.Fatalf("watch: %+v", out)
	}
	// The line's file is gone with it; its log stays for the person.
	left, err := filepath.Glob(filepath.Join(home, ".agents-coder", "install-*.sh"))
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("the install line is still in the workspace: %q", left)
	}
}

// An install line that ends well is ended with no failure; a second install clears the first
// one's status, so a Re-run's watch never reads the earlier run's.
func TestWatchSaysAnInstallThatEndedWell(t *testing.T) {
	f := newFakeSetup(t, "running", "start")
	cli, _ := workspaceCoderCLI(t)
	c := setupCarrier(t, f, cli)
	ask := setupAsk
	ask.Command = "exit 3"
	_ = c.Install(context.Background(), "p", &ask)
	if out := c.Watch(context.Background(), "p", &ask); out.Exit != 3 || out.Reason != "the install ended with status 3 and said nothing" {
		t.Fatalf("first: %+v", out)
	}
	ask.Command = "echo installed"
	_ = c.Install(context.Background(), "p", &ask)
	if out := c.Watch(context.Background(), "p", &ask); !out.Ended || out.Exit != 0 || out.Code != "" || out.Reason != "" {
		t.Fatalf("second: %+v", out)
	}
}

// The watch's words: ended with a status and a line, still running, or nothing it said.
func TestInstallEndedReadsTheWatch(t *testing.T) {
	for _, tc := range []struct {
		said           string
		exit           int
		last           string
		ended, running bool
	}{
		{said: "agents-install-ended 1 No host here.\n", exit: 1, last: "No host here.", ended: true},
		{said: "Warning: an old CLI\r\nagents-install-ended 0 \r\n", ended: true},
		{said: "agents-install-running\n", running: true},
		{said: "workspace agent main is not connected\n"},
		{said: "agents-install-ended x y\n"},
	} {
		exit, last, ended, running := installEnded(tc.said)
		if exit != tc.exit || last != tc.last || ended != tc.ended || running != tc.running {
			t.Fatalf("%q: %d %q %t %t", tc.said, exit, last, ended, running)
		}
	}
}
