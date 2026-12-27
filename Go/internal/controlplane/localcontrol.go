package controlplane

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The controls of a control plane that runs on a person's Mac (#4252), as the Mac window's
// Settings ▸ Control plane ▸ Overview has them. An admin's.

// localMethod is control/restart.
func (m *Methods) localMethod(_ context.Context, method string, _ json.RawMessage, from Caller) (any, error) {
	if !m.s.isAdmin(m.s.actorFor(from.Client).User) {
		return nil, fail(notPermitted, "Only an admin can do this to the control plane.")
	}
	switch method {
	case "control/restart":
		if m.s.cfg.Restart == nil {
			return nil, fail(notSupported, "Nothing would start this control plane again, so it can't restart itself. Restart it where it runs.")
		}
		// After the answer has gone: every client and host connects again.
		go m.s.cfg.Restart()
		return wire.Empty{}, nil
	}
	return nil, fail(methodNotFound, "%s", method)
}
