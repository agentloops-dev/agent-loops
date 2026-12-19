package agentsd

import (
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestSessionRefsMigrateOriginalLinksOnce(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	a := seeded(t, d, folder, func(a *wire.Agent) {
		for _, word := range []string{"#12", "P#12", "OPS-42", "v1.2.3"} {
			a.Labels = append(a.Labels, wire.SessionLabel{Value: word, Owner: wire.SessionLabelOwnerPerson, AddedAt: now()})
		}
	})
	node := d.sessionNode(a.ID)
	old := forgeRepo{"github", "owner/original"}
	other := forgeRepo{"github", "owner/other"}
	d.link(node, old.issue(12), lineage.RelWorksOn, lineage.SourceStart)
	d.link(node, old.pr(12), lineage.RelWorksOn, lineage.SourceStart)
	d.link(node, other.pr(12), lineage.RelWorksOn, lineage.SourcePerson)
	scope := wire.ListRequest{AgentID: &a.ID}
	first := d.listAgents(scope)[0]
	second := d.listAgents(scope)[0]
	if refRevision(&first) != 1 || refRevision(&second) != 1 || *first.Revision != *second.Revision {
		t.Fatal("Migration did not save exactly once")
	}
	if len(first.WorksOn) != 1 || first.WorksOn[0].Ref.Key.ScopeID != old.path ||
		first.WorksOn[0].Owner != wire.SessionLabelOwnerPerson || !slices.Equal(first.Labels, a.Labels) {
		t.Fatalf("Lost migration evidence or labels: %v, %v", first.WorksOn, first.Labels)
	}
	want := []wire.UnresolvedSessionRef{{Label: "P#12", Reason: "conflictingLinks"}, {Label: "OPS-42", Reason: "trackerUnknown"}}
	if !slices.Equal(first.UnresolvedRefs, want) {
		t.Fatalf("Unresolved refs: %v", first.UnresolvedRefs)
	}
	key := first.WorksOn[0].Ref.Key
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Remove: []wire.SessionRefKey{key}}, wire.SessionLabelOwnerAgent); err == nil {
		t.Fatal("An agent removed a person's migrated ref")
	}
	got, err := d.setLabels(wire.SetLabelsRequest{AgentID: a.ID, Remove: []string{"#12"}})
	if err != nil || len(got.WorksOn) != 0 || refRevision(&got) != 2 {
		t.Fatalf("Legacy removal did not remove the exact ref: %v, %v", got.WorksOn, err)
	}
	if got = d.listAgents(scope)[0]; len(got.WorksOn) != 0 || hasSessionLabel(&got, "#12") {
		t.Fatal("A later read restored a removed ref")
	}
	if edges := d.lineage().ActiveFrom(node, lineage.RelWorksOn); len(edges) != 2 {
		t.Fatalf("Did not keep both ambiguous links: %v", edges)
	}
}

func TestSessionRefsMixedEditsAndRetry(t *testing.T) {
	t.Parallel()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) {
		a.LegacyRefScope = &wire.SessionRefScope{Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: "owner/repo"}
	})
	key := wire.SessionRefKey{Provider: "GitHub", Instance: "GitHub.COM", ScopeKind: "repository", ScopeID: "owner/repo", ItemKind: "issue", ItemID: "2"}
	group := key
	group.Provider, group.Instance, group.ScopeKind = "gitlab", "git.example.org", "group"
	another := group
	another.Instance = "git.other.example"
	pr := key
	pr.ItemKind = "pullRequest"
	add := []wire.SessionRefInput{{Key: key}, {Key: group}, {Key: another}, {Key: pr}}
	r := wire.SetRefsRequest{AgentID: a.ID, Add: add}
	var got wire.Agent
	mustUnmarshal(t, c.call(t, 1, "agents/setRefs", r), &got)
	if len(got.WorksOn) != 4 || len(got.Labels) != 2 {
		t.Fatalf("Wrong refs or compatibility labels: %v, %v", got.WorksOn, got.Labels)
	}
	rev := *got.RefsRevision
	recordRev := *d.Store.Agent(a.ID).Revision
	mustUnmarshal(t, c.call(t, 2, "agents/setRefs", r), &got)
	if refRevision(&got) != rev || *d.Store.Agent(a.ID).Revision != recordRev {
		t.Fatal("Retry wrote the same refs again")
	}
	if _, err := d.setRefLabels(a.ID, nil, []string{"#2"}, wire.SessionLabelOwnerAgent); err == nil {
		t.Fatal("An agent removed a person's ref through setLabels")
	}
	if _, err := d.setLabels(wire.SetLabelsRequest{AgentID: a.ID, Remove: []string{"#2"}}); err != nil {
		t.Fatal(err)
	}
	r.ExpectedRevision = &rev
	if e := c.callError(t, 3, "agents/setRefs", r); e.Code != wire.FailureChangedElsewhere {
		t.Fatalf("Stale edit: %v", e)
	}
	r = wire.SetRefsRequest{AgentID: a.ID, Remove: []wire.SessionRefKey{key}}
	if _, err := d.setRefs(r, wire.SessionLabelOwnerPerson); err != nil {
		t.Fatal(err)
	}
	if got = *d.Store.Agent(a.ID); len(got.WorksOn) != 3 || hasSessionLabel(&got, "#2") {
		t.Fatalf("Legacy removal changed unrelated refs: %v, %v", got.WorksOn, got.Labels)
	}
	if edges := d.lineage().ActiveFrom(d.sessionNode(a.ID), lineage.RelWorksOn); len(edges) != 3 {
		t.Fatalf("Lineage did not keep the three other identities: %v", edges)
	}
}

