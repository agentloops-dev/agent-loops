package controlplane

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestArtifactLineagePinsSubjects(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, admin := p.client("Window")
	kind := wire.ArtifactKindBuild
	layer := wire.ArtifactLayerPut{MediaType: "text/plain", Title: "build", Data: []byte("output")}
	put := func(request wire.ArtifactPut) wire.ArtifactPutResult {
		t.Helper()
		request.Layers = []wire.ArtifactLayerPut{layer}
		var result wire.ArtifactPutResult
		must(t, json.Unmarshal(call(t, admin, "", "artifacts/put", request), &result))
		return result
	}
	base := put(wire.ArtifactPut{Topic: "project", ID: "base", Kind: &kind})
	buildRequest := wire.ArtifactPut{Topic: "project", ID: "output", Kind: &kind, Subject: &base.Artifact.Ref, Layers: []wire.ArtifactLayerPut{layer}}
	crossTopic := buildRequest
	crossTopic.Topic = "other"
	if got := callError(t, admin, "", "artifacts/put", crossTopic); !strings.Contains(got, "same topic") {
		t.Fatalf("cross-topic subject write: %s", got)
	}
	output := put(buildRequest)
	replacement := put(wire.ArtifactPut{Topic: "project", ID: "base", Parents: []string{base.Version.Digest}})

	artifact := func(ref string) wire.LineageNode {
		return wire.LineageNode{Kind: lineage.KindArtifact, Ref: ref}
	}

	walk := func(client *controllink.Session, node wire.LineageNode) wire.LineageGraph {
		t.Helper()
		var graph wire.LineageGraph
		must(t, json.Unmarshal(call(t, client, "", "lineage/walkAll", wire.LineageWalkAllRequest{Node: node}), &graph))
		return graph
	}
	requireLink := func(graph wire.LineageGraph, from, to wire.LineageNode, rel string) {
		t.Helper()
		if !slices.ContainsFunc(graph.Links, func(link wire.LineageLink) bool {
			return link.From == from && link.To == to && link.Rel == rel
		}) {
			t.Fatalf("missing %s link from %v to %v in %+v", rel, from, to, graph.Links)
		}
	}
	built, input := artifact(output.Version.Ref), artifact(base.Version.Ref)
	fromOutput := walk(admin, artifact(output.Artifact.Ref))
	requireLink(fromOutput, built, input, lineage.RelBuiltFrom)
	requireLink(walk(admin, input), built, input, lineage.RelBuiltFrom)
	for _, ref := range []string{base.Artifact.Ref, replacement.Version.Ref} {
		if graph := walk(admin, artifact(ref)); len(graph.Links) != 0 {
			t.Fatalf("new head has links to the old version: %+v", graph.Links)
		}
	}
	member := p.invite(admin, "Bea", wire.UserRoleMember)
	if graph := walk(member.window, built); len(graph.Links) != 0 {
		t.Fatalf("member saw another project's lineage: %+v", graph.Links)
	}
}
