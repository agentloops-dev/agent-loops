package controlplane

import (
	"encoding/json"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// hostUsers keeps the last machine/user each machine was told.
type hostUsers struct {
	mu   sync.Mutex
	last map[string]wire.MachineUser
}

func (h *hostUsers) heard(host, method string, params json.RawMessage) {
	if method != wire.NotifyMachineUser.Name {
		return
	}
	var u wire.MachineUser
	fakeMust(json.Unmarshal(params, &u))
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last == nil {
		h.last = map[string]wire.MachineUser{}
	}
	h.last[host] = u
}

func (h *hostUsers) of(host string) (wire.MachineUser, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	u, ok := h.last[host]
	return u, ok
}
