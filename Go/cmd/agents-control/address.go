package main

import (
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strconv"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlsetup"
)

// homeURL is the address `serve --home` gives itself when AGENTS_CONTROL_URL is not set. On
// a Mac that is its Bonjour name, which the Macs on its network resolve (#113). On Linux,
// <hostname>.local is not reached from another machine, so it is the machine's own IP
// address, the one `agentsd install --control` takes too (#7467, #7494).
func homeURL(port int) string {
	return homeURLFor(runtime.GOOS, port, controlplane.LocalHostName, controlsetup.MachineAddress)
}

func homeURLFor(goos string, port int, localName func() string, address func() (netip.Addr, bool)) string {
	host := ""
	if goos == "linux" {
		if ip, _ := address(); ip.IsValid() {
			host = ip.String()
		}
	}
	if host == "" {
		host = localName()
	}
	return fmt.Sprintf("https://%s", net.JoinHostPort(host, strconv.Itoa(port)))
}
