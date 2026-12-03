package controlplane

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// artifacts/agent (#5959): a machine publishes and reads for its session only in a project
// that one of its folders joined, and only with its owner's Artifacts flag on.
func TestAgentArtifactsCheckTheFlagTheFolderAndTheAuthor(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("AGENT-MAC")
	_, window := p.client("Window")
	var project wire.Project
	must(t, json.Unmarshal(call(t, window, "", "projects/set", wire.ProjectSet{Name: "Relay"}), &project))
	folder := wire.URL("file:///workspace/")
	session := wire.UUID("5A1D2C3B-0000-4000-8000-000000000001")
	send := func(ask wire.ArtifactAgentAsk) (wire.ArtifactAgentResult, error) {
		t.Helper()
		ask.Folder, ask.Session = folder, session
		raw, err := json.Marshal(ask)
		must(t, err)
		out, err := p.s.methods.HostSaid(box.member.Host, wire.CallArtifactsAgent.Name, raw)
		if err != nil {
			return wire.ArtifactAgentResult{}, err
		}
		return out.(wire.ArtifactAgentResult), nil
	}
	kind := wire.ArtifactKindBuild
	put := wire.ArtifactAgentAsk{Put: &wire.ArtifactPut{Topic: project.ID, ID: "app", Kind: &kind,
		Layers: []wire.ArtifactLayerPut{{Title: "app.tar.gz", MediaType: "application/gzip", Data: []byte("one")}}}}
	if _, err := send(put); err == nil || !strings.Contains(err.Error(), "Artifacts") {
		t.Fatalf("published with the flag off: %v", err)
	}
	call(t, window, "", "user/setSettings", wire.UserSettingsPart{
		Part: wire.UserSettingsPartNameArtifactFeatures, Value: json.RawMessage(`{"artifacts":true}`),
	})
	if _, err := send(put); err == nil {
		t.Fatal("published before the folder joined the project")
	}
	raw, err := json.Marshal(wire.ProjectsJoined{Folders: []wire.JoinedFolder{{Folder: folder, Name: "workspace", Project: project.ID}}})
	must(t, err)
	_, err = p.s.methods.HostSaid(box.member.Host, "projects/joined", raw)
	must(t, err)
	first, err := send(put)
	must(t, err)
	if first.Put == nil || first.Put.Version.Number != 1 || first.Put.Version.Author != "session:"+string(session) ||
		deref(first.Put.Version.Capture) != "manual" {
		t.Fatalf("first = %+v", first.Put)
	}
	// The same id again is the next version, after the head: no second head.
	put.Put.Kind = nil
	put.Put.Layers[0].Data = []byte("two")
	second, err := send(put)
	must(t, err)
	if second.Put.Version.Number != 2 || len(second.Put.Version.Parents) != 1 || second.Put.Version.Parents[0] != first.Put.Version.Digest || deref(second.Put.Diverged) {
		t.Fatalf("second = %+v", second.Put)
	}
	// An agent sends no parents, subject or delete of its own.
	refused := put
	refused.Put = new(*put.Put)
	refused.Put.Tombstone = new(true)
	if _, err := send(refused); err == nil {
		t.Fatal("an agent deleted an artifact")
	}
	got, err := send(wire.ArtifactAgentAsk{Get: &wire.ArtifactGet{Ref: first.Put.Version.Ref, Content: new(true)}})
	must(t, err)
	if got.Got == nil || len(got.Got.Version.Layers) != 1 || string(got.Got.Version.Layers[0].Data) != "one" {
		t.Fatalf("got = %+v", got.Got)
	}
	page, err := send(wire.ArtifactAgentAsk{List: &wire.ArtifactListAsk{Topic: project.ID}})
	must(t, err)
	if page.Page == nil || len(page.Page.Artifacts) != 1 || page.Page.Artifacts[0].Versions != 2 {
		t.Fatalf("page = %+v", page.Page)
	}
	versions, err := send(wire.ArtifactAgentAsk{Versions: &wire.ArtifactVersionsAsk{Ref: first.Put.Artifact.Ref}})
	must(t, err)
	if versions.Versions == nil || len(versions.Versions.Versions) != 2 {
		t.Fatalf("versions = %+v", versions.Versions)
	}
	if _, err := send(wire.ArtifactAgentAsk{List: &wire.ArtifactListAsk{Topic: project.ID}, Get: &wire.ArtifactGet{Ref: first.Put.Artifact.Ref}}); err == nil {
		t.Fatal("two asks in one")
	}
	if _, err := send(wire.ArtifactAgentAsk{List: &wire.ArtifactListAsk{Topic: "another"}}); err == nil {
		t.Fatal("listed a project the folder did not join")
	}
}
