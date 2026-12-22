package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type artifactToolsFixture struct {
	d      *Daemon
	window *conn
	folder string
	agent  wire.Agent
	asks   []wire.ArtifactAgentAsk
}

// newArtifactToolsFixture is a folder joined to a project, a session in it, and a control
// plane that keeps artifacts for agents.
func newArtifactToolsFixture(t *testing.T) *artifactToolsFixture {
	t.Helper()
	d, window := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	folder := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(folder, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(folder, ".agents", "folder.json"), []byte(`{"project":"`+attachTopic+`"}`), 0o600))
	must(t, d.Store.SaveFolders([]wire.Folder{{Folder: store.FolderURL(folder), AddedAt: now()}}))
	agent := wire.Agent{ID: store.NewUUID(), RuntimeID: "claude", Cwd: store.FolderURL(folder), State: wire.AgentStateFinished,
		EndedReason: reason(wire.EndedReasonEndTurn), CreatedAt: now(), LastActivityAt: now()}
	must(t, d.Store.Save(agent))
	f := &artifactToolsFixture{d: d, window: window, folder: folder, agent: agent}
	d.documents.Lock()
	d.documents.inventories = map[string]documentInventory{folder: {topic: attachTopic}}
	d.documents.Unlock()
	d.SetControlCapabilities(func() []string { return []string{wire.CapArtifactsDocument1, wire.CapArtifactsAgent1} })
	notes := "rollback in two steps\n"
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != wire.CallArtifactsAgent.Name {
			return nil, fmt.Errorf("unexpected call: %s", method)
		}
		ask := params.(wire.ArtifactAgentAsk)
		f.asks = append(f.asks, ask)
		if ask.Folder != store.FolderURL(folder) || ask.Session != agent.ID {
			return nil, fmt.Errorf("unexpected ask: %+v", ask)
		}
		record := wire.Artifact{ID: "build", Topic: attachTopic, Ref: artifacts.NameRef(attachTopic, "build").String(), Name: "build", Kind: "build", Versions: 1}
		version := wire.ArtifactVersion{Number: 1, Digest: "sha256:v1", Ref: "agents:artifact:" + attachTopic + "#sha256:v1", Author: "session:" + string(agent.ID), Created: "2026-12-01T10:00:00Z"}
		switch {
		case ask.Put != nil:
			return json.Marshal(wire.ArtifactAgentResult{Put: &wire.ArtifactPutResult{Artifact: record, Version: version}})
		case ask.List != nil:
			return json.Marshal(wire.ArtifactAgentResult{Page: &wire.ArtifactListPage{Artifacts: []wire.Artifact{record}}})
		case ask.Get != nil:
			title := "notes.txt"
			layer := wire.ArtifactLayer{Title: &title, MediaType: "text/plain; charset=utf-8", Size: int64(len(notes))}
			if isTrue(ask.Get.Content) {
				layer.Data = []byte(notes)
			}
			version.Layers = []wire.ArtifactLayer{layer}
			return json.Marshal(wire.ArtifactAgentResult{Got: &wire.ArtifactGot{Artifact: record, Version: version}})
		}
		return json.Marshal(wire.ArtifactAgentResult{Versions: &wire.ArtifactVersionPage{Versions: []wire.ArtifactVersion{version}}})
	})
	return f
}

func toolArgs(t *testing.T, v map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for key, value := range v {
		raw, err := json.Marshal(value)
		must(t, err)
		out[key] = raw
	}
	return out
}

// The Brief names the tools only where the folder's project keeps artifacts for the
// person now: the control plane can, and the person's flag lets this machine read them.
func TestTheArtifactsBriefLineIsGated(t *testing.T) {
	t.Parallel()
	f := newArtifactToolsFixture(t)
	if !strings.Contains(f.d.brief(&f.agent), "publish_artifact") {
		t.Fatal("no artifacts line where the project keeps artifacts")
	}
	f.d.documents.Lock()
	f.d.documents.inventories[f.folder] = documentInventory{topic: attachTopic, denied: true}
	f.d.documents.Unlock()
	if strings.Contains(f.d.brief(&f.agent), "publish_artifact") {
		t.Fatal("an artifacts line with the person's flag off")
	}
	f.d.documents.Lock()
	f.d.documents.inventories[f.folder] = documentInventory{topic: attachTopic}
	f.d.documents.Unlock()
	f.d.SetControlCapabilities(func() []string { return []string{wire.CapArtifactsDocument1} })
	if strings.Contains(f.d.brief(&f.agent), "publish_artifact") {
		t.Fatal("an artifacts line on a control plane without artifacts.agent/1")
	}
	other := f.agent
	other.Cwd = store.FolderURL(t.TempDir())
	f.d.SetControlCapabilities(func() []string { return []string{wire.CapArtifactsAgent1} })
	if strings.Contains(f.d.brief(&other), "publish_artifact") {
		t.Fatal("an artifacts line in a folder with no project")
	}
}

