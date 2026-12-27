package controlplane

import (
	"context"
	"errors"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Add the version's direct links to the existing graph before walking it. Artifact
// relations come from committed manifests.
func (m *Methods) addArtifactLineage(ctx context.Context, g *mergedLineage, node wire.LineageNode, person string) (wire.LineageNode, error) {
	if person == "" || node.Kind != lineage.KindArtifact {
		return node, nil
	}
	ref, err := artifacts.ParseRef(node.Ref)
	if err != nil || !ref.Stored() || m.artifactPolicyAccess(ref.Topic, ref.ID, person) != nil {
		return node, nil //nolint:nilerr // a ref that is not a stored artifact, or not one the person may see, adds no links
	}
	_, version, err := m.artifacts.Get(ctx, ref)
	if errors.Is(err, artifacts.ErrNotFound) || (err == nil && version.Tombstone) {
		return node, nil
	}
	if err != nil {
		return node, artifactFailure(err)
	}
	ref = artifacts.VersionRef(ref.Topic, version.Digest)
	node.Ref = ref.String()
	links, err := m.subjectLinks(ctx, node, ref, &version)
	if err != nil {
		return node, artifactFailure(err)
	}
	for _, link := range links {
		g.links = append(g.links, link)
		g.hostOf = append(g.hostOf, "")
	}
	if len(links) > 0 {
		g.sortLinks()
	}
	return node, nil
}

func (m *Methods) subjectLinks(ctx context.Context, node wire.LineageNode, ref artifacts.Ref, version *artifacts.Version) ([]wire.LineageLink, error) {
	var links []wire.LineageLink
	if version.Subject != nil {
		subject := artifacts.VersionRef(ref.Topic, blobstore.Digest(version.Subject.Digest))
		links = append(links, wire.LineageLink{
			From: node, To: artifactNode(subject), Rel: lineage.RelBuiltFrom,
			Source: lineage.SourceComputed, At: wire.DateOf(version.Created),
		})
	}
	referrers, err := m.artifacts.Referrers(ctx, ref)
	for i := range referrers {
		dependent := &referrers[i]
		links = append(links, wire.LineageLink{
			From: artifactNode(artifacts.VersionRef(ref.Topic, dependent.Digest)), To: node, Rel: lineage.RelBuiltFrom,
			Source: lineage.SourceComputed, At: wire.DateOf(dependent.Created),
		})
	}
	return links, err
}

func artifactNode(ref artifacts.Ref) wire.LineageNode {
	return wire.LineageNode{Kind: lineage.KindArtifact, Ref: ref.String()}
}
