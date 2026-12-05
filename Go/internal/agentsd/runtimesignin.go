package agentsd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/creack/pty"
)

// Signing Claude, Codex or Grok in on a machine with no browser (#3349, #7716), from a client:
// the runtime's own sign-in for a headless machine runs here, and its link and code go to the
// client, which opens them in a browser of its own.
//   - Claude: `claude setup-token`, in a terminal (it is an Ink app). It gives a link; the
//     page there gives a code, which is typed back; the token it then prints is kept in the
//     root and given to Claude as CLAUDE_CODE_OAUTH_TOKEN.
//   - Codex: `codex login --device-auth`. It gives a link and a code to type there, and keeps
//     the sign-in in its own auth.json when the person has.
//   - Grok: `grok login --device-auth` (#7716). It gives a link and a code to type there, and
//     keeps the sign-in in ~/.grok/auth.json (or $GROK_HOME/auth.json when that variable is
//     already set). This daemon does not set GROK_HOME and does not copy the Mac's session.
//   - OpenCode: `opencode auth login` with OpenAI's ChatGPT Pro/Plus (headless) method (#8414).
//     It gives a link and a code to type there, and keeps the ChatGPT subscription's sign-in
//     in auth.json in the data directory the app gives OpenCode. It takes no API key here.
//   - An API key, for Claude or Codex: kept in the root for Claude, given to `codex login
//     --with-api-key` for Codex. An xAI key is XAI_API_KEY in Secrets (#7515), not this path.
//
// A Mac opens its runtime sign-in from Settings.

// headlessSignInTime is how long a device code is valid before the card gets a new one.
var headlessSignInTime = 15 * time.Minute

// codexFinishWait is how long Done waits for a device-code sign-in to see the code typed.
// A test shortens it. Codex and Grok both wait this long.
var codexFinishWait = 20 * time.Second

// headlessRuntimes are the runtimes a client signs in on a machine this way.
var headlessRuntimes = map[string]bool{"claude": true, "codex": true, "grok": true, "opencode": true}

// deviceCodeRuntime is a sign-in that prints a link and a one-time code (Codex, Grok, OpenCode).
func deviceCodeRuntime(id string) bool { return id == "codex" || id == "grok" || id == "opencode" }

type headlessSignInState struct {
	headlessMu  sync.Mutex
	headless    map[string]*headlessSignIn
	signInCards signInCardState
}

// headlessSignIn is one runtime's sign-in, running.
type headlessSignIn struct {
	id, runtimeID, url string
	cmd                *exec.Cmd
	tty                *os.File // Claude's terminal; nil for Codex
	copied             chan struct{}
	out                *signInOutput
	done               chan struct{}
	waitErr            error
	stop               context.CancelFunc
	// shown is closed when the link and code are found: the code's time starts then (#7989).
	shown chan struct{}
	// expired is set when the code's time ran out, before the sign-in is dropped (#7989).
	expired atomic.Bool
}

// signInOutput is what a sign-in has printed, the last 64 KiB of it.
type signInOutput struct {
	mu sync.Mutex
	b  []byte
}

func (o *signInOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.b = append(o.b, p...)
	if over := len(o.b) - 64<<10; over > 0 {
		o.b = o.b[over:]
	}
	return len(p), nil
}

// text is the output with a terminal's escapes taken out. A link in an OSC 8 escape keeps
// its address, which ends at the escape's BEL or ESC.
func (o *signInOutput) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	// Ink moves the cursor between words: each move is a space.
	return terminalEscape.ReplaceAllString(cursorMove.ReplaceAllString(string(o.b), " "), "")
}

var (
	terminalEscape = regexp.MustCompile(`\x1b\[[0-9;?>]*[ -/]*[@-~]`)
	cursorMove     = regexp.MustCompile(`\x1b\[[0-9]*[CG]`)
	signInError    = regexp.MustCompile(`(?i)[^\r\n]*\berror:[^\r\n]*`)
	signInLink     = regexp.MustCompile(`https://[^\s\x07\x1b"'<>]+`)
	deviceCode     = regexp.MustCompile(`\b[A-Z0-9]{4,}-[A-Z0-9]{4,}\b`)
	claudeToken    = regexp.MustCompile(`sk-ant-oat[0-9A-Za-z_-]+`)
)