func TestPublishArtifactSendsTheFilesAsOneVersion(t *testing.T) {
	t.Parallel()
	f := newArtifactToolsFixture(t)
	out := filepath.Join(f.folder, "dist")
	must(t, os.MkdirAll(out, 0o750))
	must(t, os.WriteFile(filepath.Join(out, "app.tar.gz"), []byte("tarball"), 0o600))
	must(t, os.WriteFile(filepath.Join(out, "chart.svg"), []byte("<svg/>"), 0o600))
	said, err := f.d.publishArtifact(f.agent.ID, toolArgs(t, map[string]any{"id": "build", "kind": "build",
		"paths": []string{filepath.Join(out, "app.tar.gz"), filepath.Join(out, "chart.svg")}, "labels": map[string]string{"ci": "green"}}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, "agents:artifact:"+attachTopic+"#sha256:v1") || !strings.Contains(said, "agents:artifact:"+attachTopic+"#build") {
		t.Fatalf("said %q", said)
	}
	put := f.asks[0].Put
	if put == nil || put.Topic != attachTopic || put.ID != "build" || put.Kind == nil || *put.Kind != "build" || put.Labels["ci"] != "green" || len(put.Layers) != 2 {
		t.Fatalf("put = %+v", put)
	}
	if l := put.Layers[1]; l.Title != "chart.svg" || l.MediaType != "image/svg+xml" || string(l.Data) != "<svg/>" {
		t.Fatalf("layer = %+v", l)
	}
	// A file outside the session's folders, or two files of one name, publish nothing.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	must(t, os.WriteFile(outside, []byte("no"), 0o600))
	for _, paths := range [][]string{{outside}, {filepath.Join(out, "chart.svg"), filepath.Join(out, "chart.svg")}, {"relative.txt"}, {}} {
		if _, err := f.d.publishArtifact(f.agent.ID, toolArgs(t, map[string]any{"id": "build", "paths": paths})); err == nil {
			t.Fatalf("published %v", paths)
		}
	}
	if len(f.asks) != 1 {
		t.Fatalf("asked %d times", len(f.asks))
	}
	notes := heard(t, f.window, 20)[wire.NotifyAgentArtifactPublished.Name]
	if len(notes) != 1 {
		t.Fatalf("got %d publication notifications, want 1", len(notes))
	}
	var note wire.ArtifactPublishedNotification
	mustUnmarshal(t, notes[0], &note)
	want := wire.ArtifactPublishedNotification{
		AgentID: f.agent.ID, Project: attachTopic, VersionRef: "agents:artifact:" + attachTopic + "#sha256:v1",
	}
	if note != want {
		t.Fatalf("publication = %+v, want %+v", note, want)
	}
}

func TestReadArtifactsListsReadsAndSaves(t *testing.T) {
	t.Parallel()
	f := newArtifactToolsFixture(t)
	said, err := f.d.readArtifacts(f.agent.ID, toolArgs(t, map[string]any{"kind": "build"}))
	if err != nil || !strings.Contains(said, "agents:artifact:"+attachTopic+"#build") {
		t.Fatalf("list said %q, %v", said, err)
	}
	if list := f.asks[0].List; list == nil || list.Topic != attachTopic || list.Kind == nil || *list.Kind != "build" {
		t.Fatalf("list = %+v", list)
	}
	// A small text file comes back in the answer, read by the version's own ref.
	said, err = f.d.readArtifacts(f.agent.ID, toolArgs(t, map[string]any{"ref": "build"}))
	if err != nil || !strings.Contains(said, "rollback in two steps") {
		t.Fatalf("get said %q, %v", said, err)
	}
	if first, second := f.asks[1].Get, f.asks[2].Get; first.Ref != artifacts.NameRef(attachTopic, "build").String() || isTrue(first.Content) ||
		second.Ref != "agents:artifact:"+attachTopic+"#sha256:v1" || !isTrue(second.Content) {
		t.Fatalf("gets = %+v, %+v", first, second)
	}
	dir := filepath.Join(f.folder, "out")
	said, err = f.d.readArtifacts(f.agent.ID, toolArgs(t, map[string]any{"ref": "build", "save_to": dir}))
	if err != nil || !strings.Contains(said, "saved to "+filepath.Join(dir, "notes.txt")) {
		t.Fatalf("save said %q, %v", said, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "notes.txt")); err != nil || string(data) != "rollback in two steps\n" {
		t.Fatalf("saved %q, %v", data, err)
	}
	if _, err := f.d.readArtifacts(f.agent.ID, toolArgs(t, map[string]any{"ref": "build", "save_to": t.TempDir()})); err == nil {
		t.Fatal("saved outside the session's folders")
	}
	said, err = f.d.readArtifacts(f.agent.ID, toolArgs(t, map[string]any{"ref": "build", "versions": true}))
	if err != nil || !strings.Contains(said, "session:"+string(f.agent.ID)) {
		t.Fatalf("versions said %q, %v", said, err)
	}
}

func isTrue(b *bool) bool { return b != nil && *b }
