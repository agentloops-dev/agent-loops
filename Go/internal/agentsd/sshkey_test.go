package agentsd

import (
	"os"
	"path/filepath"
	"testing"
)

// The key a machine says in its hello is the first default identity whose private and
// public halves are both there, as one line; a file that is no key is passed over (#8093).
func TestSSHPublicKeyIsTheFirstDefaultIdentity(t *testing.T) {
	home := t.TempDir()
	if got := SSHPublicKey(home); got != "" {
		t.Fatalf("a key from no .ssh: %q", got)
	}
	dir := filepath.Join(home, ".ssh")
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQExample me@box"
	write("id_rsa", "private")
	write("id_rsa.pub", rsa+"\n")
	// A public half alone is not offered by ssh.
	write("id_ed25519.pub", "ssh-ed25519 AAAAC3Nza me@box\n")
	if got := SSHPublicKey(home); got != rsa {
		t.Fatalf("got %q", got)
	}
	ed := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample me@box"
	write("id_ed25519", "private")
	write("id_ed25519.pub", ed+"\n")
	if got := SSHPublicKey(home); got != ed {
		t.Fatalf("got %q", got)
	}
	write("id_ed25519.pub", "not a key\n")
	if got := SSHPublicKey(home); got != rsa {
		t.Fatalf("a file that is no key: %q", got)
	}
}
