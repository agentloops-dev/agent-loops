package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// askPeerSigned asks the control plane, through machine/machines with relay and its params, to
// give host step as method, as this machine signed it for host (#3492, D7). The answer's code is
// the control plane's or that machine's.
func (d *Daemon) askPeerSigned(ctx context.Context, ask askControl, host, agent, relay string, relayParams any, method string, step any) error {
	signer, err := d.machineSigner()
	if err != nil {
		return err
	}
	b, err := json.Marshal(step)
	if err != nil {
		return err
	}
	sig, err := machinelock.SignRequest(signer, host, method, b, time.Now())
	if err != nil {
		return err
	}
	p, _ := json.Marshal(relayParams)
	call := wire.MachineWorkspaceCall{Agent: agent, Method: relay, Params: p,
		Deliver: &wire.LockDelivery{Method: method, Params: string(b), Lock: sig}}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err = ask(ctx, "machine/machines", call)
	var refused *controllink.AskError
	if errors.As(err, &refused) {
		return &Error{Code: refused.Code, Message: refused.Message}
	}
	return err
}

func failureCode(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}
