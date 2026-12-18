package agentsd

import (
	"encoding/json"
	"log"
	"os"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A machine's calls to another of its person's machines (#3492, specs/3399-machine-lock D7).
// An agent here that starts a session on another machine, calls the session it started,
// says one ended, or sends or brings back a folder, goes through the control plane
// (machine/machines). The other machine takes it only when a machine of the same lock signed
// it, so this machine writes what that machine is to get, in its own words, and signs it
// (MachineWorkspaceCall.deliver); the control plane delivers it as it is. With no lock here,
// nothing is signed and the control plane delivers its own words, as before.

// signedDelivery is the delivery for an agent's call, signed with this machine's key; nil
// for a call that goes to no other machine, or with no lock.
func (d *Daemon) signedDelivery(agent wire.UUID, method string, params any) *wire.LockDelivery {
	if _, pinned := d.heldLock(); !pinned {
		return nil
	}
	name, who := d.ownName(), d.agentWho(agent)
	var deliver string
	var out any
	switch p := params.(type) {
	case wire.MachineAutopilotLeadStart:
		deliver, out = wire.CallAgentsStartAutopilotLead.Name, p
	case wire.MachineSessionStart:
		if method != sessionOnMachine {
			return nil
		}
		start := p.Start
		var asker wire.UUID
		if start.StartedFrom != nil {
			asker = start.StartedFrom.Agent
		}
		start.StartedFrom = &wire.StartedFrom{Machine: name, Agent: asker, Who: who}
		deliver, out = wire.CallAgentsStart.Name, start
	case wire.MachineSessionCall:
		call := p.Call
		call.From = wire.StartedFrom{Machine: name, Agent: call.From.Agent, Who: who}
		deliver, out = "agents/fromStarter", call
	case wire.SessionEnded:
		p.Machine = name
		deliver, out = "agents/endedElsewhere", p
	case wire.MachineFolderSend:
		switch {
		case p.State != nil:
			deliver, out = "folders/receiveState", p.State
		case p.Upload != nil:
			deliver, out = "folders/receiveUpload", p.Upload
		case p.Receive != nil:
			deliver, out = "folders/receive", p.Receive
		case p.Facts != nil:
			deliver, out = "folders/sendFacts", p.Facts
		case p.Pack != nil:
			deliver, out = "folders/sendPack", p.Pack
		case p.Read != nil:
			deliver, out = "folders/sendRead", p.Read
		case p.Seed != nil:
			deliver, out = wire.CallFoldersReceiveSeed.Name, p.Seed
		case p.MoveResolve != nil:
			deliver, out = wire.CallAgentsMoveResolve.Name, p.MoveResolve
		case p.MoveIn != nil:
			in := *p.MoveIn
			in.From.Machine, in.From.Who = name, who
			deliver, out = wire.CallAgentsMoveIn.Name, in
		default:
			return nil
		}
	default:
		return nil
	}
	signer, err := d.machineSigner()
	if err != nil {
		log.Printf("lock: %s goes unsigned: %v", method, err)
		return nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	sig, err := machinelock.SignRequest(signer, "", deliver, b, time.Now())
	if err != nil {
		return nil
	}
	return &wire.LockDelivery{Method: deliver, Params: string(b), Lock: sig}
}

// sentOnce is params with no upload's part when deliver has it, signed, and the control plane
// knows that form (#7118): only the signed copy goes on, so the part's data goes there once.
// An older control plane gets both, as before.
func (d *Daemon) sentOnce(params any, deliver *wire.LockDelivery) any {
	send, ok := params.(wire.MachineFolderSend)
	if !ok || deliver == nil || deliver.Method != wire.CallFoldersReceiveUpload.Name || !d.controlHas(wire.CapFoldersSignedUpload1) {
		return params
	}
	send.Upload, send.UploadSigned = nil, new(true)
	return send
}

// serverName is this machine's name as the clients show it: its entry in the person's lock,
// which they approved, else its host name, as it told the control plane when it joined.
// Not ownName, which is the control plane's.
func (d *Daemon) serverName() string {
	if state, _ := d.heldLock(); state != nil {
		if me := d.ownHostID(); me != "" {
			list := state.Members(wire.LockEntryKindAddMachine)
			for i := range list {
				m := &list[i]
				if m.ID == me && m.Name != "" {
					return m.Name
				}
			}
		}
	}
	name, _ := os.Hostname()
	return name
}

// ownName is this machine's name as the person gave it in its join code, else its host name:
// the control plane's name for it (#7640). It stays where the name is a key, not words for a
// person: the machine lists the control plane gives (Autopilot), the StartedFrom a session's
// starter is known by (signedDelivery, which must name it as the control plane's unsigned
// delivery does, and as it did when the session started), the preface to a moved agent,
// which knows machines by those lists, and set-up (the host's name and AGENTS_MACHINE).
// Words a person reads use serverName.
func (d *Daemon) ownName() string {
	if m, err := controllink.LoadMembership(d.Store.Loc.Root); err == nil && m.Name != "" {
		return m.Name
	}
	name, _ := os.Hostname()
	return name
}

// isThisMachine says whether machine, as an agent named it, is this one: by its id, its
// control plane's name or the name the clients show.
func (d *Daemon) isThisMachine(machine string) bool {
	if id := d.ownHostID(); id != "" && strings.EqualFold(machine, id) {
		return true
	}
	return strings.EqualFold(machine, d.ownName()) || strings.EqualFold(machine, d.serverName())
}

// ownHostID is this machine's id on the control plane, or "" before it joined one.
func (d *Daemon) ownHostID() string {
	if m, err := controllink.LoadMembership(d.Store.Loc.Root); err == nil {
		return m.Host
	}
	return ""
}
