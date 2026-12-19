package agentsd

import (
	"context"
	"encoding/json"
	"net/netip"
	"regexp"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/hostinstall"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var ec2SSHUser = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

func (c *carriedProviders) setupAWS(record *providers.ProviderRecord, request *wire.ProviderCarry) wire.ProviderCarried {
	var ask awsconnect.SetupAsk
	if record.AWS == nil || json.Unmarshal(request.Options, &ask) != nil ||
		!awsconnect.InstanceID(ask.Instance) || ask.Generation != record.AWS.Generation {
		return carriedError("The AWS set-up selection is invalid.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	status := c.aws.Status(ctx, record.ID, []string{ask.Instance})
	instance, problem := status.SetupInstance(ask.Instance, ask.Generation)
	if problem.Code != "" {
		return carriedResult(problem, nil)
	}
	if instance.State != "running" {
		return carriedResult(awsconnect.SetupResult{Code: awsconnect.WrongState, Problem: "The instance must be running for SSH."}, nil)
	}
	address := instance.PublicIP
	if address == "" {
		address = instance.PrivateIP
	}
	ip, err := netip.ParseAddr(address)
	user := record.AWS.SSHUser
	if user == "" {
		user = "ec2-user"
	}
	if err != nil || !ec2SSHUser.MatchString(user) {
		return carriedResult(awsconnect.SetupResult{Code: "ssh_destination", Problem: "Set-up needs a valid SSH user and an instance IP address."}, nil)
	}
	destination := user + "@" + ip.String()
	return carriedResult(runAWSSSH(ctx, &hostinstall.Installer{}, request.Call, destination, &ask), nil)
}

func runAWSSSH(ctx context.Context, installer *hostinstall.Installer, call, destination string, ask *awsconnect.SetupAsk) awsconnect.SetupResult {
	if call == "aws_install" {
		if ask.Destination != destination || ask.KnownHosts == "" {
			return awsconnect.SetupResult{Code: "ssh_destination", Problem: "The instance address changed. Check SSH again."}
		}
		if err := installer.InstallWithCode(ctx, providers.SSHDestination(destination), ask.KnownHosts, ask.HostCode, ask.Instance); err != nil {
			// SSH output can contain the install line and its join code.
			return awsconnect.SetupResult{Code: "install_failed", Problem: "Install Agents failed over SSH. Check the instance and try again."}
		}
		return awsconnect.SetupResult{Destination: destination}
	}
	known, trust, err := installer.HostKey(ctx, destination, ask.Trust)
	if err == nil && trust != "" {
		return awsconnect.SetupResult{NeedsTrust: trust}
	}
	if err == nil {
		err = installer.CheckLogin(ctx, providers.SSHDestination(destination), known)
	}
	if err != nil {
		return awsconnect.SetupResult{Code: "ssh_failed", Problem: err.Error()}
	}
	return awsconnect.SetupResult{Destination: destination, KnownHosts: known}
}
