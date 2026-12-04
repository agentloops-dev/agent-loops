package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A server's Claude and Codex signed in from a client (#3349), with fakes of their own
// command lines on the PATH: the link and code each gives, the code typed back, a key, and
// what the status says before and after.

const fakeClaudeTool = `#!/bin/sh
[ "$1" = setup-token ] || exit 2
stty raw -echo 2>/dev/null
printf 'Browser did not open? Use the url below to sign in:\n\n\033]8;;https://claude.ai/oauth/authorize?code=true&state=x\007https://claude.ai/oauth/authorize?code=true&state=x\033]8;;\007\n\nPaste code here if prompted > '
# As Claude's Ink prompt (#5202): a chunk with text in it is a paste, and an Enter in a
# paste is dropped; only an Enter by itself submits. Each chunk shows as a star.
cr=$(printf '\r'); code=
while :; do
  chunk=$(dd bs=512 count=1 2>/dev/null)
  [ "$chunk" = "$cr" ] && break
  code="$code$(printf '%s' "$chunk" | tr -d '\r')"
  printf '*'
done
good=good; [ -f "$HOME/claude-good-code" ] && good=$(cat "$HOME/claude-good-code")
if [ "$code" = "$good" ]; then
  printf '\n\033[32mLong-lived authentication token created\033[0m\n\nsk-ant-oat01-abc_DEF-123\n'
  sleep 30
else
  printf '\n\033[38;5;211mOAuth\033[7Gerror:\033[14GThat code was not accepted.\033[0m\n\033[1C\033[1BPress Enter to retry.\n'
  sleep 30
fi
`

const fakeCodexTool = `#!/bin/sh
case "$1 $2" in
"login --device-auth")
  printf '\033[1mFollow these steps\033[0m\n1. Open this link\n   \033[94mhttps://auth.openai.com/codex/device\033[0m\n2. Enter this one-time code \033[90m(expires in 15 minutes)\033[0m\n   \033[94mABCD-EFGH1\033[0m\n'
  while [ ! -f "$HOME/entered" ]; do sleep 0.1; done
  home=${CODEX_HOME:-$HOME/.codex}; mkdir -p "$home" && echo '{}' > "$home/auth.json"
  echo 'Successfully logged in' ;;
"login --with-api-key")
  read k
  [ "$k" = sk-good ] || { echo 'That key was refused' >&2; exit 1; }
  mkdir -p "$HOME/.codex" && echo '{}' > "$HOME/.codex/auth.json" ;;
*) exit 2 ;;
esac
`

// fakeGrokTool is `grok login --device-auth` as measured: a link, then the same code again,
// then a wait. The session file is $GROK_HOME/auth.json when that variable is already set,
// else $HOME/.grok/auth.json. The fake does not set GROK_HOME.
const fakeGrokTool = `#!/bin/sh
case "$1 $2" in
"login --device-auth")
  printf 'To sign in, open this URL in your browser:\n\n  https://accounts.x.ai/oauth2/device?user_code=2XA5-5PJM\n\nConfirm this code in your browser:\n\n  2XA5-5PJM\n\nWaiting for authorization...\n'
  while [ ! -f "$HOME/entered" ]; do sleep 0.1; done
  home=${GROK_HOME:-$HOME/.grok}; mkdir -p "$home" && echo '{}' > "$home/auth.json"
  echo 'Successfully logged in' ;;
*) exit 2 ;;
esac
`

