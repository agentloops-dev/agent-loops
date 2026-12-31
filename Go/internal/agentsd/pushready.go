package agentsd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// machine/pushReady (#10662): can a session in a folder here push its branch to the folder's
// forge? Auto asks each machine it could pick, so it does not start a lane on a machine that
// cannot land its work (a warm-pool machine with no GitHub credential) when another can.
//
// A machine can push to an https origin when it has one of the ways a session's git and gh
// sign a push here: this host's connection for that forge (gitcredentials.go gives a
// session's git and gh its token), a git credential helper for the address that is not gh's,
// or gh signed in to the host (gh's own helper, or a GH_TOKEN the host has). An ssh origin,
// a folder with no origin, or a read that fails counts as ready: this check says no only
// when it knows. It reads no token and sends none: only whether each way is there.

// pushReadyPatience bounds the whole check; gh auth status asks the forge.
const pushReadyPatience = 8 * time.Second

// pushProbe is how the check looks at this machine; a test gives a fake.
type pushProbe struct {
	// connection says this host has a usable connection for the forge at host.
	connection func(host string) bool
	// helper is git's credential.helper for the address in folder, "" for none.
	helper func(ctx context.Context, folder, address string) string
	// ghSignedIn says gh is installed and signed in to host.
	ghSignedIn func(ctx context.Context, host string) bool
}

// askedPushReady is machine/pushReady as the control plane asks it.
func (d *Daemon) askedPushReady(params json.RawMessage) any {
	var r wire.PushReadyRequest
	if json.Unmarshal(params, &r) != nil || r.Folder == "" {
		return controllink.AskFailure{Code: CodeInvalidParams, Message: "Give a folder."}
	}
	ctx, cancel := context.WithTimeout(d.ctx, pushReadyPatience)
	defer cancel()
	return d.pushReadyIn(ctx, store.FolderPath(r.Folder))
}

// pushReadyIn is the check for folder.
func (d *Daemon) pushReadyIn(ctx context.Context, folder string) wire.PushReady {
	remotes, err := gitremote.Read(ctx, folder)
	if err != nil || len(remotes) == 0 {
		return wire.PushReady{Ready: true}
	}
	remote, ok := gitremote.ParseAddress(remotes[0])
	if !ok {
		return wire.PushReady{Ready: true}
	}
	host := remote.Host
	out := wire.PushReady{Ready: true, ForgeHost: &host}
	if !strings.HasPrefix(strings.ToLower(remote.URL), "https://") {
		return out
	}
	probe := d.pushProbe
	if probe == nil {
		probe = d.realPushProbe()
	}
	if missing := pushMissing(ctx, probe, folder, remote); missing != "" {
		out.Ready = false
		out.Missing = &missing
	}
	return out
}

// pushMissing is what folder's https remote lacks for a push from here, "" for nothing.
func pushMissing(ctx context.Context, probe *pushProbe, folder string, remote gitremote.Remote) string {
	if probe.connection(remote.Host) {
		return ""
	}
	if h := strings.TrimSpace(probe.helper(ctx, folder, "https://"+remote.Host+"/")); h != "" && !ghHelper(h) {
		return ""
	}
	if probe.ghSignedIn(ctx, remote.Host) {
		return ""
	}
	connection := "no connection for it"
	if remote.Host == "github.com" {
		connection = "no GitHub connection"
	}
	return "No credential for " + remote.Host + ": " + connection + ", no git credential helper, and gh is not signed in."
}

// ghHelper says a credential helper is gh's (gh auth setup-git), which has a credential only
// when gh is signed in.
func ghHelper(helper string) bool {
	return strings.Contains(helper, "gh auth git-credential")
}

func (d *Daemon) realPushProbe() *pushProbe {
	return &pushProbe{
		connection: func(host string) bool {
			return host == "github.com" && d.githubTokenFor(context.Background(), "") != ""
		},
		helper: func(ctx context.Context, folder, address string) string {
			cmd := exec.CommandContext(ctx, "git", "-C", folder, "config", "--get-urlmatch", "credential.helper", address)
			cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
			out, err := cmd.Output()
			if err != nil {
				return ""
			}
			return string(out)
		},
		ghSignedIn: func(ctx context.Context, host string) bool {
			gh, err := exec.LookPath("gh")
			if err != nil {
				return false
			}
			// The exit status alone: gh prints no token without --show-token.
			cmd := exec.CommandContext(ctx, gh, "auth", "status", "--hostname", host)
			cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
			return cmd.Run() == nil
		},
	}
}
