package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// artifactAgent is artifacts/agent (#5959): a machine publishes or reads artifacts for one
// of its sessions. It acts as the machine's owner, in the project of a folder the machine
// joined, and only when the owner turned on Artifacts.
func (m *Methods) artifactAgent(ctx context.Context, host string, params json.RawMessage) (any, error) {
	ask, err := require[wire.ArtifactAgentAsk](params, "ArtifactAgentAsk")
	if err != nil {
		return nil, err
	}
	asks := 0
	for _, set := range []bool{ask.Put != nil, ask.Get != nil, ask.List != nil, ask.Versions != nil} {
		if set {
			asks++
		}
	}
	if asks != 1 || !records.IsUUID(string(ask.Session)) {
		return nil, fail(invalidParams, "Send a session and exactly one of put, get, list and versions.")
	}
	person := m.s.ownerOf(host)
	if m.records.Host(host) == nil || person == "" || m.s.suspended(person) {
		return nil, fail(notPermitted, "Only a joined machine publishes or reads artifacts for its sessions.")
	}
	enabled, err := m.artifactFeaturesEnabled(ctx, person)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, fail(notSupported, "Turn on Artifacts in Settings to publish and read artifacts.")
	}
	topic, err := m.artifactAgentTopic(ask)
	if err != nil {
		return nil, err
	}
	if err := m.artifactBrowseAccess(ctx, topic, person, enabled); err != nil {
		return nil, err
	}
	folders, err := m.s.joinedFolders(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(folders[host], func(f wire.JoinedFolder) bool {
		return f.Folder == ask.Folder && f.Project == topic
	}) {
		return nil, fail(notPermitted, "Join this folder to the project before an agent publishes or reads its artifacts.")
	}
	policy := m.artifactPolicyAccess(topic, "", person) == nil
	switch {
	case ask.Put != nil:
		put, err := m.publishForAgent(ctx, *ask.Put, string(ask.Session), policy)
		return wire.ArtifactAgentResult{Put: put}, err
	case ask.Get != nil:
		get := *ask.Get
		get.ProjectScoped = new(true)
		raw, _ := json.Marshal(get)
		got, err := m.getArtifact(ctx, raw, person, enabled)
		if err != nil {
			return nil, err
		}
		out := got.(wire.ArtifactGot)
		return wire.ArtifactAgentResult{Got: &out}, nil
	case ask.List != nil:
		raw, _ := json.Marshal(*ask.List)
		page, err := m.listArtifacts(ctx, raw, person, enabled)
		if err != nil {
			return nil, err
		}
		out := page.(wire.ArtifactListPage)
		return wire.ArtifactAgentResult{Page: &out}, nil
	default:
		versions := *ask.Versions
		versions.ProjectScoped = new(true)
		raw, _ := json.Marshal(versions)
		page, err := m.artifactVersions(ctx, raw, person, enabled)
		if err != nil {
			return nil, err
		}
		out := page.(wire.ArtifactVersionPage)
		return wire.ArtifactAgentResult{Versions: &out}, nil
	}
}

// artifactAgentTopic is the one project that the request names.
func (m *Methods) artifactAgentTopic(ask wire.ArtifactAgentAsk) (string, error) {
	switch {
	case ask.Put != nil:
		return ask.Put.Topic, nil
	case ask.List != nil:
		return ask.List.Topic, nil
	}
	raw := ""
	if ask.Get != nil {
		raw = ask.Get.Ref
	} else {
		raw = ask.Versions.Ref
	}
	ref, err := artifacts.ParseRef(raw)
	if err != nil {
		return "", artifactFailure(err)
	}
	if !ref.Stored() {
		return "", fail(invalidParams, "Name a stored artifact, agents:artifact:<project>#<id>.")
	}
	return ref.Topic, nil
}

// publishForAgent is one version that a session made. It is authored by the session, made
// by hand, and goes after the head the store has now. It never writes a bound document:
// the agent edits that as its file, and the capture loop makes the versions.
func (m *Methods) publishForAgent(ctx context.Context, request wire.ArtifactPut, session string, policy bool) (*wire.ArtifactPutResult, error) {
	if request.Subject != nil || deref(request.Tombstone) || len(request.Parents) > 0 || request.ResolutionBranch != nil {
		return nil, fail(invalidParams, "An agent publishes files only: no subject, delete, parents or resolution.")
	}
	put := artifactPut(request)
	put.Capture, put.Author, put.Session = "manual", "session:"+session, session
	rec, err := m.artifacts.Record(ctx, put.Topic, put.ID)
	switch {
	case errors.Is(err, artifacts.ErrNotFound):
	case err != nil:
		return nil, artifactFailure(err)
	case rec.Source != nil:
		return nil, fail(notPermitted, "%s is a document bound to a file. Edit its file: each saved edit becomes a version.", put.ID)
	case rec.Deleted:
		return nil, fail(notPermitted, "%s has been deleted.", put.ID)
	default:
		put.Parents = []blobstore.Digest{rec.Head}
	}
	rec, v, diverged, err := m.artifacts.Put(ctx, put)
	if err != nil {
		return nil, artifactFailure(err)
	}
	out := wire.ArtifactPutResult{Artifact: artifactWire(rec), Version: versionWire(rec.Topic, v.Entry, v.Layers, nil, policy)}
	if diverged {
		out.Diverged = &diverged
	}
	return &out, nil
}
