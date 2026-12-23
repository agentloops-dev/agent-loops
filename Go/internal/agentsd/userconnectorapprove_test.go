package agentsd

import (
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestApprovingAGrantSignsWithThisMachinesKeyAndNamesItLeader(t *testing.T) {
	r := newUserCallRig(t)
	set, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send", " send", "read", ""}})
	if err != nil || set.Grant == nil {
		t.Fatalf("%+v %v", set, err)
	}
	g := set.Grant
	if set.Revision != r.grants.Revision || set.ID != g.ID || g.Leader.Machine != "h-1" || g.Revision != "d1" ||
		len(g.Operations) != 2 || len(g.Callers) != 1 || g.Callers[0] != g.Owner || g.Scope != r.scope {
		t.Fatalf("%+v", set)
	}
	if err := userconnector.CheckGrant(r.state, g, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestApprovingAGrantRefusesWhatThisMachineDoesNotRun(t *testing.T) {
	r := newUserCallRig(t)
	r.d.userCalls.revision = func(string) string { return "" }
	if _, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail", Operations: []string{"send"}}); err == nil {
		t.Fatal("approved a connector that is not here")
	}
	if _, err := r.d.approveUserGrant(t.Context(), &wire.UserConnectorGrantApprove{Project: "p1", Connector: "mail"}); err == nil {
		t.Fatal("approved no tools")
	}
}
