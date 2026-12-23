package agentsd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// mcp/approveUserGrant (#10278). The owner's grant needs a signature of a machine key of the
// owner's lock, and the control plane holds none. The machine that runs the connector signs:
// it is the project leader named in the grant, and the connector's entry revision is its own.
// The machine sends nothing. The client sends the answer to projects/setUserGrant as the owner.

const approveOperationsMost = 32

func (d *Daemon) registerUserConnectorApprove() {
	On(d, wire.CallMCPApproveUserGrant, func(ctx context.Context, _ *Client, r wire.UserConnectorGrantApprove) (wire.UserConnectorGrantSet, error) {
		return d.approveUserGrant(ctx, &r)
	})
}

func (d *Daemon) approveUserGrant(ctx context.Context, r *wire.UserConnectorGrantApprove) (wire.UserConnectorGrantSet, error) {
	var none wire.UserConnectorGrantSet
	tools := make([]string, 0, len(r.Operations))
	for _, name := range r.Operations {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(tools, name) {
			tools = append(tools, name)
		}
	}
	if r.Project == "" || r.Connector == "" || len(tools) == 0 || len(tools) > approveOperationsMost {
		return none, errors.New("Name the project, the connector and one to 32 tools")
	}
	if r.Expires != nil && !r.Expires.Time().After(time.Now()) {
		return none, errors.New("the end date has passed")
	}
	state, pinned := d.heldLock()
	me := d.ownHostID()
	if !pinned || state == nil || me == "" {
		return none, errors.New("this machine has no lock to sign a grant with")
	}
	signer, err := d.machineSigner()
	if err != nil {
		return none, err
	}
	revision := d.userConnectorRevision(r.Connector)
	if revision == "" {
		return none, errors.New("this machine does not run that connector for its owner. Add it here, hosted, and check it first")
	}
	grants, err := d.userGrants(ctx, r.Project)
	if err != nil {
		return none, err
	}
	if grants.Scope == nil {
		return none, errors.New("the project does not deliver connector events yet, so it has no scope for a grant")
	}
	members, err := d.grantMembers(ctx, r.Project, r.Members)
	if err != nil {
		return none, err
	}
	callers := []string{state.Person}
	for i := range members {
		if !slices.Contains(callers, members[i].Person) {
			callers = append(callers, members[i].Person)
		}
	}
	id := strings.ToLower(string(store.NewUUID()))
	grant := wire.UserConnectorGrant{
		ID: id, Scope: *grants.Scope, Connector: r.Connector, Revision: revision, Owner: state.Person,
		Callers: callers, Operations: tools, Expires: r.Expires, Members: members,
		Leader: wire.UserConnectorLeader{Machine: me, Key: machinelock.PublicKey(signer)},
	}
	if err := userconnector.SignGrant(signer, &grant); err != nil {
		return none, err
	}
	return wire.UserConnectorGrantSet{Project: r.Project, ID: id, Revision: grants.Revision, Grant: &grant}, nil
}
