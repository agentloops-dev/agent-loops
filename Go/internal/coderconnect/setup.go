package coderconnect

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Set up a guided Coder provider's workspace from the carrier (#9831, epic #7791, "Set up"):
// coder_ready starts the operation's workspace when it is stopped and waits for its build and
// a connected agent (with UntilBuilt, for its build only, so that the step can say it waits
// for the agent; #10560); coder_install checks, just before the tunnel, that the workspace's name
// still names its UUID, then runs `coder ssh` twice: an SSH check, then the control plane's
// install line, sent on stdin and left running in the workspace; coder_install_watch then waits,
// over one more coder ssh, for that line to end, and says its exit status and the last line of
// its log (#9892): a failed install fails the step. The Coder CLI owns the SSH
// transport. Its deployment and token are only in the child's environment, with a CLI config
// folder of its own that is deleted after: never in argv, the global CLI config, an SSH
// config, the install line or the workspace.

// The bounds of a set-up (#7791, "bounded connect and execution times").
const (
	// ReadyWait is the longest a build and its agent are waited for.
	ReadyWait = 10 * time.Minute
	// CheckWait is the longest the SSH check may take, connect included.
	CheckWait = 90 * time.Second
	// InstallWait is the longest the install line takes to begin in the workspace.
	InstallWait = 2 * time.Minute
	// InstallRunWait is the longest coder_install_watch waits for the install line to end.
	InstallRunWait = 10 * time.Minute
	// outputMost is the most of a coder ssh's output that is kept, for its words.
	outputMost = 4 << 10
	pollFirst  = 2 * time.Second
	pollMost   = 10 * time.Second
)

// The failures of a set-up, beside the connection's.
const (
	BuildFailed = "build_failed"
	NoAgent     = "no_agent"
	SSHFailed   = "ssh_failed"
	NoCLI       = "no_cli"
	Renamed     = "renamed"
	// InstallFailed is an install line that ended with an error in the workspace (#9892).
	InstallFailed = "install_failed"
)

// SetupAsk is coder_ready's and coder_install's arguments: the operation's bound workspace.
// UntilBuilt (coder_ready only) returns once the build runs, before its agent connects; an
// older carrier ignores it and waits for the agent (#10560). Command (coder_install only) is
// the control plane's install line with its host code: sent on stdin, never in argv, never
// logged.
type SetupAsk struct {
	Operation  string `json:"operation"`
	Workspace  string `json:"workspace"`
	Name       string `json:"name"`
	Owner      string `json:"owner,omitempty"`
	Agent      string `json:"agent,omitempty"`
	UntilBuilt bool   `json:"untilBuilt,omitempty"`
	Command    string `json:"command,omitempty"`
}

// SetupResult is what coder_ready and coder_install found. Started says coder_ready asked
// Coder to start a stopped workspace. Built says its build runs (coder_ready with UntilBuilt
// only), with Agent empty while no agent is connected yet. Checked says the SSH check passed; Installing, that
// the install line began in the workspace. Ended (coder_install_watch only) says the install
// line ended, with its exit status in Exit; a failed one has the last line of its log in Reason.
type SetupResult struct {
	Name       string `json:"name,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Target     string `json:"target,omitempty"`
	BuildID    string `json:"buildId,omitempty"`
	Build      int    `json:"build,omitempty"`
	Template   string `json:"template,omitempty"`
	Started    bool   `json:"started,omitempty"`
	Built      bool   `json:"built,omitempty"`
	Checked    bool   `json:"checked,omitempty"`
	Installing bool   `json:"installing,omitempty"`
	Ended      bool   `json:"ended,omitempty"`
	Exit       int    `json:"exit,omitempty"`
	Code       string `json:"code,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func setupFailed(out *SetupResult, err error) SetupResult {
	out.Reason = err.Error()
	var f *Failure
	if errors.As(err, &f) {
		out.Code = f.Code
	}
	return *out
}

// agentInfo is a workspace agent as Coder's API gives it.
type agentInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Status         string `json:"status"`
	LifecycleState string `json:"lifecycle_state"`
}

