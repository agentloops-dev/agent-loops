package controlplane

import (
	"context"

	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectAdmissionUsesRegisteredMachineIdentity(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	first, second, outsider := p.host("MAC"), p.host("LINUX"), p.host("OTHER")
	const project = "p-admission-test"
	joinFolders(t, p, first.member.Host, wire.JoinedFolder{Folder: "file:///mac/", Name: "App", Project: project})
	joinFolders(t, p, second.member.Host, wire.JoinedFolder{Folder: "file:///linux/", Name: "App", Project: project})
	ask := func(host *fakeHost, r sessionadmission.Request) (sessionadmission.Answer, error) {
		r.Project = project
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		data, err := host.uplink.Ask(ctx, wire.CallMachineSessionAdmission.Name, r)
		if err != nil {
			return sessionadmission.Answer{}, err
		}
		var out sessionadmission.Answer
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out, nil
	}
	if _, err := ask(outsider, sessionadmission.Request{Operation: sessionadmission.Snapshot}); err == nil {
		t.Fatal("a machine with no folder in the project read its admission ledger")
	}
	_, err := ask(first, sessionadmission.Request{Operation: sessionadmission.Configure})
	must(t, err)
	one := sessionadmission.Limits{Working: 1, Total: 1, Pending: 1}
	a, err := ask(first, sessionadmission.Request{Operation: sessionadmission.Enroll, Limits: one})
	must(t, err)
	if !a.Ready || a.Active {
		t.Fatalf("the other machine has yet to enroll: %#v", a)
	}
	a, err = ask(second, sessionadmission.Request{Operation: sessionadmission.Enroll, Limits: sessionadmission.DefaultLimits()})
	must(t, err)
	if !a.Active || a.Limits != one {
		t.Fatalf("both enrolled machines must use the same policy: %#v", a)
	}

	reserve := func(id string) sessionadmission.Request {
		return sessionadmission.Request{Operation: sessionadmission.ReservePlaces, Reservation: sessionadmission.Reserve{
			Session: id, Token: id, At: time.Now().UTC(), Total: true, Working: true, Queue: true,
		}}
	}
	start := reserve(records.NewUUID())
	a, err = ask(first, start)
	must(t, err)
	if a.Claim.Host != first.member.Host {
		t.Fatalf("the reservation must use the enrolled machine: %#v", a)
	}
	first.stop()
	// The disconnected owner still holds its place: an agent's start is refused at the
	// total, with the limit and the count (#8542).
	refused := reserve(records.NewUUID())
	a, err = ask(second, refused)
	must(t, err)
	if a.Wait != sessionadmission.ErrTotal.Error() || a.Limits.Total != 1 || a.Total != 1 {
		t.Fatalf("the disconnected owner still holds its place: %#v", a)
	}
}
