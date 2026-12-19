package agentsd

import (
	"context"
	"errors"
	"log"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/hostinstall"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// installMember is providers/ssh installMember (#7971): Agents on a machine group's member,
// over this machine's own ssh and keys, with the host code the control plane made for the
// group's owner. The owner's approval of the group's install is the trust of each member's
// host key: the key the member offers the first time is taken, as the provider's API gave
// its address. Nothing here keeps it: each try takes it again.
func (c *carriedProviders) installMember(request *wire.ProviderSSH, progress func(name, step string)) wire.ProviderCarried {
	if !c.carries(string(request.Provider)) {
		return carriedError("This machine does not carry that provider.")
	}
	if request.HostCode == nil || *request.HostCode == "" {
		return carriedError("The control plane sent no host code to install with.")
	}
	installer := &hostinstall.Installer{
		Log:      func(format string, args ...any) { log.Printf(format, args...) },
		Progress: progress,
		// The member's environment runs no sessions: the host only (#8086).
		NoRuntimes: request.NoRuntimes != nil && *request.NoRuntimes,
	}
	ctx, cancel := context.WithTimeout(context.Background(), carriedCallTimeout)
	defer cancel()
	name := deref(request.Name)
	destination := request.Destination
	progress(name, "connect")
	known, fingerprint, err := installer.HostKey(ctx, destination, "")
	if err == nil && fingerprint != "" {
		var again string
		known, again, err = installer.HostKey(ctx, destination, fingerprint)
		if err == nil && again != "" {
			err = errors.New(name + " offered another host key while it was read. Try again.")
		}
	}
	if err != nil {
		return carriedResult(wire.ProviderSSHResult{}, err)
	}
	progress(name, "checkSystem")
	err = installer.InstallWithCode(ctx, providers.SSHDestination(destination), known, *request.HostCode, name)
	return carriedResult(wire.ProviderSSHResult{KnownHosts: optionalString(known)}, err)
}
