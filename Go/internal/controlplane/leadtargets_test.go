package controlplane

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The project's machines reserve a target with one authority: a start on the second machine gets
// the first one's lead, the lead moves with its session, and a machine outside the project
// cannot read or reserve (#8105).
func TestProjectLeadTargetsAreOneAuthority(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	first, second, outsider := p.host("MAC"), p.host("LINUX"), p.host("OTHER")
	const project = "p-lead-targets-test"
	joinFolders(t, p, first.member.Host, wire.JoinedFolder{Folder: "file:///mac/", Name: "App", Project: project})
	joinFolders(t, p, second.member.Host, wire.JoinedFolder{Folder: "file:///linux/", Name: "App", Project: project})
	ask := func(host *fakeHost, r leadtargets.Request) (leadtargets.Answer, error) {
		r.Project = project
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		data, err := host.uplink.Ask(ctx, wire.CallMachineLeadTargets.Name, r)
		if err != nil {
			return leadtargets.Answer{}, err
		}
		var out leadtargets.Answer
		must(t, json.Unmarshal(data, &out))
		return out, nil
	}
	target := leadtargets.Target{Kind: leadtargets.KindIssue, Ref: "github:issue:acme/app#7"}
	if _, err := ask(outsider, leadtargets.Request{Operation: leadtargets.OpLookup, Target: target}); err == nil {
		t.Fatal("a machine with no folder in the project read its leads")
	}
	mine := records.NewUUID()
	a, err := ask(first, leadtargets.Request{Operation: leadtargets.OpReserve, Target: target, Session: mine, Request: records.NewUUID()})
	must(t, err)
	if !a.Made || a.Lead == nil || a.Lead.Machine != first.member.Host {
		t.Fatalf("the first reservation: %+v", a)
	}
	a, err = ask(second, leadtargets.Request{Operation: leadtargets.OpReserve, Target: target, Session: records.NewUUID()})
	must(t, err)
	if a.Made || a.Lead == nil || a.Lead.Session != mine {
		t.Fatalf("the second machine's start must get the first one's lead: %+v", a)
	}
	a, err = ask(second, leadtargets.Request{Operation: leadtargets.OpSet, Target: target, Session: mine, State: leadtargets.Active, Moved: true})
	must(t, err)
	if a.Lead == nil || a.Lead.Machine != second.member.Host || a.Lead.Session != mine {
		t.Fatalf("the lead moved with its session: %+v", a)
	}
}