// buildInfo is a workspace's latest build with its agents and its job's error.
type buildInfo struct {
	ID          string `json:"id"`
	BuildNumber int    `json:"build_number"`
	Status      string `json:"status"`
	Transition  string `json:"transition"`
	Job         struct {
		Error string `json:"error"`
	} `json:"job"`
	Resources []struct {
		Agents []agentInfo `json:"agents"`
	} `json:"resources"`
}

type setupWorkspace struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	OwnerID      string    `json:"owner_id"`
	OwnerName    string    `json:"owner_name"`
	TemplateName string    `json:"template_name"`
	LatestBuild  buildInfo `json:"latest_build"`
}

func (c *Client) setupWorkspace(ctx context.Context, id string) (setupWorkspace, error) {
	var w setupWorkspace
	err := c.do(ctx, http.MethodGet, "/api/v2/workspaces/"+url.PathEscape(id), nil, &w)
	return w, err
}

// startBuild asks Coder to start the workspace: one build, never a second while one runs.
func (c *Client) startBuild(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/v2/workspaces/"+url.PathEscape(id)+"/builds",
		map[string]string{"transition": "start"}, nil)
}

// agentOf is the workspace's agent called name, else the only one, else the first
// connected one by name; nil with none.
func agentOf(b *buildInfo, name string) *agentInfo {
	var all []agentInfo
	for _, r := range b.Resources {
		all = append(all, r.Agents...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	for i := range all {
		if name != "" && all[i].Name == name {
			return &all[i]
		}
	}
	if name != "" || len(all) == 0 {
		return nil
	}
	for i := range all {
		if all[i].Status == "connected" {
			return &all[i]
		}
	}
	return &all[0]
}

// bound is the workspace the operation is bound to, read by its UUID: the account's own.
func (c *Carrier) bound(ctx context.Context, client *Client, cred *Credential, ask *SetupAsk) (setupWorkspace, error) {
	if ask.Workspace == "" {
		return setupWorkspace{}, errors.New("the set-up names no workspace")
	}
	if ask.Owner != "" && ask.Owner != cred.UserID {
		return setupWorkspace{}, errors.New("that set-up is for another Coder account: connect that account")
	}
	w, err := client.setupWorkspace(ctx, ask.Workspace)
	if s := status(err); s == http.StatusNotFound || s == http.StatusForbidden {
		return w, failure(Unknown, "Coder shows no workspace %s for this account: it was deleted, or the account can no longer see it.", ask.Name)
	}
	if err != nil {
		return w, coderFailure(client, err, "read the workspace")
	}
	if w.OwnerID != cred.UserID {
		return w, failure(NeedsPermission, "The workspace %s is not this Coder account's own.", w.Name)
	}
	return w, nil
}

// NoAgentWords is a running build whose template makes no Coder agent (#10560).
const NoAgentWords = "The template makes no Coder agent, so Dragon Rider cannot reach the workspace."

// readyNext is what a workspace's latest build says Ready does next: return with its
// connected agent, fail, start it, or wait (built when the build runs).
type readyNext struct {
	agent string
	err   error
	start bool
	built bool
}

func agentCount(b *buildInfo) int {
	n := 0
	for _, r := range b.Resources {
		n += len(r.Agents)
	}
	return n
}

func readyStep(b *buildInfo, agentName string, started bool) readyNext {
	switch {
	case b.Transition == "start" && b.Status == "running":
		if agentCount(b) == 0 {
			// No agent will ever connect: say so now, not after ReadyWait.
			return readyNext{err: failure(NoAgent, NoAgentWords)}
		}
		if a := agentOf(b, agentName); a != nil && a.Status == "connected" {
			return readyNext{agent: a.Name, built: true}
		}
		return readyNext{built: true}
	case b.Transition == "start" && (b.Status == "failed" || b.Status == "canceled"):
		words := strings.TrimSpace(b.Job.Error)
		if words == "" {
			words = "it " + b.Status
		}
		return readyNext{err: failure(BuildFailed, "Coder: “%s” Build #%d failed.", cut(words, 512), b.BuildNumber)}
	case b.Transition == "delete":
		return readyNext{err: failure(Unknown, "Coder is deleting the workspace.")}
	case b.Transition == "stop" && (b.Status == "stopped" || b.Status == "failed" || b.Status == "canceled"),
		b.Transition == "start" && b.Status == "stopped":
		if started {
			return readyNext{err: failure(BuildFailed, "The workspace stopped again while it was starting.")}
		}
		return readyNext{start: true}
	}
	return readyNext{}
}

// Ready starts the operation's workspace when it is stopped (with no second build while one
// runs) and waits, with a bounded backoff and at most ReadyWait, until its build runs and an
// agent is connected; with ask.UntilBuilt, only until its build runs.
func (c *Carrier) Ready(ctx context.Context, provider string, ask *SetupAsk) SetupResult {
	ctx, cancel := context.WithTimeout(ctx, ReadyWait)
	defer cancel()
	client, cred, err := c.client(ctx, provider)
	if err != nil {
		return setupFailed(&SetupResult{}, err)
	}
	poll := c.Poll
	if poll <= 0 {
		poll = pollFirst
	}
	out := SetupResult{Name: ask.Name}
	for {
		w, err := c.bound(ctx, client, cred, ask)
		if err != nil {
			return setupFailed(&out, err)
		}
		b := &w.LatestBuild
		out.Name, out.BuildID, out.Build, out.Template = w.Name, b.ID, b.BuildNumber, w.TemplateName
		switch next := readyStep(b, ask.Agent, out.Started); {
		case next.agent != "":
			out.Agent, out.Built = next.agent, ask.UntilBuilt
			return out
		case next.built && ask.UntilBuilt:
			out.Built = true
			return out
		case next.err != nil:
			return setupFailed(&out, next.err)
		case next.start:
			if err := client.startBuild(ctx, w.ID); err != nil && status(err) != http.StatusConflict {
				return setupFailed(&out, coderFailure(client, err, "start "+w.Name))
			} else if err == nil {
				// A 409 is another build begun meanwhile: it is waited for, not doubled.
				out.Started = true
				continue
			}
		}
		select {
		case <-ctx.Done():
			agent := "an agent"
			if ask.Agent != "" {
				agent = "the agent “" + ask.Agent + "”"
			}
			return setupFailed(&out, failure(NoAgent, "%s did not have %s connected to %s within %s.", out.Name, agent,
				client.Deployment, ReadyWait))
		case <-time.After(poll):
		}
		poll = min(poll*2, pollMost)
	}
}

// Install checks that the workspace's name still names its UUID, then checks SSH from here
// with coder ssh, and, when it works, begins the install line in the workspace. A failed
// check never begins the install.
func (c *Carrier) Install(ctx context.Context, provider string, ask *SetupAsk) SetupResult {
	out := SetupResult{Name: ask.Name, Agent: ask.Agent}
	if strings.TrimSpace(ask.Command) == "" {
		return setupFailed(&out, errors.New("the set-up sent no install line"))
	}
	run, err := c.tunnel(ctx, provider, ask, &out)
	if err != nil {
		return setupFailed(&out, err)
	}
	defer run.close()
	marker, err := randomMarker()
	if err != nil {
		return setupFailed(&out, err)
	}
	said, err := run.ssh(ctx, CheckWait, "echo "+marker, nil)
	if err != nil || !strings.Contains(said, marker) {
		return setupFailed(&out, failure(SSHFailed, "%s", run.words(said, err)))
	}
	out.Checked = true
	said, err = run.ssh(ctx, InstallWait, "sh -s", strings.NewReader(installScript(ask.Command)))
	if err != nil || !strings.Contains(said, installBegan) {
		return setupFailed(&out, failure(SSHFailed, "%s", run.words(said, err)))
	}
	out.Installing = true
	return out
}

// Watch waits, at most InstallRunWait, for the install line that Install began to end in the
// workspace, and says how it ended (#9892): Ended with its exit status, and for a failure the
// last line of its log. A line still running at the end is neither ended nor failed.
func (c *Carrier) Watch(ctx context.Context, provider string, ask *SetupAsk) SetupResult {
	out := SetupResult{Name: ask.Name, Agent: ask.Agent}
	run, err := c.tunnel(ctx, provider, ask, &out)
	if err != nil {
		return setupFailed(&out, err)
	}
	defer run.close()
	said, err := run.ssh(ctx, CheckWait+InstallRunWait, "sh -s", strings.NewReader(watchScript(InstallRunWait)))
	exit, last, ended, running := installEnded(said)
	switch {
	case running:
		return out
	case !ended:
		return setupFailed(&out, failure(SSHFailed, "%s", run.words(said, err)))
	}
	out.Ended, out.Exit = true, exit
	if exit != 0 {
		words := strings.TrimSpace(run.hide(last))
		if words == "" {
			words = fmt.Sprintf("the install ended with status %d and said nothing", exit)
		}
		out.Code, out.Reason = InstallFailed, cut(words, 512)
	}
	return out
}

// sshRun is one tunnel's coder ssh: the CLI, the target and an environment with a CLI config
// folder of its own, deleted by close.
type sshRun struct {
	cli, target, token, folder string
	env                        []string
}

func (r *sshRun) close() { _ = os.RemoveAll(r.folder) }

func (r *sshRun) ssh(ctx context.Context, limit time.Duration, command string, stdin io.Reader) (string, error) {
	return runCoderSSH(ctx, r.cli, r.env, r.target, limit, command, stdin)
}

func (r *sshRun) words(said string, err error) string { return sshWords(said, err, r.token) }

func (r *sshRun) hide(words string) string {
	if r.token == "" {
		return words
	}
	return strings.ReplaceAll(words, r.token, "[token]")
}

// tunnel finds the operation's workspace and checks, just before the tunnel, that its name
// still names its UUID and its agent is connected; out gets the name, agent and target.
func (c *Carrier) tunnel(ctx context.Context, provider string, ask *SetupAsk, out *SetupResult) (*sshRun, error) {
	client, cred, err := c.client(ctx, provider)
	if err != nil {
		return nil, err
	}
	cli := c.cli()
	if cli == "" {
		return nil, failure(NoCLI, "The Coder CLI is not on this machine: install coder, then Re-run.")
	}
	w, err := c.bound(ctx, client, cred, ask)
	if err != nil {
		return nil, err
	}
	// The name the tunnel goes to must still be this UUID's: a renamed or replaced
	// workspace needs a fresh lookup.
	named, err := client.WorkspaceByName(ctx, cred.UserID, w.Name)
	if err != nil || named.ID != w.ID {
		return nil, failure(Renamed, "The workspace %s is no longer the one this set-up chose: it was renamed or replaced in Coder.", w.Name)
	}
	agent := agentOf(&w.LatestBuild, ask.Agent)
	if agent == nil || agent.Status != "connected" {
		name := ask.Agent
		if agent != nil {
			name = agent.Name
		}
		return nil, failure(NoAgent, "the workspace agent “%s” is not connected to %s", name, client.Deployment)
	}
	out.Name, out.Agent = w.Name, agent.Name
	out.Target = w.Name + "." + agent.Name
	if cred.Username != "" {
		out.Target = cred.Username + "/" + out.Target
	}
	folder, err := os.MkdirTemp("", "agents-coder-")
	if err != nil {
		return nil, err
	}
	return &sshRun{cli: cli, target: out.Target, token: client.Token, folder: folder,
		env: sshEnvironment(client.Deployment, client.Token, folder)}, nil
}

// cli is the Coder CLI here: the carrier's own finder, else coder on PATH.
func (c *Carrier) cli() string {
	if c.CLI != nil {
		return c.CLI()
	}
	if path, err := exec.LookPath("coder"); err == nil {
		return path
	}
	return ""
}

// sshEnvironment is coder ssh's whole environment: the deployment and the token, a CLI
// config folder and home of its own, and only the carrier's PATH, locale and trust roots.
func sshEnvironment(deployment, token, folder string) []string {
	env := []string{"CODER_URL=" + deployment, "CODER_SESSION_TOKEN=" + token, "CODER_CONFIG_DIR=" + folder,
		"HOME=" + folder, "XDG_CONFIG_HOME=" + folder, "XDG_CACHE_HOME=" + folder, "CODER_SSH_DISABLE_AUTOSTART=true"}
	for _, name := range []string{"PATH", "LANG", "LC_ALL", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// runCoderSSH is one `coder ssh --disable-autostart target -- command`, with stdin, for at
// most limit; its output, cut.
func runCoderSSH(ctx context.Context, cli string, env []string, target string, limit time.Duration, command string, stdin io.Reader) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "ssh", "--disable-autostart", target, "--", command) //nolint:gosec // G204: the Coder CLI with a target from Coder's API and a fixed command
	cmd.Env = env
	cmd.Dir = os.TempDir()
	cmd.Stdin = stdin
	if stdin == nil {
		cmd.Stdin = strings.NewReader("")
	}
	var output limited
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("coder ssh did not finish within %s", limit)
	}
	return output.String(), err
}

// sshWords is what a failed coder ssh says, with the token taken out.
func sshWords(said string, err error, token string) string {
	words := strings.TrimSpace(said)
	if token != "" {
		words = strings.ReplaceAll(words, token, "[token]")
	}
	if len(words) > 512 {
		words = "…" + words[len(words)-512:]
	}
	switch {
	case words != "" && err != nil:
		return words + " (" + err.Error() + ")"
	case words != "":
		return words
	case err != nil:
		return err.Error()
	}
	return "coder ssh said nothing"
}

// limited keeps the last outputMost bytes written to it.
type limited struct{ buf bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	l.buf.Write(p)
	if extra := l.buf.Len() - outputMost; extra > 0 {
		l.buf.Next(extra)
	}
	return len(p), nil
}

func (l *limited) String() string { return strings.ToValidUTF8(l.buf.String(), "") }

func randomMarker() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "agents-ssh-check-" + hex.EncodeToString(b), nil
}

