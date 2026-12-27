package agentsd

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func healthEvent(name, folder string) wire.Event {
	e := wire.Event{Name: name, Details: map[string]string{"payload": `{"org":"scratch","project":"agents","firstSeen":"2026-11-05T09:00:00Z",` +
		`"issue":{"id":"42","shortId":"AGENTS-1","title":"TypeError","level":"error","url":"https://scratch.sentry.io/issues/42/"}}`}}
	if folder != "" {
		e.Scope = folderScope(folder)
	}
	return e
}

func realTempDir(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// #3586: health back into work. The session that a health.* event's run started is started
// by the health signal, and the bug it labels itself with reports it.
func TestLineageABugReportsTheHealthThatStartedIt(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	folder := realTempDir(t)
	setRepos(d, map[string]forgeRepo{folder: {"github", "alexec/agents"}})
	repo := d.repos[folder]
	bug := repo.issue(77)
	e := healthEvent("health.issue_new", folder)
	a := seeded(t, d, folder, nil)
	other := seeded(t, d, folder, nil)
	d.lineageHealthStarted(e, a.ID)
	d.lineageHealthStarted(wire.Event{Name: "checks.failed", Details: e.Details}, other.ID)
	for _, s := range []*wire.Agent{&a, &other} {
		worksOn(t, d, s, lineage.SourceAgent, "#77")
	}
	health := wire.LineageNode{Kind: "health", Ref: "sentry:issue:scratch#42"}
	s := sessionNode(a.ID)
	wantLinks(t, active(d, bug),
		bug.Ref+" reports "+health.Ref+" (agent)",
		s.Ref+" works-on "+bug.Ref+" (agent)",
		sessionNode(other.ID).Ref+" works-on "+bug.Ref+" (agent)")
	wantLinks(t, active(d, health),
		health.Ref+" started "+s.Ref+" (helper)",
		bug.Ref+" reports "+health.Ref+" (agent)")
}

func incidentEvent(name, folder, startedAt string) wire.Event {
	e := wire.Event{Name: name, Details: map[string]string{"payload": fmt.Sprintf(
		`{"team":"Scratch","startedAt":%q,"incident":{"id":"77","name":"web","cause":"Status 503","url":"https://app.example.com","monitor":"7"}}`,
		startedAt)}}
	if folder != "" {
		e.Scope = folderScope(folder)
	}
	return e
}

// #3655: a Better Stack incident is a health node, so a workflow run it started links health
// started its session, as a Sentry issue's does.
func TestLineageIncidentIsAHealthNode(t *testing.T) {
	t.Parallel()

	e := incidentEvent("health.incident_started", "", "2026-11-04T10:00:00Z")
	if n, ok := healthNode(&e); !ok || n != (wire.LineageNode{Kind: "health", Ref: "betterstack:incident:#77"}) {
		t.Fatalf("%v %v", n, ok)
	}
}