func (d *Daemon) registerHeadlessSignIn() {
	On(d, wire.CallRuntimesSignInStart, func(ctx context.Context, c *Client, r wire.RuntimeRequest) (wire.RuntimeSignInStep, error) {
		return d.startHeadlessSignIn(ctx, r.RuntimeID)
	})
	On(d, wire.CallRuntimesSignInFinish, func(ctx context.Context, c *Client, r wire.RuntimeSignInFinish) (wire.RuntimeStatus, error) {
		return d.finishHeadlessSignIn(ctx, r)
	})
	On(d, wire.CallRuntimesSignInKey, func(ctx context.Context, c *Client, r wire.RuntimeSignInKey) (wire.RuntimeStatus, error) {
		return d.signInWithKey(ctx, r.RuntimeID, strings.TrimSpace(r.Key))
	})
}

// headlessRuntime is the runtime a client may sign in here, or why not.
func headlessRuntime(id string) (*runtimeDef, error) {
	if macToolsHome != "" {
		return nil, &Error{Code: CodeNotSupported, Message: "Sign this Mac's runtimes in on the Mac, in Runtimes."}
	}
	rt := runtimeByID(id)
	if rt == nil {
		return nil, &Error{Code: CodeRuntimeNotFound, Message: "There is no runtime called " + id + "."}
	}
	if !headlessRuntimes[id] {
		return nil, &Error{Code: CodeNotSupported, Message: rt.Name + " signs in on this machine from a terminal."}
	}
	return rt, nil
}

// endHeadlessSignIn ends a sign-in when its time is up or it is stopped. Only the code's own
// time gives a new card: a sign-in that fails at once must not loop. The time starts when the
// link and code are shown, not when the process starts: a slow start under load used up a
// short code's time before it printed its link, and the replacement card never came (#7989).
func (d *Daemon) endHeadlessSignIn(life context.Context, s *headlessSignIn, limit time.Duration) {
	shown := s.shown
	var expire <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-life.Done():
			s.end()
			d.dropHeadless(s)
			return
		case <-shown:
			shown = nil
			timer = time.NewTimer(limit)
			expire = timer.C
		case <-expire:
			s.expired.Store(true)
			s.end()
			d.dropHeadless(s)
			if deviceCodeRuntime(s.runtimeID) {
				d.replaceExpiredSignInCard(s.id, s.runtimeID)
			}
			return
		}
	}
}

func (d *Daemon) startHeadlessSignIn(ctx context.Context, runtimeID string) (wire.RuntimeSignInStep, error) {
	step, _, err := d.runHeadlessSignIn(ctx, runtimeID)
	return step, err
}

// runHeadlessSignIn starts a runtime's sign-in and gives back its first step and the sign-in.
func (d *Daemon) runHeadlessSignIn(ctx context.Context, runtimeID string) (wire.RuntimeSignInStep, *headlessSignIn, error) {
	rt, err := headlessRuntime(runtimeID)
	if err != nil {
		return wire.RuntimeSignInStep{}, nil, err
	}
	if err := noticeRefusal(d.orgPolicy(), runtimeID); err != nil {
		return wire.RuntimeSignInStep{}, nil, err
	}
	env, err := d.signInEnvironment(rt)
	if err != nil {
		return wire.RuntimeSignInStep{}, nil, err
	}
	var args []string
	switch runtimeID {
	case "claude":
		args = []string{"setup-token"}
	case "opencode":
		args = hostsetup.OpenCodeLoginArgs
	default:
		args = []string{"login", "--device-auth"}
	}
	cmd, err := runtimeTool(runtimeID, env, args...)
	if err != nil {
		return wire.RuntimeSignInStep{}, nil, err
	}
	d.stopHeadlessFor(runtimeID)

	limit := headlessSignInTime
	life, stop := context.WithCancel(d.ctx)
	s := &headlessSignIn{id: newSignInID(), runtimeID: runtimeID, cmd: cmd, out: &signInOutput{}, done: make(chan struct{}),
		stop: stop, shown: make(chan struct{})}
	if runtimeID == "claude" {
		// Wide, so Ink does not break the link or the token over lines.
		s.tty, err = pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 2000})
		if err == nil {
			copied := make(chan struct{})
			s.copied = copied
			d.goJob("claude sign-in output", func() { _, _ = io.Copy(s.out, s.tty); close(copied) })
		}
	} else {
		cmd.Stdout, cmd.Stderr = s.out, s.out
		err = cmd.Start()
	}
	if err != nil {
		stop()
		return wire.RuntimeSignInStep{}, nil, &Error{Code: CodeRuntimeWillNotStart, Message: rt.Name + "'s sign-in did not start: " + err.Error()}
	}
	d.goJob("runtime sign-in", func() {
		err := cmd.Wait()
		// What it printed last is read from its terminal after it has gone.
		if s.copied != nil {
			select {
			case <-s.copied:
			case <-time.After(2 * time.Second):
			}
		}
		s.waitErr = err
		close(s.done)
	})
	d.goJob("runtime sign-in time", func() { d.endHeadlessSignIn(life, s, limit) })
	d.headlessMu.Lock()
	if d.headless == nil {
		d.headless = map[string]*headlessSignIn{}
	}
	d.headless[s.id] = s
	d.headlessMu.Unlock()

	// The link comes in a second or two; Codex's code is printed under it.
	step := wire.RuntimeSignInStep{SignInID: s.id, RuntimeID: runtimeID, WantsCode: runtimeID == "claude"}
	found := s.await(ctx, 60*time.Second, func(text string) bool {
		link := signInLink.FindString(text)
		// Claude's is its authorize page, whatever else it links to.
		for _, l := range signInLink.FindAllString(text, -1) {
			if strings.Contains(l, "authorize") {
				link = l
			}
		}
		if link == "" {
			return false
		}
		if deviceCodeRuntime(runtimeID) {
			code := deviceCode.FindString(text[strings.Index(text, link)+len(link):])
			if code == "" {
				return false
			}
			step.UserCode = &code
		}
		s.url, step.URL = link, wire.URL(link)
		return true
	})
	if !found {
		s.end()
		d.dropHeadless(s)
		return wire.RuntimeSignInStep{}, nil, &Error{Code: CodeServer, Message: rt.Name + " gave no link to sign in with" + lastLine(s.out.text())}
	}
	close(s.shown)
	return step, s, nil
}