// fakeOpenCodeTool is `opencode auth login --provider openai --method "ChatGPT Pro/Plus
// (headless)"` as measured on OpenCode 1.19.6 (#8414): a link and a code in its prompt's frame,
// then a wait. It keeps the ChatGPT sign-in in $XDG_DATA_HOME/opencode/auth.json.
const fakeOpenCodeTool = `#!/bin/sh
[ "$1 $2 $3 $4 $5" = "auth login --provider openai --method" ] && [ "$6" = "ChatGPT Pro/Plus (headless)" ] || exit 2
[ -n "$XDG_DATA_HOME" ] && [ -z "$OPENCODE_AUTH_CONTENT" ] || exit 3
printf '\033[0m\n\342\224\214  Add credential\n\342\224\202\n\342\227\217  Go to: https://auth.openai.com/codex/device\n\342\224\202\n\342\227\217  Enter code: Q7RT-K2MX9\n\342\224\202\n'
while [ ! -f "$HOME/entered" ]; do printf '\342\227\222  Waiting for authorization\033[999D\033[J'; sleep 0.1; done
mkdir -p "$XDG_DATA_HOME/opencode" && echo '{"openai":{"type":"oauth","access":"a","refresh":"r","expires":1}}' > "$XDG_DATA_HOME/opencode/auth.json"
echo 'Login successful'
`

// fakeSignInTools puts fake claude, codex, grok and opencode in a fresh home's ~/.local/bin and gives
// back the home. That folder is the whole login shell PATH, so searchPaths finds the fakes
// before any folder a real claude, codex or grok is in: the real login shell keeps this
// process's PATH, the person's ~/.local/bin among it, and a test that took the real codex
// started its device sign-in from the person's home (#5341).
func fakeSignInTools(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	t.Setenv("PATH", bin+":/usr/bin:/bin:/usr/sbin:/sbin")
	oldShell := loginShellPath
	loginShellPath = func(string) []string { return []string{bin} }
	resetShellPath := func() { shellPath.Lock(); shellPath.key = ""; shellPath.Unlock() }
	resetShellPath()
	t.Cleanup(func() { loginShellPath = oldShell; resetShellPath() })
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GROK_HOME", "")
	for _, v := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "XAI_API_KEY"} {
		t.Setenv(v, "")
	}
	must(t, os.MkdirAll(bin, 0o755))                                                       //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaudeTool), 0o755))     //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(bin, "codex"), []byte(fakeCodexTool), 0o755))       //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(bin, "grok"), []byte(fakeGrokTool), 0o755))         //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(bin, "opencode"), []byte(fakeOpenCodeTool), 0o755)) //nolint:gosec // G306: a fake command must run
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OPENCODE_AUTH_CONTENT", "")
	return home
}

// asAServer makes a daemon started on a Mac (CI's go-darwin) act as a server: a Mac signs
// its runtimes in on the Mac.
func asAServer(t *testing.T) {
	setFor(t, &macToolsHome, "")
}

func statusFor(t *testing.T, c *conn, id int, runtimeID string) wire.RuntimeStatus {
	t.Helper()
	var list []wire.RuntimeStatus
	mustUnmarshal(t, c.call(t, id, "runtimes/list", map[string]any{}), &list)
	for _, s := range list {
		if s.Runtime.ID == runtimeID {
			return s
		}
	}
	t.Fatalf("no %s in %+v", runtimeID, list)
	return wire.RuntimeStatus{}
}

