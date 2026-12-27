package controlplane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// control/restart calls Restart where something starts it again, and is refused elsewhere.
func TestRestartOnlyWhereItStartsAgain(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, window := p.client("Window")
	if e := callError(t, window, "", "control/restart", wire.Empty{}); !strings.Contains(e, "can't restart itself") {
		t.Fatal(e)
	}
	restarted := make(chan struct{}, 1)
	q := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(c *Config) {
		c.Restart = func() { restarted <- struct{}{} }
	})
	_, other := q.client("Window")
	var said wire.ControlStatus
	must(t, json.Unmarshal(call(t, other, "", "control/status", wire.Empty{}), &said))
	if said.Restartable == nil || !*said.Restartable {
		t.Fatalf("%+v", said)
	}
	call(t, other, "", "control/restart", wire.Empty{})
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("not restarted")
	}
}
