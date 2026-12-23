package agentsd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// mcp/memberMachines and the members of mcp/approveUserGrant (#10308). The leader trusts a member's
// machine key only because the owner's signature of the grant names it. So the owner's machine reads
// the member's lock through the control plane, which may lie, and shows each machine's key
// fingerprint. The owner checks it with the member out of band, and the grant names the machine
// only when the key still has the fingerprint the owner saw.

const (
	memberFingerprintHex = 32
	approveMembersMost   = 16
)

// MachineKeyFingerprint is what the owner compares with the member: the first 32 hex digits of the
// SHA-256 of the machine's signing key and sealing key.
func MachineKeyFingerprint(key, sealingKey []byte) string {
	h := sha256.New()
	h.Write(key)
	h.Write(sealingKey)
	return hex.EncodeToString(h.Sum(nil))[:memberFingerprintHex]
}

func (d *Daemon) registerUserConnectorMembers() {
	On(d, wire.CallMCPMemberMachines, func(ctx context.Context, _ *Client, r wire.UserConnectorMemberMachinesRequest) (wire.UserConnectorMemberMachines, error) {
		state, err := d.memberLock(ctx, &r)
		if err != nil {
			return wire.UserConnectorMemberMachines{}, err
		}
		out := wire.UserConnectorMemberMachines{Person: r.Person, Root: state.Root.String(), Machines: []wire.UserConnectorMemberMachine{}}
		machines := state.Members(wire.LockEntryKindAddMachine)
		for i := range machines {
			m := &machines[i]
			if m.ID == "" || len(m.SealingKey) == 0 {
				continue
			}
			out.Machines = append(out.Machines, wire.UserConnectorMemberMachine{ID: m.ID, Name: m.Name, Fingerprint: MachineKeyFingerprint(m.Key, m.SealingKey)})
		}
		return out, nil
	})
}

// memberLock is another person's lock, read from the control plane and taken only as a chain that
// is that person's.
func (d *Daemon) memberLock(ctx context.Context, r *wire.UserConnectorMemberMachinesRequest) (*machinelock.State, error) {
	if r.Project == "" || r.Person == "" {
		return nil, errors.New("name the project and the member")
	}
	if own, _ := d.heldLock(); own == nil || own.Person == r.Person {
		return nil, errors.New("this machine holds no lock, or the member is its own person")
	}
	lock, err := projectPollAsk[wire.Lock](ctx, d, wire.CallProjectsMemberLock.Name, r)
	if err != nil {
		return nil, err
	}
	state, err := machinelock.Check(lock.Entries)
	if err != nil {
		return nil, err
	}
	if state.Person != r.Person {
		return nil, fmt.Errorf("the lock read is not %s's", r.Person)
	}
	return state, nil
}

// grantMembers is the machines a grant names for the members the owner approved, each with the key
// the lock holds now. A machine whose key has another fingerprint than the owner saw is refused.
func (d *Daemon) grantMembers(ctx context.Context, project string, approved []wire.UserConnectorMemberApprove) ([]wire.UserConnectorMember, error) {
	if len(approved) > approveMembersMost {
		return nil, errors.New("name at most 16 machines of other members")
	}
	locks := map[string]*machinelock.State{}
	out := make([]wire.UserConnectorMember, 0, len(approved))
	for _, a := range approved {
		state := locks[a.Person]
		if state == nil {
			var err error
			if state, err = d.memberLock(ctx, &wire.UserConnectorMemberMachinesRequest{Project: project, Person: a.Person}); err != nil {
				return nil, err
			}
			locks[a.Person] = state
		}
		var found *machinelock.Member
		machines := state.Members(wire.LockEntryKindAddMachine)
		for i := range machines {
			if machines[i].ID == a.Machine {
				found = &machines[i]
				break
			}
		}
		if found == nil || len(found.SealingKey) == 0 {
			return nil, fmt.Errorf("%s has no machine %s", a.Person, a.Machine)
		}
		if !strings.EqualFold(MachineKeyFingerprint(found.Key, found.SealingKey), strings.TrimSpace(a.Fingerprint)) {
			return nil, fmt.Errorf("the key of %s's machine %s is not the one you saw: check its fingerprint with them again", a.Person, a.Machine)
		}
		out = append(out, wire.UserConnectorMember{Person: a.Person, Machine: a.Machine, Key: bytes.Clone(found.Key), SealingKey: bytes.Clone(found.SealingKey)})
	}
	return out, nil
}
