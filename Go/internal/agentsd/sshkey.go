package agentsd

import (
	"os"
	"path/filepath"
	"strings"
)

// sshIdentities are the keys ssh signs in with when its config names none, in the order this
// machine says them (#8093). A security key (_sk) is left out: a member install runs with
// nobody there to touch it.
var sshIdentities = []string{"id_ed25519", "id_ecdsa", "id_rsa"}

// sshPublicKeyLimit is the most of a .pub file that is read: an RSA key of 16384 bits is
// under 3 KB.
const sshPublicKeyLimit = 16 << 10

// SSHPublicKey is the public half of the first key in home's .ssh that ssh signs in with, one
// OpenSSH line, or "" when there is none. A machine that carries a provider installs on its
// machine groups' members over its own ssh (#7971), so the group's pool template must let
// this key in.
func SSHPublicKey(home string) string {
	if home == "" {
		return ""
	}
	for _, name := range sshIdentities {
		dir := filepath.Join(home, ".ssh")
		// Only a key whose private half is there too: ssh offers no other.
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			continue
		}
		if line := publicKeyLine(filepath.Join(dir, name+".pub")); line != "" {
			return line
		}
	}
	return ""
}

// publicKeyLine is a .pub file's key line, or "" when the file is not one.
func publicKeyLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, sshPublicKeyLimit+1)
	n, _ := f.Read(buf)
	if n == 0 || n > sshPublicKeyLimit {
		return ""
	}
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	line = strings.TrimSpace(line)
	fields := strings.Fields(line)
	if len(fields) < 2 || (!strings.HasPrefix(fields[0], "ssh-") && !strings.HasPrefix(fields[0], "ecdsa-")) {
		return ""
	}
	return line
}
