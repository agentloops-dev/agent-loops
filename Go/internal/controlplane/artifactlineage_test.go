package controlplane

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestArtifactLineagePinsSubjectsAndDeploys(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	host := p.host("BUILD-MAC")
	_, admin := p.client("Window")
	setFlag := func(client *controllink.Session, on bool) {
		t.Helper()
		value, err := json.Marshal(map[string]bool{"artifacts": on})
		must(t, err)
		call(t, client, "", "user/setSettings", wire.UserSettingsPart{Part: wire.UserSettingsPartNameArtifactFeatures, Value: value})
	}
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
	if got := callError(t, admin, "", "artifacts/put", buildRequest); !strings.Contains(got, "Turn on") {
		t.Fatalf("subject write with flag off: %s", got)
	}
	setFlag(admin, true)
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
	deploy := wire.LineageNode{Kind: lineage.KindDeploy, Ref: "github:deploy:org/repo#42"}
	sync, err := json.Marshal(wire.DeploysSync{Deploys: []wire.DeployDeliveryFact{{
		Ref: deploy.Ref, Component: "org/repo", State: wire.DeployStateSucceeded, At: wire.DateOf(time.Now()),
		ArtifactRefs: []string{output.Version.Ref, output.Artifact.Ref, output.Version.Ref},
	}}})
	must(t, err)
	_, err = p.s.methods.HostSaid(host.member.Host, "deploys/sync", sync)
	must(t, err)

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
	requireLink(fromOutput, built, deploy, lineage.RelUsedBy)
	requireLink(walk(admin, input), built, input, lineage.RelBuiltFrom)
	fromDeploy := walk(admin, deploy)
	requireLink(fromDeploy, built, deploy, lineage.RelUsedBy)
	if len(fromDeploy.Links) != 1 {
		t.Fatalf("deploy should have one link to the pinned version: %+v", fromDeploy.Links)
	}
	for _, ref := range []string{base.Artifact.Ref, replacement.Version.Ref} {
		if graph := walk(admin, artifact(ref)); len(graph.Links) != 0 {
			t.Fatalf("new head has links to the old version: %+v", graph.Links)
		}
	}
	member := p.invite(admin, "Bea", wire.UserRoleMember)
	setFlag(member.window, true)
	if graph := walk(member.window, built); len(graph.Links) != 0 {
		t.Fatalf("member saw another project's lineage: %+v", graph.Links)
	}
	setFlag(admin, false)
	if graph := walk(admin, built); len(graph.Links) != 0 {
		t.Fatalf("artifact lineage available with flag off: %+v", graph.Links)
	}
	if graph := walk(admin, deploy); len(graph.Links) != 0 {
		t.Fatalf("deploy artifact links available with flag off: %+v", graph.Links)
	}
}