func TestSigningClaudeInOnAServer(t *testing.T) {
	fakeRuntimes(t)
	fakeSignInTools(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)

	if s := statusFor(t, c, 1, "claude"); s.SignIn == nil || s.SignIn.SignedIn {
		t.Fatalf("before: %+v", s.SignIn)
	}
	if s := statusFor(t, c, 2, "grok"); s.SignIn == nil || s.SignIn.SignedIn {
		t.Fatalf("grok before a sign-in: %+v", s.SignIn)
	}

	var step wire.RuntimeSignInStep
	mustUnmarshal(t, c.call(t, 3, "runtimes/signInStart", map[string]any{"runtimeID": "claude"}), &step)
	if string(step.URL) != "https://claude.ai/oauth/authorize?code=true&state=x" || !step.WantsCode || step.UserCode != nil {
		t.Fatalf("%+v", step)
	}
	if e := c.callError(t, 4, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}); e.Code != CodeInvalidParams {
		t.Fatalf("no code: %+v", e)
	}
	e := c.callError(t, 5, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "code": "bad"})
	if e.Code != wire.FailureNeedsSignIn || e.Message != "Claude did not take that code: OAuth error: That code was not accepted." {
		t.Fatalf("bad code: %+v", e)
	}

	mustUnmarshal(t, c.call(t, 6, "runtimes/signInStart", map[string]any{"runtimeID": "claude"}), &step)
	var s wire.RuntimeStatus
	mustUnmarshal(t, c.call(t, 7, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "code": " good\n"}), &s)
	if s.SignIn == nil || !s.SignIn.SignedIn {
		t.Fatalf("after: %+v", s.SignIn)
	}
	if got := d.storedClaudeSignIn(); got != "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-abc_DEF-123" {
		t.Fatalf("kept %q", got)
	}
	if fi, _ := os.Stat(d.claudeSignInFile()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// Claude starts with it.
	l, err := d.launchFor(runtimeByID("claude"), t.TempDir())
	if err != nil || !hasVariable(l.Env, "CLAUDE_CODE_OAUTH_TOKEN") {
		t.Fatalf("%v %v", err, l.Env)
	}
	if e := c.callError(t, 8, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "code": "good"}); e.Code != CodeInvalidParams {
		t.Fatalf("finished twice: %+v", e)
	}

	// A key replaces it; one with spaces in it is refused.
	if e := c.callError(t, 9, "runtimes/signInKey", map[string]any{"runtimeID": "claude", "key": "sk ant"}); e.Code != CodeInvalidParams {
		t.Fatalf("%+v", e)
	}
	c.call(t, 10, "runtimes/signInKey", map[string]any{"runtimeID": "claude", "key": " sk-ant-api03-xyz "})
	if got := d.storedClaudeSignIn(); got != "ANTHROPIC_API_KEY=sk-ant-api03-xyz" {
		t.Fatalf("kept %q", got)
	}
}

