package controlplane

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// The ssh that installs, finds and updates a machine is the control plane account's own,
// which the local owner uses.
func TestTheLocalOwnerUsesTheControlPlanesSSH(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	// The owner's ssh config has one server; this ssh never connects anywhere.
	config := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(config, []byte("Host prod-box\n  HostName 192.0.2.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.s.installer.ConfigFile = config
	p.s.installer.SSH = "/usr/bin/false"

	_, alexWindow := p.client("Alex's Mac")
	if got := string(call(t, alexWindow, "", "machines/sshHosts", map[string]any{})); !strings.Contains(got, "prod-box") {
		t.Fatalf("the owner's ssh hosts: %s", got)
	}
	call(t, alexWindow, "", "machines/detect", map[string]any{})
	if e := callError(t, alexWindow, "", "machines/install", map[string]any{"destination": " "}); !strings.Contains(e, "Say which server.") {
		t.Fatal(e)
	}
	if e := callError(t, alexWindow, "", "machines/update", map[string]any{"host": "x", "destination": "prod-box"}); !strings.Contains(e, "There is no such host.") {
		t.Fatal(e)
	}
}
