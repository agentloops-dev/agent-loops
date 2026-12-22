package agentsd

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The labels a build before #9848 kept on a session whose refs were never made from them are
// made into refs once, at the next start, with the session's old links as evidence, and then
// deleted from the record (#9848, Alex, 2026-12-18).
func TestStoredLabelsBecomeRefsOnceAtStart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	d, _ := start(t, root)
	folder := t.TempDir()
	a := seeded(t, d, folder, nil)
	node := d.sessionNode(a.ID)
	old := forgeRepo{"github", "owner/original"}
	other := forgeRepo{"github", "owner/other"}
	d.link(node, old.issue(12), lineage.RelWorksOn, lineage.SourceStart)
	d.link(node, old.pr(12), lineage.RelWorksOn, lineage.SourceStart)
	d.link(node, other.pr(12), lineage.RelWorksOn, lineage.SourcePerson)
	d.Shutdown()

	record := d.Store.Loc.Record(string(a.ID))
	b, err := os.ReadFile(record)
	must(t, err)
	var m map[string]json.RawMessage
	must(t, json.Unmarshal(b, &m))
	m["labels"] = json.RawMessage(`[{"value":"#12","owner":"person","addedAt":"2026-12-01T00:00:00Z"},` +
		`{"value":"P#12","owner":"person","addedAt":"2026-12-01T00:00:00Z"},{"value":"OPS-42","owner":"agent","addedAt":"2026-12-01T00:00:00Z"},` +
		`{"value":"perf","owner":"agent","addedAt":"2026-12-01T00:00:00Z"}]`)
	delete(m, "refsRevision")
	b, err = json.Marshal(m)
	must(t, err)
	must(t, os.WriteFile(record, b, 0o600))

	d, _ = start(t, root)
	defer d.Shutdown()
	got := d.Store.Agent(a.ID)
	if refRevision(got) != 1 || len(got.WorksOn) != 1 || got.WorksOn[0].Ref.Key.ScopeID != old.path ||
		got.WorksOn[0].Owner != wire.SessionLabelOwnerPerson || deref(got.WorksOn[0].LegacyLabel) != "#12" {
		t.Fatalf("refs from the labels: %+v", got.WorksOn)
	}
	want := []wire.UnresolvedSessionRef{{Label: "P#12", Reason: "conflictingLinks"}, {Label: "OPS-42", Reason: "trackerUnknown"}}
	if !slices.Equal(got.UnresolvedRefs, want) {
		t.Fatalf("Unresolved refs: %v", got.UnresolvedRefs)
	}
	if b, _ := os.ReadFile(record); bytes.Contains(b, []byte(`"labels"`)) {
		t.Fatalf("the labels stayed on disk: %s", b)
	}
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Remove: []wire.SessionRefKey{got.WorksOn[0].Ref.Key}}, wire.SessionLabelOwnerAgent); err == nil {
		t.Fatal("An agent removed a person's migrated ref")
	}
}

func TestSessionRefsMixedEditsAndRetry(t *testing.T) {
	t.Parallel()
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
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
	if len(got.WorksOn) != 4 {
		t.Fatalf("Wrong refs: %v", got.WorksOn)
	}
	rev := *got.RefsRevision
	recordRev := *d.Store.Agent(a.ID).Revision
	mustUnmarshal(t, c.call(t, 2, "agents/setRefs", r), &got)
	if refRevision(&got) != rev || *d.Store.Agent(a.ID).Revision != recordRev {
		t.Fatal("Retry wrote the same refs again")
	}
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Remove: []wire.SessionRefKey{pr}}, wire.SessionLabelOwnerAgent); err == nil {
		t.Fatal("An agent removed a person's ref")
	}
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: a.ID, Remove: []wire.SessionRefKey{pr}}, wire.SessionLabelOwnerPerson); err != nil {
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
	if got = *d.Store.Agent(a.ID); len(got.WorksOn) != 2 {
		t.Fatalf("A removal changed unrelated refs: %v", got.WorksOn)
	}
	if edges := d.lineage().ActiveFrom(d.sessionNode(a.ID), lineage.RelWorksOn); len(edges) != 2 {
		t.Fatalf("Lineage did not keep the two other identities: %v", edges)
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
	s := wire.ForgeStart{Prompt: "#12: Epic\n\nLead this epic.", WorksOn: forgeWorkRefs(&epic)}
	r := leadRequest(autoRuntimeID, folder, &s)
	r.RuntimeID = "codex"
	target, ok := leadStartTarget(&r)
	if !ok {
		t.Fatal("Autopilot start has no issue target")
	}
	id, err := d.startFor(r, startedBy{owner: wire.SessionLabelOwnerAgent, leadTarget: &target})
	if err != nil {
		t.Fatal(err)
	}
	a := d.Store.Agent(id)
	if len(a.WorksOn) != 1 || workRefKey(&a.WorksOn[0]).ScopeID != remote.path {
		t.Fatalf("The start assigned work in the wrong repository: %+v", a.WorksOn)
	}
	if lead := d.leadOf(epic); lead == nil || lead.Session != id {
		t.Fatalf("The typed assignment did not identify the lead: %+v", lead)
	}
	if _, err := d.setRefs(wire.SetRefsRequest{AgentID: id, Remove: []wire.SessionRefKey{workRefKey(&a.WorksOn[0])}},
		wire.SessionLabelOwnerAgent); err != nil {
		t.Fatal(err)
	}
	if lead := d.leadOf(epic); lead != nil {
		t.Fatalf("An ended assignment still identified a lead: %s", lead.Session)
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
	if err != nil || len(got.WorksOn) != 1 {
		t.Fatalf("Release ref: %v, %v", got.WorksOn, err)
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
