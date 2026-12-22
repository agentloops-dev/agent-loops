package controlplane

import (
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestProjectConnectorConfigurationIsRevisionedAndScoped(t *testing.T) {
	t.Parallel()

	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	host := p.host("PROJECT-CONNECTORS").member.Host
	unjoined := p.host("UNJOINED-CONNECTORS").member.Host
	joined := wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Project: "mail", Name: "Mail", Folder: "file:///mail"}}}
	busSay[wire.MachineProjects](t, p, host, wire.CallProjectsJoined.Name, joined)
	owner := p.s.ownerOf(host)
	save := wire.ProjectConnectorSet{Project: "mail", Name: "mailbox", Definition: &wire.ProjectConnectorDefinition{
		Kind: "email", Endpoint: "imaps://imap.example.com", UserSecret: "MAIL_USER", PasswordSecret: "MAIL_PASSWORD",
	}}
	var rpc *RPCError
	if _, err := p.s.methods.setProjectConnector(t.Context(), save, "foreign", false); !errors.As(err, &rpc) || rpc.Code != notInProject {
		t.Fatalf("foreign user changed the connector: %v", err)
	}
	first, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(first.Connectors) != 1 || first.Connectors[0].Definition.Endpoint != "imaps://imap.example.com:993" {
		t.Fatalf("first save: %+v, %v", first, err)
	}
	read := busSay[wire.ProjectConnectors](t, p, host, wire.CallProjectsConnectors.Name, wire.ProjectScope{Project: new("mail")})
	if len(read.Connectors) != 1 || read.Connectors[0] != first.Connectors[0] {
		t.Fatalf("project machine received %+v", read)
	}
	if _, err := p.s.machineProjectConnectors(t.Context(), unjoined, "mail"); !errors.As(err, &rpc) || rpc.Code != notInProject {
		t.Fatalf("a machine with no project folder read the connector: %v", err)
	}
	if _, err := p.s.methods.HostSaid(host, wire.CallProjectsSetConnector.Name, nil); !errors.As(err, &rpc) || rpc.Code != methodNotFound {
		t.Fatalf("machine channel supports connector writes: %v", err)
	}
	if _, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false); !errors.As(err, &rpc) || rpc.Code != changedElsewhere {
		t.Fatalf("stale revision accepted: %v", err)
	}
	save.Revision = first.Connectors[0].Revision
	unchanged, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(unchanged.Connectors) != 1 || unchanged.Connectors[0].Revision != save.Revision {
		t.Fatalf("unchanged save: %+v, %v", unchanged, err)
	}
	save.Definition.PasswordSecret = "NEXT_PASSWORD"
	next, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(next.Connectors) != 1 || next.Connectors[0].Revision <= save.Revision {
		t.Fatalf("revised save: %+v, %v", next, err)
	}
	save.Revision, save.Definition = next.Connectors[0].Revision, nil
	removed, err := p.s.methods.setProjectConnector(t.Context(), save, owner, false)
	if err != nil || len(removed.Connectors) != 0 {
		t.Fatalf("remove: %+v, %v", removed, err)
	}
	foreign := &records.Project{ID: "mail", Owner: "elsewhere"}
	if p.s.canEditProjectConnectors(foreign, owner, false) {
		t.Fatal("another project's record was visible to the caller")
	}
}
