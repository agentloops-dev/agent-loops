package agentsd

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/hostinstall"
)

func TestAWSSetupSSHChecksTrustAndReportsInstallFailure(t *testing.T) {
	fixture := filepath.Join("..", "..", "..", "Packages", "AgentsKit", "Tests", "AgentsKitTests", "Fixtures", "ssh", "ssh")
	t.Setenv("FAKE_SSH_HOME", t.TempDir())
	t.Setenv("FAKE_SSH_KNOWN_HOSTS", "/dev/null")
	t.Setenv("FAKE_CURL_FAIL", "resolve")
	installer := &hostinstall.Installer{SSH: fixture}
	ctx := context.Background()
	const destination = "ec2-user@203.0.113.9"
	ask := &awsconnect.SetupAsk{Instance: "i-00000000000000001"}
	check := runAWSSSH(ctx, installer, "aws_ssh", destination, ask)
	if check.NeedsTrust == "" || check.KnownHosts != "" || check.Code != "" {
		t.Fatalf("unchecked host: %+v", check)
	}
	ask.Trust = check.NeedsTrust
	check = runAWSSSH(ctx, installer, "aws_ssh", destination, ask)
	if check.Destination != destination || check.KnownHosts == "" || check.Code != "" {
		t.Fatalf("trusted host: %+v", check)
	}
	ask.Destination, ask.KnownHosts = check.Destination, check.KnownHosts
	key := make([]byte, 65)
	key[0] = 4
	ask.HostCode = (&controllink.Code{Host: true, URL: "https://example.test", ControlKey: key, Secret: make([]byte, 32)}).Text()
	if failed := runAWSSSH(ctx, installer, "aws_install", destination, ask); failed.Code != "install_failed" {
		t.Fatalf("install failure: %+v", failed)
	}
	if changed := runAWSSSH(ctx, installer, "aws_install", "ec2-user@203.0.113.10", ask); changed.Code != "ssh_destination" {
		t.Fatalf("changed destination: %+v", changed)
	}
}
