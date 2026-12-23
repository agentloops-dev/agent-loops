package projectforgeevents

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestScopedForgeReferencesMatchTheRepositoryAndEvent(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ provider, repository, event, kind string }{
		{"gitlab", "org/group/repo", "checks.failed", "pipeline"},
		{"gitlab", "org/group/repo", "deploy.waiting", "pipeline"},
		{"gitlab", "org/group/repo", "pr.opened", "mr"},
		{"forgejo", "owner/repo", "checks.failed", "pr"},
		{"forgejo", "owner/repo", "run.completed", "run"},
		{"bitbucket", "workspace/repo", "checks.passed", "pr"},
		{"bitbucket", "workspace/repo", "issue.opened", "issue"},
		{"azuredevops", "org/Web App/repo", "deploy.waiting", "run"},
		{"azuredevops", "org/project/repo", "review.comment", "pr"},
		{"azureboards", "org/Web App", "issue.opened", "issue"},
		{"linear", "workspace/ENG", "issue.opened", "issue"},
		{"jira", "ENG", "issue.opened", "issue"},
	} {
		t.Run(test.provider+"/"+test.event, func(t *testing.T) {
			provider, ok := ForConnection("project-" + test.provider + ":project:2")
			if !ok || !provider.ValidScope(test.repository) || !slices.Contains(provider.EventNames(), test.event) {
				t.Fatal("the project connector does not offer its event")
			}
			ref := wire.Ref{Provider: test.provider, Type: test.kind, Topic: test.repository, ID: "1"}
			raw, err := json.Marshal(ref.String())
			if err != nil {
				t.Fatal(err)
			}
			occurrence := &wire.MCPOccurrence{Name: test.event, Data: map[string]wire.JSONValue{"ref": raw}}
			if !provider.OccurrenceInScope(test.repository, test.event, occurrence) ||
				provider.OccurrenceInScope(test.repository+"-other", test.event, occurrence) ||
				provider.OccurrenceInScope(test.repository, "issue.closed", occurrence) {
				t.Fatalf("wrong reference scope: %s", raw)
			}
		})
	}
}