func (d *Daemon) finishHeadlessSignIn(ctx context.Context, r wire.RuntimeSignInFinish) (wire.RuntimeStatus, error) {
	d.headlessMu.Lock()
	s := d.headless[r.SignInID]
	d.headlessMu.Unlock()
	if s == nil {
		return wire.RuntimeStatus{}, Invalid("That sign-in has stopped. Start it again.")
	}
	rt := runtimeByID(s.runtimeID)
	if r.Cancel != nil && *r.Cancel {
		s.end()
		d.dropHeadless(s)
		return d.statusOf(rt), nil
	}
	if s.runtimeID == "claude" {
		code := ""
		if r.Code != nil {
			code = strings.TrimSpace(*r.Code)
		}
		if code == "" {
			return wire.RuntimeStatus{}, Invalid("Paste the code the sign-in page gave.")
		}
		before := len(s.out.text())
		// The code, then Enter by itself once Claude shows the code (#5202). Ink takes a
		// long write as a paste and drops an Enter in it: with code+"\r" in one write, a
		// real code (92 characters) waited at the prompt until the sign-in ran out.
		_, err := io.WriteString(s.tty, code)
		if err == nil {
			s.await(ctx, 2*time.Second, func(text string) bool { return len(text) > before })
			_, err = io.WriteString(s.tty, "\r")
		}
		if err != nil {
			d.dropHeadless(s)
			return wire.RuntimeStatus{}, &Error{Code: CodeServer, Message: "Claude's sign-in has stopped. Start it again."}
		}
		var token, refused string
		s.await(ctx, 90*time.Second, func(text string) bool {
			token = claudeToken.FindString(text)
			// A code it does not take is said, and then it waits for Enter to start again.
			refused = signInError.FindString(text[min(before, len(text)):])
			return token != "" || refused != ""
		})
		if token == "" && refused != "" {
			s.end()
			d.dropHeadless(s)
			return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn, Message: "Claude did not take that code: " +
				strings.TrimSpace(refused)}
		}
		if token == "" {
			select {
			case <-s.done:
				d.dropHeadless(s)
				return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn, Message: "Claude did not sign in" + lastLine(s.out.text()[min(before, len(s.out.text())):])}
			default:
				return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn, Message: "Claude did not take that code" + lastLine(s.out.text()[min(before, len(s.out.text())):])}
			}
		}
		s.end()
		d.dropHeadless(s)
		if err := d.keepClaudeSignIn("CLAUDE_CODE_OAUTH_TOKEN", token); err != nil {
			return wire.RuntimeStatus{}, err
		}
		return d.signedInHere(rt), nil
	}
	// A device code (Codex, Grok, OpenCode) waits for the person to type it. The process ends when they have.
	name := s.runtimeID
	if rt != nil && rt.Name != "" {
		name = rt.Name
	}
	select {
	case <-s.done:
	case <-time.After(codexFinishWait):
		return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn,
			Message: name + " is still waiting. Type the code at " + s.url + ", then choose Done again."}
	case <-ctx.Done():
		return wire.RuntimeStatus{}, ctx.Err()
	}
	d.dropHeadless(s)
	if s.waitErr != nil || !d.deviceSignInKept(s.runtimeID) {
		return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn, Message: name + " did not sign in" + lastLine(s.out.text())}
	}
	return d.signedInHere(rt), nil
}

