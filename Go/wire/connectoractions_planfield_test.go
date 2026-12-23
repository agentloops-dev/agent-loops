package wire

import (
	"encoding/json"
	"testing"
)

func TestProjectForgePriorityAndHoldAreGrantedWritesOnIssues(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{CallForgePriority.Name, CallForgeHold.Name, CallForgeAddChild.Name, CallForgeBlockedBy.Name} {
		issue, _ := json.Marshal(ForgeHoldRequest{Node: LineageNode{Kind: "issue", Ref: "gitlab:issue:group/repo#4"}})
		use, ok := ProjectForgeActionScope("gitlab", operation, issue)
		if !ok || !use.Operation.Writes || use.Item == nil || *use.Item != "issue:4" {
			t.Fatalf("%s on a GitLab issue: %+v, %v", operation, use, ok)
		}
		pull, _ := json.Marshal(ForgeHoldRequest{Node: LineageNode{Kind: "pr", Ref: "gitlab:mr:group/repo#4"}})
		if _, ok := ProjectForgeActionScope("gitlab", operation, pull); ok {
			t.Fatalf("%s on a merge request has a grant scope", operation)
		}
		for _, provider := range []string{"github", "azuredevops", "linear", "jira"} {
			if _, ok := ProjectForgeActionScope(provider, operation, issue); ok {
				t.Fatalf("%s has a grant scope for %s", operation, provider)
			}
		}
	}
	names := map[string]bool{}
	for _, operation := range []string{CallForgePriority.Name, CallForgeHold.Name, CallForgeAddChild.Name, CallForgeBlockedBy.Name} {
		name := GitHubActionToolName(operation)
		if name == "" || names[name] {
			t.Fatalf("%s shares or lacks a tool name: %q", operation, name)
		}
		names[name] = true
	}
}

func TestProjectForgePlanIsAGrantedReadOnIssues(t *testing.T) {
	t.Parallel()
	issue, _ := json.Marshal(ForgePlanRequest{Node: LineageNode{Kind: "issue", Ref: "forgejo:issue:owner/repo#4"}})
	use, ok := ProjectForgeActionScope("forgejo", CallForgePlan.Name, issue)
	if !ok || use.Operation.Writes || use.Item == nil || *use.Item != "issue:4" || GitHubActionToolName(CallForgePlan.Name) != "read_plan" {
		t.Fatalf("plan on a Forgejo issue: %+v, %v", use, ok)
	}
	for _, provider := range []string{"github", "bitbucket", "linear"} {
		if _, ok := ProjectForgeActionScope(provider, CallForgePlan.Name, issue); ok {
			t.Fatalf("plan has a grant scope for %s", provider)
		}
	}
}
