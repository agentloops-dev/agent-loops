package agentsd

import (
	"fmt"
	"net"
	"net/http"
	"syscall"
)

// refuseOutsideCalls makes every HTTP client that a test of this package reaches by default
// (http.DefaultTransport's, and the model relay's) dial only this machine (#8074). A test that
// calls an outside host (an MCP health check of a catalog server, a GitHub read) made a real
// connection that the leak check in TestMain then found open on Linux, when the host spoke
// HTTP/2; and it passed or failed with the network. Such a test now gets an error at once, as
// on a runner with no network, and a test that needs an answer serves one itself.
func refuseOutsideCalls() {
	dialer := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("a unit test made a call to %s, which is outside this machine (#8074)", address)
		}
		return nil
	}}
	http.DefaultTransport.(*http.Transport).DialContext = dialer.DialContext
	relayUpstreamClient.Transport.(*http.Transport).DialContext = dialer.DialContext
}
