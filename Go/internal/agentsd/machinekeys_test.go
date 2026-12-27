package agentsd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
)

// joinedTestHost is the machine id machineKeys joins a root as.
const joinedTestHost = "host-1"

// machineKeys writes a joined machine's membership and key into root.
func machineKeys(t *testing.T, root string) ([]byte, []byte) {
	t.Helper()
	keyFile := filepath.Join(root, controllink.HostKeyFileName)
	private, err := os.ReadFile(keyFile)
	if err != nil {
		private = controllink.NewPrivateKey()
		must(t, os.WriteFile(keyFile, private, 0o600))
	}
	public, err := controllink.PublicKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&controllink.Membership{Host: joinedTestHost, Name: "Scratch"}).Save(root); err != nil {
		t.Fatal(err)
	}
	return private, public
}
