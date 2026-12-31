package controlplane

import (
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/kms"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10632: the level of a GitHub read for a caller on any machine of the project comes from the
// project's own route and grants, so projects/leaderRead can relay it; it names the repository and
// the route's revision, and nothing else the project did not grant.
func TestAProjectGitHubReadLevelComesFromTheProjectsRouteAndGrants(t *testing.T) {
	t.Parallel()

	keeper, err := kms.LocalKeeper(filepath.Join(t.TempDir(), "keeper"))
	if err != nil {
		t.Fatal(err)
	}
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) { cfg.SecretKeeper = keeper })
	p.s.cfg.ProjectEvents = true
	host := p.host("GITHUB-READ").member.Host
	busSay[wire.MachineProjects](t, p, host, "projects/joined", wire.ProjectsJoined{Folders: []wire.JoinedFolder{
		{Project: "project", Name: "Project", Folder: "file:///project", Origin: new("https://github.com/example/repo")},
	}})
	admin := p.s.ownerOf(host)
	hook := records.NewUUID()
	registered, err := p.s.registerGitHubPlatform(t.Context(), host, &wire.GitHubPlatformRegister{
		Hook: hook, App: 3, Owner: 4, Installation: 5, Repositories: []int64{6},
		Repository: 6, RepositoryName: "example/repo", ProjectId: "project", WebhookSecret: "test-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	project, err := p.s.readEventProject(t.Context(), "project")
	if err != nil {
		t.Fatal(err)
	}
	options, err := p.s.projectActionGrantOptions(t.Context(), project)
	if err != nil || len(options.Destinations) != 1 {
		t.Fatalf("grant options: %+v, %v", options, err)
	}
	session := records.NewUUID()
	issues := wire.ConnectorActionOperation{Name: wire.CallForgeIssues.Name}
	grant := wire.ConnectorActionGrant{ID: records.NewUUID(), Connector: "github", Connection: gitHubPlatformConnection(hook),
		Revision: options.Destinations[0].Revision, Level: wire.ConnectorToolLevelAllow, Target: options.Destinations[0].Target, Operation: issues,
		Caller: wire.ConnectorActionCaller{Kind: "session", ID: session, Person: admin,
			Scope: wire.ProjectDeliveryScope{ProjectId: "project", OrganisationId: wire.VerifiedEventTopicId(registered.TopicId).Organisation()}}}
	if _, err := p.s.setProjectActionGrant(t.Context(), admin, &wire.ConnectorActionGrantSet{Project: "project", ID: grant.ID, Grant: &grant}); err != nil {
		t.Fatal(err)
	}
	level := func(mutate func(*wire.ConnectorActionCheck)) wire.ConnectorToolLevel {
		t.Helper()
		check := wire.ConnectorActionCheck{Project: "project", Connector: "github", Revision: grant.Revision, Containers: []string{"example/repo"},
			Action: wire.ConnectorActionUse{Kind: "session", ID: session, Operation: issues}}
		if mutate != nil {
			mutate(&check)
		}
		got, err := p.s.checkProjectConnectorAction(t.Context(), host, &check)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := level(nil); got != wire.ConnectorToolLevelAllow {
		t.Fatalf("the granted read is %q", got)
	}
	for name, mutate := range map[string]func(*wire.ConnectorActionCheck){
		"another repository": func(c *wire.ConnectorActionCheck) { c.Containers = []string{"example/other"} },
		"no repository":      func(c *wire.ConnectorActionCheck) { c.Containers = nil },
		"another revision":   func(c *wire.ConnectorActionCheck) { c.Revision++ },
		"another operation": func(c *wire.ConnectorActionCheck) {
			c.Action.Operation = wire.ConnectorActionOperation{Name: wire.CallForgePulls.Name}
		},
		"another session": func(c *wire.ConnectorActionCheck) { c.Action.ID = records.NewUUID() },
		"a write": func(c *wire.ConnectorActionCheck) {
			c.Action.Operation = wire.ConnectorActionOperation{Name: wire.CallForgeComment.Name, Writes: true}
		},
	} {
		if got := level(mutate); got != wire.ConnectorToolLevelOff {
			t.Errorf("%s: %q", name, got)
		}
	}
}