// installBegan is what the install script says once the install line runs on its own.
const installBegan = "agents-install-began"

// installScript is the workspace's side of coder_install, read from stdin: it keeps the
// install line in a file only its user reads, and runs it in a session of its own that
// outlives this coder ssh. The file is deleted when the line ends, and its exit status is
// written to ~/.agents-coder/install.status (#9892); its output is in
// ~/.agents-coder/install.log.
func installScript(command string) string {
	return `set -e
umask 077
d="$HOME/.agents-coder"
mkdir -p "$d"
f="$d/install-$$.sh"
s="$d/install.status"
rm -f "$s"
cat > "$f" <<'AGENTS_INSTALL_LINE'
` + command + `
AGENTS_INSTALL_LINE
run='sh "$1"; e=$?; rm -f "$1"; echo "$e" > "$2.new" && mv -f "$2.new" "$2"'
if command -v setsid >/dev/null 2>&1; then
  setsid sh -c "$run" sh "$f" "$s" > "$d/install.log" 2>&1 < /dev/null &
else
  nohup sh -c "$run" sh "$f" "$s" > "$d/install.log" 2>&1 < /dev/null &
fi
echo ` + installBegan + `
`
}

// What the watch script says: the install line ended (its status and the last line of its
// log follow), or it still runs.
const (
	installEndedWord   = "agents-install-ended"
	installRunningWord = "agents-install-running"
)

