package agentsd

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakePushProbe answers as a machine with the given ways to sign a push.
func fakePushProbe(connection bool, helper string, gh bool) *pushProbe {
	return &pushProbe{
		connection: func(string) bool { return connection },
		helper:     func(context.Context, string, string) string { return helper },
		ghSignedIn: func(context.Context, string) bool { return gh },
	}
}

// TestPushMissing (#10662): an https origin needs one way to sign a push; gh's own helper
// counts only when gh is signed in.
func TestPushMissing(t *testing.T) {
	github, _ := gitremote.ParseAddress("https://github.com/agentloops-dev/agent-loops.git")
	gitlab, _ := gitremote.ParseAddress("https://gitlab.com/a/b.git")
	none := "No credential for github.com: no GitHub connection, no git credential helper, and gh is not signed in."
	cases := []struct {
		name   string
		probe  *pushProbe
		remote gitremote.Remote
		want   string
	}{
		{"a warm-pool machine with nothing", fakePushProbe(false, "", false), github, none},
		{"the GitHub connection", fakePushProbe(true, "", false), github, ""},
		{"the person's own helper", fakePushProbe(false, "osxkeychain\n", false), github, ""},
		{"gh's helper, gh signed out", fakePushProbe(false, "!/usr/bin/gh auth git-credential\n", false), github, none},
		{"gh's helper, gh signed in", fakePushProbe(false, "!/usr/bin/gh auth git-credential\n", true), github, ""},
		{"gh signed in, no helper", fakePushProbe(false, "", true), github, ""},
		{"another forge says its host", fakePushProbe(false, "", false), gitlab,
			"No credential for gitlab.com: no connection for it, no git credential helper, and gh is not signed in."},
	}
	for _, c := range cases {
		if got := pushMissing(context.Background(), c.probe, "/f", c.remote); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestPushReadyIn (#10662): the check reads the folder's origin; only an https origin with no
// way to sign is not ready. A folder with no origin, or an ssh one, is ready.
func TestPushReadyIn(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := func(origin string) string {
		dir := t.TempDir()
		run := func(args ...string) {
			cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: the test's own git arguments
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		run("init", "-q")
		if origin != "" {
			run("remote", "add", "origin", origin)
		}
		return dir
	}
	d := &Daemon{}
	d.pushProbe = fakePushProbe(false, "", false)
	ctx := context.Background()

	got := d.pushReadyIn(ctx, repo("https://github.com/agentloops-dev/agent-loops.git"))
	if got.Ready || got.Missing == nil || deref(got.ForgeHost) != "github.com" {
		t.Fatalf("https with nothing: %+v, want not ready on github.com", got)
	}
	if got := d.pushReadyIn(ctx, repo("git@github.com:agentloops-dev/agent-loops.git")); !got.Ready {
		t.Fatalf("ssh origin: %+v, want ready", got)
	}
	if got := d.pushReadyIn(ctx, repo("")); !got.Ready || got.ForgeHost != nil {
		t.Fatalf("no origin: %+v, want ready", got)
	}
	if got := d.pushReadyIn(ctx, filepath.Join(t.TempDir(), "gone")); !got.Ready {
		t.Fatalf("no folder: %+v, want ready", got)
	}
	d.pushProbe = fakePushProbe(true, "", false)
	if got := d.pushReadyIn(ctx, repo("https://github.com/agentloops-dev/agent-loops.git")); !got.Ready {
		t.Fatalf("with the GitHub connection: %+v, want ready", got)
	}
}

// TestAskedPushReadyWantsAFolder: the control plane's ask with no folder is refused.
func TestAskedPushReadyWantsAFolder(t *testing.T) {
	d := &Daemon{}
	out, handled := d.Asked(wire.CallMachinePushReady.Name, json.RawMessage(`{}`))
	if !handled {
		t.Fatal("machine/pushReady is not answered")
	}
	if f, ok := out.(controllink.AskFailure); !ok || f.Code != CodeInvalidParams {
		t.Fatalf("got %#v, want invalid params", out)
	}
}
