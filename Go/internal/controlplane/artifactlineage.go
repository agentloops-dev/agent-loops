package controlplane

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Add the version's direct links to the existing graph before walking it. Artifact
// relations come from committed manifests and the scoped copies of deploy records.
func (m *Methods) addArtifactLineage(ctx context.Context, g *mergedLineage, node wire.LineageNode, scope *wire.ReportScope, person string) (wire.LineageNode, error) {
	if person == "" || (node.Kind != lineage.KindArtifact && node.Kind != lineage.KindDeploy) {
		return node, nil
	}
	enabled, err := m.artifactFeaturesEnabled(ctx, person)
	if err != nil || !enabled {
		return node, err
	}

	var links []wire.LineageLink
	if node.Kind == lineage.KindArtifact {
		ref, err := artifacts.ParseRef(node.Ref)
		if err != nil || !ref.Stored() || m.artifactPolicyAccess(ref.Topic, ref.ID, person) != nil {
			return node, nil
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
		links, err = m.subjectLinks(ctx, node, ref, version)
		if err != nil {
			return node, artifactFailure(err)
		}
	}

	deploys, _, err := m.s.scopeDeploys(ctx, scope, person)
	if err != nil {
		return node, err
	}
	deployLinks, err := m.artifactDeployLinks(ctx, node, person, deploys)
	if err != nil {
		return node, artifactFailure(err)
	}
	for _, link := range slices.Concat(links, deployLinks) {
		g.links = append(g.links, link)
		g.hostOf = append(g.hostOf, "")
	}
	if len(links)+len(deployLinks) > 0 {
		g.sortLinks()
	}
	return node, nil
}

func (m *Methods) subjectLinks(ctx context.Context, node wire.LineageNode, ref artifacts.Ref, version artifacts.Version) ([]wire.LineageLink, error) {
	var links []wire.LineageLink
	if version.Subject != nil {
		subject := artifacts.VersionRef(ref.Topic, blobstore.Digest(version.Subject.Digest))
		links = append(links, wire.LineageLink{
			From: node, To: artifactNode(subject), Rel: lineage.RelBuiltFrom,
			Source: lineage.SourceComputed, At: wire.DateOf(version.Created),
		})
	}
	referrers, err := m.artifacts.Referrers(ctx, ref)
	for _, dependent := range referrers {
		links = append(links, wire.LineageLink{
			From: artifactNode(artifacts.VersionRef(ref.Topic, dependent.Digest)), To: node, Rel: lineage.RelBuiltFrom,
			Source: lineage.SourceComputed, At: wire.DateOf(dependent.Created),
		})
	}
	return links, err
}

func (m *Methods) artifactDeployLinks(ctx context.Context, node wire.LineageNode, person string, deploys []wire.DeployDeliveryFact) ([]wire.LineageLink, error) {
	slices.SortStableFunc(deploys, func(a, b wire.DeployDeliveryFact) int {
		return cmp.Compare(b.At, a.At)
	})
	var links []wire.LineageLink
	for _, fact := range deploys {
		deploy := wire.LineageNode{Kind: lineage.KindDeploy, Ref: fact.Ref}
		if node.Kind == lineage.KindDeploy && node != deploy {
			continue
		}
		refs := fact.ArtifactRefs
		if node.Kind == lineage.KindArtifact {
			if !slices.Contains(refs, node.Ref) {
				continue
			}
			// The requested version already passed the artifact access check.
			refs = []string{node.Ref}
		} else {
			refs = m.visibleDeployArtifactRefs(refs, person)
		}
		for _, raw := range refs {
			if node.Kind == lineage.KindDeploy {
				ref, _ := artifacts.ParseRef(raw)
				_, version, err := m.artifacts.Get(ctx, ref)
				switch {
				case errors.Is(err, artifacts.ErrNotFound):
					continue
				case err != nil:
					return nil, err
				case version.Tombstone:
					continue
				}
			}
			links = append(links, wire.LineageLink{
				From: wire.LineageNode{Kind: lineage.KindArtifact, Ref: raw}, To: deploy,
				Rel: lineage.RelUsedBy, Source: lineage.SourceComputed, At: fact.At,
			})
		}
		if len(links) >= lineage.MostAnswer {
			break
		}
	}
	return links, nil
}

func artifactNode(ref artifacts.Ref) wire.LineageNode {
	return wire.LineageNode{Kind: lineage.KindArtifact, Ref: ref.String()}
}