// watchScript is the workspace's side of coder_install_watch, read from stdin: it waits, at
// most limit, for the install line's status, then says it with the log's last line.
func watchScript(limit time.Duration) string {
	return `d="$HOME/.agents-coder"
s="$d/install.status"
n=` + strconv.Itoa(int(limit.Seconds())) + `
while [ ! -s "$s" ] && [ "$n" -gt 0 ]; do sleep 1; n=$((n-1)); done
if [ -s "$s" ]; then
  last=$(grep -v '^[[:space:]]*$' "$d/install.log" 2>/dev/null | tail -n 1)
  echo "` + installEndedWord + ` $(tr -d ' 
' < "$s") $last"
else
  echo ` + installRunningWord + `
fi
`
}

// installEnded reads the watch script's words: the install line's exit status and its log's
// last line when it ended, or that it still runs. Neither is a watch that did not run.
func installEnded(said string) (exit int, last string, ended, running bool) {
	for line := range strings.Lines(said) {
		line = strings.TrimRight(line, "\r\n")
		if line == installRunningWord {
			return 0, "", false, true
		}
		rest, ok := strings.CutPrefix(line, installEndedWord+" ")
		if !ok {
			continue
		}
		status, words, _ := strings.Cut(rest, " ")
		n, err := strconv.Atoi(status)
		if err != nil {
			continue
		}
		return n, words, true, false
	}
	return 0, "", false, false
}