func TestAServersCodexUsesItsPrivateHome(t *testing.T) {
	fakeRuntimes(t)
	fakeSignInTools(t)
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)

	got, err := d.withRuntimeOwnEnv(runtimeByID("codex"), t.TempDir(), nil, []string{"CODEX_HOME=/outside"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(d.Store.Loc.Root, "runtimes", "codex", "home")
	if !strings.Contains(strings.Join(got, "\n"), "CODEX_HOME="+want) {
		t.Fatalf("Codex home not isolated: %q", got)
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("Codex home mode %o, want 700", info.Mode().Perm())
	}
	if ownCodexSignIn() {
		t.Fatal("the daemon-owned sign-in was confused with ~/.codex")
	}
}

// A code as long as a real one (#5331). The code platform.claude.com gives is 92
// characters, letters, digits, "-", "_" and a "#" before the state; #5202 was such a code
// waiting at Claude's prompt, because its Enter came in the same write and Claude took it
// as a paste. The fake takes only the whole code, so a code cut short or run together with
// its Enter fails here as it failed on a server. No Claude account or person is needed;
// Alex's real code is checked once a release (the release skill).
func TestSigningClaudeInWithACodeAsLongAsARealOne(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	code := strings.Repeat("aB3-_x9Z", 6) + "Qw7#" + strings.Repeat("st4T-_e9", 5)
	if len(code) != 92 {
		t.Fatalf("the code is %d characters, not 92", len(code))
	}
	must(t, os.WriteFile(filepath.Join(home, "claude-good-code"), []byte(code), 0o600))
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)

	var step wire.RuntimeSignInStep
	mustUnmarshal(t, c.call(t, 1, "runtimes/signInStart", map[string]any{"runtimeID": "claude"}), &step)
	if !step.WantsCode {
		t.Fatalf("%+v", step)
	}
	// Cut short, it is refused: the fake compares the whole code.
	e := c.callError(t, 2, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "code": code[:91]})
	if e.Code != wire.FailureNeedsSignIn || !strings.Contains(e.Message, "not accepted") {
		t.Fatalf("a code cut short: %+v", e)
	}

	mustUnmarshal(t, c.call(t, 3, "runtimes/signInStart", map[string]any{"runtimeID": "claude"}), &step)
	var s wire.RuntimeStatus
	mustUnmarshal(t, c.call(t, 4, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "code": code + "\n"}), &s)
	if s.SignIn == nil || !s.SignIn.SignedIn {
		t.Fatalf("after the long code: %+v", s.SignIn)
	}
	if got := d.storedClaudeSignIn(); got != "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-abc_DEF-123" {
		t.Fatalf("kept %q", got)
	}
	if fi, _ := os.Stat(d.claudeSignInFile()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestSigningCodexInOnAServer(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	setFor(t, &codexFinishWait, 200*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)

	var step wire.RuntimeSignInStep
	mustUnmarshal(t, c.call(t, 1, "runtimes/signInStart", map[string]any{"runtimeID": "codex"}), &step)
	if string(step.URL) != "https://auth.openai.com/codex/device" || step.UserCode == nil || *step.UserCode != "ABCD-EFGH1" || step.WantsCode {
		t.Fatalf("%+v", step)
	}
	e := c.callError(t, 2, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID})
	if e.Code != wire.FailureNeedsSignIn || !strings.Contains(e.Message, "still waiting") {
		t.Fatalf("too soon: %+v", e)
	}
	must(t, os.WriteFile(filepath.Join(home, "entered"), nil, 0o600))
	// Done again until Codex has seen the code: a loaded runner can take longer than one
	// short wait (#3634).
	var s wire.RuntimeStatus
	for id, deadline := 100, time.Now().Add(15*time.Second); ; id++ {
		c.send(requestLine(id, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}))
		var m message
		mustUnmarshal(t, []byte(c.answer(t, id)), &m)
		if m.Error == nil {
			mustUnmarshal(t, m.Result, &s)
			break
		}
		if !strings.Contains(m.Error.Message, "still waiting") || time.Now().After(deadline) {
			t.Fatalf("after entering the code: %+v", m.Error)
		}
	}
	if s.SignIn == nil || !s.SignIn.SignedIn {
		t.Fatalf("after: %+v", s.SignIn)
	}

	os.RemoveAll(filepath.Join(home, ".codex"))
	if e := c.callError(t, 4, "runtimes/signInKey", map[string]any{"runtimeID": "codex", "key": "sk-bad"}); e.Code != wire.FailureNeedsSignIn ||
		!strings.Contains(e.Message, "That key was refused") {
		t.Fatalf("%+v", e)
	}
	mustUnmarshal(t, c.call(t, 5, "runtimes/signInKey", map[string]any{"runtimeID": "codex", "key": "sk-good"}), &s)
	if !s.SignIn.SignedIn {
		t.Fatalf("key: %+v", s.SignIn)
	}

	// Cancel stops one that is waiting.
	mustUnmarshal(t, c.call(t, 6, "runtimes/signInStart", map[string]any{"runtimeID": "codex"}), &step)
	c.call(t, 7, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID, "cancel": true})
	if e := c.callError(t, 8, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}); e.Code != CodeInvalidParams {
		t.Fatalf("%+v", e)
	}
}