// deviceSignInKept says whether this device-code sign-in left a session on the server.
// Grok's check is the session file only: an XAI_API_KEY already in the environment is not
// this sign-in (#7515).
func (d *Daemon) deviceSignInKept(runtimeID string) bool {
	switch runtimeID {
	case "codex":
		return d.ownCodexSignIn()
	case "grok":
		return grokSessionSignIn()
	case "opencode":
		return d.ownOpenCodeSignIn()
	}
	return false
}

// ownOpenCodeSignIn says whether OpenCode has the ChatGPT subscription's sign-in on this
// server, in the data directory the app gives it (#8414). An API key there is not it.
func (d *Daemon) ownOpenCodeSignIn() bool {
	return d.Store != nil && hostsetup.OpenCodeHasSubscription(d.Store.Loc.Root)
}

// signInWithKey is runtimes/signInKey: an API key for Claude (or a token from `claude
// setup-token` on another computer), or for Codex. Grok's xAI key is XAI_API_KEY in
// Secrets (#7515): this call does not store one.
func (d *Daemon) signInWithKey(ctx context.Context, runtimeID, key string) (wire.RuntimeStatus, error) {
	rt, err := headlessRuntime(runtimeID)
	if err != nil {
		return wire.RuntimeStatus{}, err
	}
	if err := noticeRefusal(d.orgPolicy(), runtimeID); err != nil {
		return wire.RuntimeStatus{}, err
	}
	if key == "" || strings.ContainsAny(key, " \t\r\n") {
		return wire.RuntimeStatus{}, Invalid("Paste the key, with nothing around it.")
	}
	if runtimeID == "claude" {
		variable := "ANTHROPIC_API_KEY"
		if strings.HasPrefix(key, "sk-ant-oat") {
			variable = "CLAUDE_CODE_OAUTH_TOKEN"
		}
		if err := d.keepClaudeSignIn(variable, key); err != nil {
			return wire.RuntimeStatus{}, err
		}
		return d.signedInHere(rt), nil
	}
	if runtimeID == "grok" {
		return wire.RuntimeStatus{}, &Error{Code: CodeNotSupported,
			Message: "An xAI key is XAI_API_KEY in Secrets. Sign Grok in with the device code."}
	}
	if runtimeID == "opencode" {
		return wire.RuntimeStatus{}, &Error{Code: CodeNotSupported,
			Message: "OpenCode signs in with your ChatGPT subscription. Sign it in with the device code."}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	env, err := d.signInEnvironment(rt)
	if err != nil {
		return wire.RuntimeStatus{}, err
	}
	cmd, err := runtimeTool(runtimeID, env, "login", "--with-api-key")
	if err != nil {
		return wire.RuntimeStatus{}, err
	}
	cmd.Stdin = strings.NewReader(key + "\n")
	out := &signInOutput{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return wire.RuntimeStatus{}, &Error{Code: CodeRuntimeWillNotStart, Message: "Codex's sign-in did not start: " + err.Error()}
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	defer stop()
	if err := cmd.Wait(); err != nil {
		return wire.RuntimeStatus{}, &Error{Code: wire.FailureNeedsSignIn, Message: "Codex did not take that key" + lastLine(out.text())}
	}
	return d.signedInHere(rt), nil
}

// signedInHere is the runtime's status once it has signed in, told to every client.
func (d *Daemon) signedInHere(rt *runtimeDef) wire.RuntimeStatus {
	d.markSignedOut(rt.ID, false) // signed in again (#7472)
	d.updateAccount(rt.ID, func(a *wire.RuntimeAccount) { a.State, a.CheckedAt = wire.RuntimeAccountStateReady, now() })
	s := d.statusOf(rt)
	Broadcast(d, wire.NotifyRuntimeChanged, s)
	d.releaseSignInHolds(rt.ID) // the turns that waited for it go now (#7609)
	return s
}

// await waits until test says yes to the output, or the sign-in ends, or the time is up.
func (s *headlessSignIn) await(ctx context.Context, limit time.Duration, test func(string) bool) bool {
	deadline := time.Now().Add(limit)
	for {
		if test(s.out.text()) {
			return true
		}
		select {
		case <-s.done:
			// What it printed last may have come with its end.
			return test(s.out.text())
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// end stops the sign-in's process, if it still runs.
func (s *headlessSignIn) end() {
	s.stop()
	select {
	case <-s.done:
	default:
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	}
	if s.tty != nil {
		_ = s.tty.Close()
	}
}

func (d *Daemon) dropHeadless(s *headlessSignIn) {
	d.headlessMu.Lock()
	if d.headless[s.id] == s {
		delete(d.headless, s.id)
	}
	d.headlessMu.Unlock()
}

// stopHeadlessFor stops a runtime's sign-in that is running: a new one takes its place.
func (d *Daemon) stopHeadlessFor(runtimeID string) {
	d.headlessMu.Lock()
	var old []*headlessSignIn
	for _, s := range d.headless {
		if s.runtimeID == runtimeID {
			old = append(old, s)
		}
	}
	d.headlessMu.Unlock()
	for _, s := range old {
		s.end()
		d.dropHeadless(s)
	}
}

func newSignInID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// lastLine is ": " and the last line a sign-in printed, or "." when it printed nothing.
func lastLine(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(terminalOSC.ReplaceAllString(lines[i], "")); l != "" {
			if len(l) > 200 {
				l = l[:200] + "…"
			}
			return ": " + l
		}
	}
	return "."
}

var terminalOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)?|[\x00-\x08\x0b-\x1f\x7f]`)

// signInEnvironment is the runtime's launch environment without the sign-in a sign-in
// replaces, and with a terminal for Claude's.
func (d *Daemon) signInEnvironment(rt *runtimeDef) ([]string, error) {
	env := without(loginEnvironment(),
		"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "XAI_API_KEY", "TERM", "BROWSER")
	if rt.ID == "codex" && macToolsHome == "" && d.Store != nil {
		home, err := d.ensureCodexHome()
		if err != nil {
			return nil, err
		}
		env = append(without(env, "CODEX_HOME"), "CODEX_HOME="+home)
	}
	if rt.ID == "opencode" && d.Store != nil {
		// The same data directory its sessions open (runtimeEnvironment), and no sign-in
		// given in the environment, so the one it keeps is the one its sessions read.
		data := d.appHomes()["opencode"]
		if err := os.MkdirAll(data, 0o700); err != nil {
			return nil, err
		}
		env = append(without(env, "XDG_DATA_HOME", "OPENCODE_AUTH_CONTENT"), "XDG_DATA_HOME="+data)
	}
	return append(env, "TERM=xterm-256color", "BROWSER=true"), nil
}

// runtimeTool is the runtime's own command line on this machine: the one its toolset
// carries (Claude's native binary in the agent SDK, Codex's codex.js run by the toolset's
// Node), else the person's own on PATH.
func runtimeTool(runtimeID string, env []string, args ...string) (*exec.Cmd, error) {
	folder := filepath.Join(toolsetFolder(runtimeID), "current")
	modules := filepath.Join(folder, "lib", "node_modules")
	switch runtimeID {
	case "claude":
		if bin := findInModules(modules, func(path string, d fs.DirEntry) bool {
			return d.Name() == "claude" && strings.HasPrefix(filepath.Base(filepath.Dir(path)), "claude-agent-sdk-linux-")
		}); bin != "" {
			return commandWith(env, bin, args...), nil
		}
	case "codex":
		if script := findInModules(modules, func(path string, d fs.DirEntry) bool {
			return d.Name() == "codex.js" && strings.HasSuffix(filepath.Dir(path), filepath.Join("@openai", "codex", "bin"))
		}); script != "" {
			return commandWith(env, filepath.Join(folder, "node", "bin", "node"), append([]string{script}, args...)...), nil
		}
	}
	if runtimeID == "opencode" {
		// The copy its sessions run: OpenCode's toolset on a server.
		if path, _, _ := runtimeByID(runtimeID).locate(); path != "" {
			return commandWith(env, path, args...), nil
		}
	}
	if path := onPath(env, runtimeID); path != "" {
		return commandWith(env, path, args...), nil
	}
	return nil, &Error{Code: CodeRuntimeNotFound, Message: runtimeByID(runtimeID).Name + "'s own command line is not on this machine, so it cannot sign in here. Install " +
		runtimeByID(runtimeID).Name + " on it first."}
}

// hasVariable says whether env sets any of names to something.
func hasVariable(env []string, names ...string) bool {
	for _, kv := range env {
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") && len(kv) > len(n)+1 {
				return true
			}
		}
	}
	return false
}

func commandWith(env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	return cmd
}

// findInModules is the first file under dir that match says is the one, and can be run
// or read; "" with none.
func findInModules(dir string, match func(string, fs.DirEntry) bool) string {
	found := ""
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return fs.SkipDir
		}
		if !d.IsDir() && match(path, d) {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// onPath is name in env's PATH, as a shell finds it; "" when it is not there.
func onPath(env []string, name string) string {
	for _, kv := range env {
		if dirs, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, dir := range strings.Split(dirs, ":") {
				p := filepath.Join(dir, name)
				if fi, err := os.Stat(p); dir != "" && err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
					return p
				}
			}
		}
	}
	return ""
}

// claudeSignInFile is where a sign-in made here keeps Claude's token or key: one line,
// VARIABLE=value, read only by this account.
func (d *Daemon) claudeSignInFile() string {
	return filepath.Join(d.Store.Loc.Root, "runtimes", "claude-sign-in")
}

// claudeSignInMost bounds claudeSignInFile (#7350): Claude's token or key is about 100 bytes. A
// longer line is refused, and the sign-in kept before stays. Neither the error nor the log has
// the value.
const claudeSignInMost = 16 << 10

func (d *Daemon) keepClaudeSignIn(variable, value string) error {
	line := variable + "=" + value + "\n"
	if len(line) > claudeSignInMost {
		return fmt.Errorf("the sign-in is %d bytes, at most %d: %w", len(line), claudeSignInMost, store.ErrLimit)
	}
	file := d.claudeSignInFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	// store-bounds: kind=secret; size=16KiB; count=1; age=until-deleted; applied=on write (a longer one is refused) (#7350)
	return os.WriteFile(file, []byte(line), 0o600)
}

// storedClaudeSignIn is the VARIABLE=value a sign-in made here kept, or "".
func (d *Daemon) storedClaudeSignIn() string {
	b, err := os.ReadFile(d.claudeSignInFile())
	if err != nil {
		return ""
	}
	kv := strings.TrimSpace(string(b))
	if name, value, ok := strings.Cut(kv, "="); !ok || value == "" || (name != "CLAUDE_CODE_OAUTH_TOKEN" && name != "ANTHROPIC_API_KEY") {
		return ""
	}
	return kv
}

// grokAuthFile is where Grok keeps the session a device-code sign-in wrote (#7716).
// GROK_HOME, when the person already set it, names the directory. This daemon never sets it,
// so a server's session stays in that server's own home and the Mac's session is not copied.
func grokAuthFile() string {
	dir := os.Getenv("GROK_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".grok")
	}
	return filepath.Join(dir, "auth.json")
}

// grokSessionSignIn says whether Grok's session file is on this machine. It does not read it.
func grokSessionSignIn() bool {
	_, err := os.Stat(grokAuthFile())
	return err == nil
}

// ownGrokSignIn says whether this machine can run Grok: a session file, or an xAI key already
// in the environment. The key is not written here (#7515).
func ownGrokSignIn() bool {
	return os.Getenv("XAI_API_KEY") != "" || grokSessionSignIn()
}

// noteSignIn says on a server's Claude, Codex, Grok or OpenCode whether it is signed in on the machine.
func (d *Daemon) noteSignIn(s *wire.RuntimeStatus) {
	if macToolsHome != "" || s.Availability.Available == nil || !headlessRuntimes[s.Runtime.ID] {
		return
	}
	var in wire.RuntimeSignIn
	switch s.Runtime.ID {
	case "claude":
		in.SignedIn = ownClaudeSignIn() || d.storedClaudeSignIn() != ""
	case "codex":
		in.SignedIn = d.ownCodexSignIn()
	case "grok":
		in.SignedIn = ownGrokSignIn()
	case "opencode":
		in.SignedIn = d.ownOpenCodeSignIn()
	}
	if d.signedOutHere(s.Runtime.ID) {
		in.SignedIn = false // its sign-in here ended (#7472)
	}
	s.SignIn = &in
}
