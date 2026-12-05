package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (m *Methods) artifactBrowseAccess(ctx context.Context, topic, person string, enabled bool) error {
	if !enabled {
		return fail(notSupported, "Turn on Artifacts in Settings to browse project artifacts.")
	}
	project := m.records.Project(topic)
	if project == nil {
		return fail(notPermitted, "This project is unavailable.")
	}
	if m.s.isAdmin(person) || project.Owner == person {
		return nil
	}
	joined, err := m.s.joinedFolders(ctx)
	if err != nil {
		return err
	}
	for host, folders := range joined {
		if m.s.ownerOf(host) == person && slices.ContainsFunc(folders, func(folder wire.JoinedFolder) bool {
			return folder.Project == topic
		}) {
			return nil
		}
	}
	return fail(notPermitted, "You do not have access to this project's artifacts.")
}

// artifactReadRef authorizes a project before the caller can look up its record or bytes.
func (m *Methods) artifactReadRef(ctx context.Context, raw, person string, scoped, enabled bool) (artifacts.Ref, error) {
	ref, err := artifacts.ParseRef(raw)
	if err != nil {
		return artifacts.Ref{}, artifactFailure(err)
	}
	if scoped || m.records.Project(ref.Topic) != nil {
		err = m.artifactBrowseAccess(ctx, ref.Topic, person, enabled || !scoped)
	}
	return ref, err
}

func (m *Methods) listArtifacts(ctx context.Context, params json.RawMessage, person string, enabled bool) (any, error) {
	ask, err := require[wire.ArtifactListAsk](params, "ArtifactListAsk")
	if err != nil {
		return nil, err
	}
	if err := m.artifactBrowseAccess(ctx, ask.Topic, person, enabled); err != nil {
		return nil, err
	}
	query := artifacts.Browse{Topic: ask.Topic, Name: deref(ask.Name), Kind: string(deref(ask.Kind)),
		Label: deref(ask.Label), After: deref(ask.Cursor), Limit: int(deref(ask.Limit))}
	if ask.ChangedSince != nil {
		query.Since, err = time.Parse(time.RFC3339Nano, *ask.ChangedSince)
		if err != nil {
			return nil, fail(invalidParams, "Use a date and time with a time zone for changedSince.")
		}
	}
	rows, cursor, err := m.artifacts.Browse(ctx, query)
	if err != nil {
		return nil, artifactFailure(err)
	}
	page := wire.ArtifactListPage{Artifacts: make([]wire.Artifact, 0, len(rows))}
	for _, rec := range rows {
		page.Artifacts = append(page.Artifacts, artifactWire(rec))
	}
	if cursor != "" {
		page.Next = &cursor
	}
	return page, nil
}

// searchArtifacts answers a project's artifacts whose name or head text matches (#5961).
func (m *Methods) searchArtifacts(ctx context.Context, params json.RawMessage, person string, enabled bool) (any, error) {
	ask, err := require[wire.ArtifactSearchAsk](params, "ArtifactSearchAsk")
	if err != nil {
		return nil, err
	}
	if err := m.artifactBrowseAccess(ctx, ask.Topic, person, enabled); err != nil {
		return nil, err
	}
	hits, err := m.artifacts.Search(ctx, artifacts.Search{Topic: ask.Topic, Text: ask.Text, Kind: string(deref(ask.Kind)),
		Label: deref(ask.Label), Limit: int(deref(ask.Limit))})
	if err != nil {
		return nil, artifactFailure(err)
	}
	page := wire.ArtifactListPage{Artifacts: make([]wire.Artifact, 0, len(hits))}
	for _, hit := range hits {
		page.Artifacts = append(page.Artifacts, artifactWire(hit.Record))
	}
	return page, nil
}

func (m *Methods) restoreArtifact(ctx context.Context, params json.RawMessage, person string, enabled bool) (any, error) {
	ask, err := require[wire.ArtifactRestore](params, "ArtifactRestore")
	if err != nil {
		return nil, err
	}
	name, err := artifacts.ParseRef(ask.Ref)
	if err != nil || !name.Stored() {
		return nil, fail(invalidParams, "Use the artifact's name ref.")
	}
	if err := m.artifactBrowseAccess(ctx, name.Topic, person, enabled); err != nil {
		return nil, err
	}
	selected, err := artifacts.ParseRef(ask.Version)
	if err != nil || !selected.Stored() || selected.Topic != name.Topic {
		return nil, fail(invalidParams, "Use a version ref in the same project.")
	}
	_, isVersion := selected.Digest()
	_, nameIsDigest := name.Digest()
	if !isVersion || nameIsDigest || ask.ExpectedHead == "" {
		return nil, fail(invalidParams, "Use the artifact name, a version ref, and the expected head.")
	}
	rec, version, err := m.artifacts.RestoreBranch(ctx, name, selected, blobstore.Digest(ask.ExpectedHead), "person:"+person, deref(ask.Branch))
	if err != nil {
		return nil, artifactFailure(err)
	}
	return wire.ArtifactGot{Artifact: artifactWire(rec),
		Version: versionWire(rec.Topic, version.Entry, version.Layers, nil, m.artifactPolicyAccess(rec.Topic, rec.ID, person) == nil)}, nil
}