func TestOnlyClaudeCodexAndGrokSignInThisWay(t *testing.T) {
	fakeRuntimes(t)
	fakeSignInTools(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	if e := c.callError(t, 1, "runtimes/signInStart", map[string]any{"runtimeID": "cursor"}); e.Code != CodeNotSupported {
		t.Fatalf("%+v", e)
	}
}

// #7716: a server's Grok signs in with a device code. The session stays in ~/.grok/auth.json.
// The daemon does not set GROK_HOME and does not keep an xAI key from this call.
func TestSigningGrokInOnAServer(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	setFor(t, &codexFinishWait, 200*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)

	env, err := d.signInEnvironment(runtimeByID("grok"))
	if err != nil {
		t.Fatal(err)
	}
	if hasVariable(env, "GROK_HOME") || hasVariable(env, "XAI_API_KEY") {
		t.Fatalf("the device login moves the home or sees a key: %q", env)
	}
	launch, err := d.withRuntimeOwnEnv(runtimeByID("grok"), t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if hasVariable(launch, "GROK_HOME") {
		t.Fatalf("a launch sets GROK_HOME: %q", launch)
	}

	var step wire.RuntimeSignInStep
	mustUnmarshal(t, c.call(t, 1, "runtimes/signInStart", map[string]any{"runtimeID": "grok"}), &step)
	if string(step.URL) != "https://accounts.x.ai/oauth2/device?user_code=2XA5-5PJM" || step.UserCode == nil || *step.UserCode != "2XA5-5PJM" || step.WantsCode {
		t.Fatalf("%+v", step)
	}
	e := c.callError(t, 2, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID})
	if e.Code != wire.FailureNeedsSignIn || !strings.Contains(e.Message, "still waiting") {
		t.Fatalf("too soon: %+v", e)
	}
	must(t, os.WriteFile(filepath.Join(home, "entered"), nil, 0o600))
	var s wire.RuntimeStatus
	for id, deadline := 100, time.Now().Add(15*time.Second); ; id++ {
		c.send(requestLine(id, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}))
		var m message
		mustUnmarshal(t, []byte(c.answer(t, id)), &m)
		if m.Error == nil {
			mustUnmarshal(t, m.Result, &s)
			break
		}
		if !strings.Contains(m.Error.Message, "still waiting") || time.Now().After(deadline) {
			t.Fatalf("after entering the code: %+v", m.Error)
		}
	}
	if s.SignIn == nil || !s.SignIn.SignedIn {
		t.Fatalf("after: %+v", s.SignIn)
	}
	auth := filepath.Join(home, ".grok", "auth.json")
	if _, err := os.Stat(auth); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d.Store.Loc.Root, "runtimes", "grok", "home", "auth.json")); !os.IsNotExist(err) {
		t.Fatal("the session was copied into the daemon root")
	}

	if e := c.callError(t, 4, "runtimes/signInKey", map[string]any{"runtimeID": "grok", "key": "xai-test"}); e.Code != CodeNotSupported ||
		!strings.Contains(e.Message, "XAI_API_KEY") {
		t.Fatalf("%+v", e)
	}
	if _, err := os.Stat(filepath.Join(d.Store.Loc.Root, "runtimes", "grok-sign-in")); !os.IsNotExist(err) {
		t.Fatal("an xAI key was stored")
	}
}

