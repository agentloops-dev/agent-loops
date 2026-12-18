package controlplane

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A machine's record keeps the ssh public key its hello says, and loses it when a later
// hello says none (#8093); the implementation beside it stays.
func TestAHelloKeepsTheMachinesSSHPublicKey(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample box@example"
	record := records.MachineRecord{ID: "box01"}
	applyHello(&record, &wire.MachineHello{Version: "1", Platform: "linux", MachineID: "m1",
		Implementation: new("go"), SshPublicKey: &key})
	if record.SSHPublicKey() != key {
		t.Fatalf("kept %q", record.SSHPublicKey())
	}
	before := record.Extra
	applyHello(&record, &wire.MachineHello{Version: "1", Platform: "linux", MachineID: "m1", Implementation: new("go")})
	if record.SSHPublicKey() != "" {
		t.Fatalf("kept %q after a hello with none", record.SSHPublicKey())
	}
	if _, ok := record.Extra["implementation"]; !ok {
		t.Fatalf("lost the implementation: %v", record.Extra)
	}
	if _, ok := before[records.SSHPublicKeyExtra]; !ok {
		t.Fatal("the earlier record's map was changed in place")
	}
}