func TestSessionRefsReconcileAfterRecordSave(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	node := d.sessionNode(a.ID)
	repo := forgeRepo{"github", "owner/original"}
	old := repo.issue(12)
	d.link(node, old, lineage.RelWorksOn, lineage.SourceStart)
	scope := wire.SessionRefScope{Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: repo.path}
	removed, _ := scopedLabelRef(scope, "#12")
	added, _ := scopedLabelRef(scope, "#15")
	rev := int64(2)
	a.RefsRevision = &rev
	a.WorksOn = []wire.SessionWorkRef{{Ref: added, Owner: wire.SessionLabelOwnerPerson, AddedAt: now()}}
	a.RemovedWorkRefs = []wire.SessionWorkRef{{Ref: removed, Owner: wire.SessionLabelOwnerPerson, AddedAt: now()}}
	if err := d.Store.Save(a); err != nil {
		t.Fatal(err)
	}

	// The record was saved, but its projection still shows the removed label's edge.
	d.recoverSessionRefLinks()
	d.recoverSessionRefLinks()
	edges := d.lineage().ActiveFrom(node, lineage.RelWorksOn)
	if len(edges) != 1 || edges[0].To != repo.issue(15) {
		t.Fatalf("Recovery did not project the durable refs: %v", edges)
	}
}

func TestSessionRefsStartOnAnotherRepo(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := t.TempDir()
	d.origins = map[string]string{folder: "https://github.com/owner/local.git"}
	remote := forgeRepo{"github", "owner/remote"}
	epic := wire.ForgeItem{Node: remote.issue(12), Title: "Epic"}
	r := autopilotLeadRequest(folder, epic, "")
	r.RuntimeID = "codex"
	id, err := d.startFor(r, startedBy{owner: wire.SessionLabelOwnerAgent})
	if err != nil {
		t.Fatal(err)
	}
	a := d.Store.Agent(id)
	if len(a.WorksOn) != 1 || workRefKey(&a.WorksOn[0]).ScopeID != remote.path || hasSessionLabel(a, "#12") {
		t.Fatalf("The start assigned work in the wrong repository: %+v, %+v", a.WorksOn, a.Labels)
	}
	if lead := d.leadOf(epic); lead == nil || lead.Session != id {
		t.Fatalf("The typed assignment did not identify the lead: %+v", lead)
	}
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: id, Remove: []wire.SessionRefKey{workRefKey(&a.WorksOn[0])}},
		wire.SessionLabelOwnerAgent); err != nil {
		t.Fatal(err)
	}
	if lead := d.autopilotLastLead(&epic); lead != nil {
		t.Fatalf("An ended assignment still identified a lead: %s", lead.ID)
	}
}

// A release ref puts the session on its release node, where its cost goes (#9856, #4524).
func TestSessionRefsReleaseGoesOnItsNode(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	repo := forgeRepo{"github", "owner/repo"}
	key := wire.SessionRefKey{Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: "Owner/Repo", ItemKind: "release", ItemID: "v1.24.0"}
	got, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Add: []wire.SessionRefInput{{Key: key}}}, wire.SessionLabelOwnerAgent)
	if err != nil || len(got.WorksOn) != 1 || len(got.Labels) != 0 {
		t.Fatalf("Release ref: %v, %v, %v", got.WorksOn, got.Labels, err)
	}
	edges := d.lineage().ActiveFrom(d.sessionNode(a.ID), lineage.RelWorksOn)
	if len(edges) != 1 || edges[0].To != repo.release("v1.24.0") {
		t.Fatalf("The release ref is not on its release node: %v", edges)
	}
	// Step 6 of the release skill picks another version: the old node's link ends.
	next := key
	next.ItemID = "v1.25.0"
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Add: []wire.SessionRefInput{{Key: next}},
		Remove: []wire.SessionRefKey{key}}, wire.SessionLabelOwnerAgent); err != nil {
		t.Fatal(err)
	}
	edges = d.lineage().ActiveFrom(d.sessionNode(a.ID), lineage.RelWorksOn)
	if len(edges) != 1 || edges[0].To != repo.release("v1.25.0") {
		t.Fatalf("The changed release ref is not on the new node: %v", edges)
	}
	for _, bad := range []wire.SessionRefKey{
		{Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: "owner/repo", ItemKind: "release", ItemID: "1.24.0"},
		{Provider: "github", Instance: "github.com", ScopeKind: "repository", ScopeID: "owner/repo", ItemKind: "release", ItemID: "v1.24.0-rc.1"},
		{Provider: "gitlab", Instance: "gitlab.com", ScopeKind: "group", ScopeID: "team", ItemKind: "release", ItemID: "v1.24.0"},
	} {
		if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Add: []wire.SessionRefInput{{Key: bad}}}, wire.SessionLabelOwnerAgent); err == nil {
			t.Fatalf("Took a bad release ref: %+v", bad)
		}
	}
}