// #8414: a server's OpenCode signs in with the ChatGPT subscription's device code, into the
// data directory its sessions open. Until then, a turn waits for it; no API key is taken.
func TestSigningOpenCodeInOnAServer(t *testing.T) {
	fakeRuntimes(t)
	home := fakeSignInTools(t)
	setFor(t, &codexFinishWait, 200*time.Millisecond)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	asAServer(t)
	d.joinedControl.Store(true)

	if s := statusFor(t, c, 1, "opencode"); s.SignIn == nil || s.SignIn.SignedIn {
		t.Fatalf("before: %+v", s.SignIn)
	}
	if err := d.needsSignIn("opencode"); err == nil {
		t.Fatal("a server's OpenCode with no ChatGPT sign-in was ready")
	}
	auth := filepath.Join(d.appHomes()["opencode"], "opencode", "auth.json")
	must(t, os.MkdirAll(filepath.Dir(auth), 0o700))
	must(t, os.WriteFile(auth, []byte(`{"openai":{"type":"api","key":"k"}}`), 0o600))
	if s := statusFor(t, c, 2, "opencode"); s.SignIn == nil || s.SignIn.SignedIn {
		t.Fatalf("an API key counted as the subscription: %+v", s.SignIn)
	}

	t.Setenv("OPENCODE_AUTH_CONTENT", "{}")
	var step wire.RuntimeSignInStep
	mustUnmarshal(t, c.call(t, 3, "runtimes/signInStart", map[string]any{"runtimeID": "opencode"}), &step)
	if string(step.URL) != "https://auth.openai.com/codex/device" || step.UserCode == nil || *step.UserCode != "Q7RT-K2MX9" || step.WantsCode {
		t.Fatalf("%+v", step)
	}
	if e := c.callError(t, 4, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}); e.Code != wire.FailureNeedsSignIn ||
		!strings.Contains(e.Message, "still waiting") {
		t.Fatalf("too soon: %+v", e)
	}
	must(t, os.WriteFile(filepath.Join(home, "entered"), nil, 0o600))
	var s wire.RuntimeStatus
	for id, deadline := 100, time.Now().Add(15*time.Second); ; id++ {
		c.send(requestLine(id, "runtimes/signInFinish", map[string]any{"signInID": step.SignInID}))
		var m message
		mustUnmarshal(t, []byte(c.answer(t, id)), &m)
		if m.Error == nil {
			mustUnmarshal(t, m.Result, &s)
			break
		}
		if !strings.Contains(m.Error.Message, "still waiting") || time.Now().After(deadline) {
			t.Fatalf("after entering the code: %+v", m.Error)
		}
	}
	if s.SignIn == nil || !s.SignIn.SignedIn || d.needsSignIn("opencode") != nil {
		t.Fatalf("after: %+v", s.SignIn)
	}
	if e := c.callError(t, 5, "runtimes/signInKey", map[string]any{"runtimeID": "opencode", "key": "sk-test"}); e.Code != CodeNotSupported {
		t.Fatalf("an API key was taken: %+v", e)
	}
}

// The sign-in tests run only the fakes in their scratch home, never a real claude or
// codex from the person's own home (#5341).
func TestSignInTestsRunOnlyTheFakes(t *testing.T) {
	home := fakeSignInTools(t)
	asAServer(t)
	for _, id := range []string{"claude", "codex", "grok", "opencode"} {
		env, err := (&Daemon{}).signInEnvironment(runtimeByID(id))
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := runtimeTool(id, env, "login")
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if want := filepath.Join(home, ".local", "bin", id); cmd.Path != want || cmd.Dir != home {
			t.Fatalf("%s runs %s in %s, not the fake %s in %s", id, cmd.Path, cmd.Dir, want, home)
		}
	}
}

// control/eligible asks a machine for its memory and disks on channel 0 (#6611).
func TestTheControlPlaneAsksAMachinesUsage(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	out, ok := d.Asked(wire.CallMachineUsage.Name, nil)
	usage, is := out.(wire.MachineUsageState)
	if !ok || !is || usage.Machine.MemoryTotal <= 0 {
		t.Fatalf("%v %+v", ok, out)
	}
}

// Auto's machine pick (#5375): the control plane asks each machine on channel 0 which
// runtimes are installed and signed in, and gets the list a client gets.
func TestTheControlPlaneAsksWhichRuntimesAreReady(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	out, ok := d.Asked(wire.CallRuntimesList.Name, nil)
	if !ok {
		t.Fatal("runtimes/list was not answered on channel 0")
	}
	asked, _ := json.Marshal(out)
	var fromAsk, fromClient []wire.RuntimeStatus
	mustUnmarshal(t, asked, &fromAsk)
	mustUnmarshal(t, c.call(t, 1, "runtimes/list", map[string]any{}), &fromClient)
	if len(fromAsk) == 0 || len(fromAsk) != len(fromClient) {
		t.Fatalf("asked %d, a client %d", len(fromAsk), len(fromClient))
	}
	for i := range fromAsk {
		if fromAsk[i].Runtime.ID != fromClient[i].Runtime.ID {
			t.Fatalf("%s != %s", fromAsk[i].Runtime.ID, fromClient[i].Runtime.ID)
		}
	}
}
