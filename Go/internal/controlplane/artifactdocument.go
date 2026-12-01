package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (m *Methods) artifactDocument(ctx context.Context, host string, params json.RawMessage) (any, error) {
	ask, err := require[wire.ArtifactDocumentAsk](params, "ArtifactDocumentAsk")
	if err != nil {
		return nil, err
	}
	person := m.s.ownerOf(host)
	if m.records.Host(host) == nil || person == "" || m.s.suspended(person) {
		return nil, fail(notPermitted, "Only a joined machine can capture a document.")
	}
	enabled, err := m.artifactFeaturesEnabled(ctx, person)
	if err != nil {
		return nil, err
	}
	if err := m.artifactBrowseAccess(ctx, ask.Topic, person, enabled); err != nil {
		return nil, err
	}
	folders, err := m.s.joinedFolders(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(folders[host], func(f wire.JoinedFolder) bool {
		return f.Folder == ask.Folder && f.Project == ask.Topic
	}) {
		return nil, fail(notPermitted, "Join this folder to the project before capturing documents.")
	}
	if ask.ID == "" && ask.Layer == nil {
		return m.ownedDocuments(ctx, ask.Topic, deref(ask.Cursor))
	}
	// A joined project identifies the repository across its clones. Local
	// paths and machine IDs can change without moving the artifact's source.
	source := artifacts.Source{Folder: ask.Topic, Path: ask.Path, Mode: ask.Mode}
	if !artifacts.ValidSourcePath(ask.Path) || ask.Mode == artifacts.Owned && !strings.HasPrefix(ask.Path, artifacts.OwnedDirectory) ||
		ask.Mode == artifacts.Tracked && deref(ask.Branch) == "" ||
		ask.Mode != artifacts.Owned && ask.Mode != artifacts.Tracked {
		return nil, fail(invalidParams, "Use a relative path and a valid document mode.")
	}
	return m.readOrCaptureDocument(ctx, ask, source, host, person)
}

func (m *Methods) readOrCaptureDocument(ctx context.Context, ask wire.ArtifactDocumentAsk, source artifacts.Source, host, person string) (wire.ArtifactDocumentState, error) {
	rec, err := m.artifacts.Record(ctx, ask.Topic, ask.ID)
	if err != nil && !errors.Is(err, artifacts.ErrNotFound) {
		return wire.ArtifactDocumentState{}, artifactFailure(err)
	}
	if rec.Source != nil && *rec.Source != source {
		return wire.ArtifactDocumentState{}, fail(notPermitted, "This artifact is bound to a different document.")
	}
	branch := deref(ask.Branch)
	if ask.Layer != nil {
		if rec.Deleted {
			return wire.ArtifactDocumentState{}, fail(notPermitted, "This document has been deleted.")
		}
		return m.captureDocument(ctx, ask, source, host, person, rec.DocumentHead(branch))
	}
	state := rec.DocumentHead(branch)
	if state.Head == "" || rec.Deleted {
		return wire.ArtifactDocumentState{}, nil
	}
	_, version, err := m.artifacts.Get(ctx, artifacts.VersionRef(ask.Topic, state.Head))
	if err != nil {
		return wire.ArtifactDocumentState{}, artifactFailure(err)
	}
	if len(version.Layers) != 1 {
		return wire.ArtifactDocumentState{}, fail(invalidParams, "A bound document has one file.")
	}
	out := documentState(version, len(state.Heads) > 1)
	if !out.Diverged && (ask.Mode == artifacts.Owned || version.Restored) && out.Content != deref(ask.KnownContent) {
		data, err := m.artifacts.Content(ctx, version)
		if err != nil {
			return wire.ArtifactDocumentState{}, artifactFailure(err)
		}
		out.Layer = &wire.ArtifactLayer{Digest: out.Content, MediaType: version.Layers[0].MediaType, Size: version.Layers[0].Size, Data: data[0]}
	}
	return out, nil
}

func documentState(version artifacts.Version, diverged bool) wire.ArtifactDocumentState {
	return wire.ArtifactDocumentState{Head: string(version.Digest), Content: version.Layers[0].Digest.String(), Diverged: diverged, Restore: new(version.Restored)}
}

func (m *Methods) captureDocument(ctx context.Context, ask wire.ArtifactDocumentAsk, source artifacts.Source, host, person string, head artifacts.BranchHeads) (wire.ArtifactDocumentState, error) {
	author := deref(ask.Author)
	switch {
	case author == "person:"+person:
	case strings.HasPrefix(author, "session:") && records.IsUUID(strings.TrimPrefix(author, "session:")):
	default:
		author = "unknown"
	}
	id := deref(ask.CaptureID)
	if id == "" || len(id) > 64 || ask.Layer.Title != path.Base(ask.Path) {
		return wire.ArtifactDocumentState{}, fail(invalidParams, "Use a capture ID and the bound file name.")
	}
	put := artifacts.Put{Topic: ask.Topic, ID: ask.ID, Kind: "document", Author: author,
		CaptureID: host + "/" + id, Capture: deref(ask.Capture), Source: &source,
		Branch: deref(ask.Branch), Revision: deref(ask.Revision),
		Layers: []artifacts.Layer{{Title: ask.Layer.Title, MediaType: ask.Layer.MediaType, Data: ask.Layer.Data}}}
	if parent := deref(ask.Head); parent != "" {
		if !blobstore.Digest(parent).Valid() {
			return wire.ArtifactDocumentState{}, fail(invalidParams, "Use a valid version digest.")
		}
		rec, version, err := m.artifacts.Get(ctx, artifacts.VersionRef(ask.Topic, blobstore.Digest(parent)))
		if err != nil {
			return wire.ArtifactDocumentState{}, artifactFailure(err)
		}
		if rec.ID != ask.ID || version.Tombstone || version.Branch != put.Branch {
			return wire.ArtifactDocumentState{}, fail(invalidParams, "Use a parent from this document's history.")
		}
		put.Parents = []blobstore.Digest{version.Digest}
		if len(version.Layers) == 1 && version.Layers[0].Digest.String() == string(blobstore.Of(ask.Layer.Data)) {
			return documentState(version, len(head.Heads) > 1), nil
		}
	}
	_, version, diverged, err := m.artifacts.Put(ctx, put)
	if err != nil {
		return wire.ArtifactDocumentState{}, artifactFailure(err)
	}
	return documentState(version, diverged), nil
}

func (m *Methods) ownedDocuments(ctx context.Context, project, cursor string) (wire.ArtifactDocumentState, error) {
	rows, next, err := m.artifacts.Browse(ctx, artifacts.Browse{Topic: project, Kind: "document", After: cursor})
	if err != nil {
		return wire.ArtifactDocumentState{}, artifactFailure(err)
	}
	out := wire.ArtifactDocumentState{Next: new(next)}
	for _, row := range rows {
		if row.Source != nil && row.Source.Mode == artifacts.Owned {
			out.Bindings = append(out.Bindings, wire.ArtifactDocumentBinding{ID: row.ID, Path: row.Source.Path})
		}
	}
	return out, nil
}
