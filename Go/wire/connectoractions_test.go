package wire

import (
	"encoding/json"
	"testing"
)

func TestProjectForgeActionRejectsAnItemOutsideItsNamedScope(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		provider, kind, ref string
		want                bool
	}{
		{"linear", "issue", "linear:issue:eng#ENG-12", true},
		{"linear", "issue", "linear:issue:eng#SALES-12", false},
		{"jira", "issue", "jira:issue:eng#ENG-12", true},
		{"jira", "issue", "jira:issue:eng#ELSE-12", false},
		{"gitlab", "pr", "gitlab:mr:group/repo#12", true},
		{"gitlab", "issue", "gitlab:mr:group/repo#12", false},
		{"azuredevops", "pr", "azuredevops:pr:org/project/repo#12", true},
		{"azuredevops", "issue", "azuredevops:issue:org/project/repo#12", false},
		{"azureboards", "pr", "azureboards:pr:org/project#12", false},
	} {
		t.Run(test.ref+"/"+test.kind, func(t *testing.T) {
			raw, err := json.Marshal(ForgeCommentRequest{Node: LineageNode{Kind: test.kind, Ref: test.ref}, Body: "A note"})
			if err != nil {
				t.Fatal(err)
			}
			_, allowed := ProjectForgeActionScope(test.provider, CallForgeComment.Name, raw)
			if allowed != test.want {
				t.Fatalf("action scope accepted = %t, want %t", allowed, test.want)
			}
		})
	}
}

func TestProjectForgeLabelActionsBindTheItemAndMode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider, kind, ref, operation, item string
		writes                               bool
	}{
		{"gitlab", "pr", "gitlab:mr:group/repo#12", CallForgeLabels.Name, "mr:12", false},
		{"forgejo", "issue", "forgejo:issue:group/repo#12", CallForgeLabel.Name, "issue:12", true},
		{"bitbucket", "pr", "bitbucket:pr:group/repo#12", CallForgeLabel.Name, "", true},
		{"github", "issue", "github:issue:group/repo#12", CallForgeLabels.Name, "", false},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			request, err := json.Marshal(ForgeLabelRequest{Node: LineageNode{Kind: tc.kind, Ref: tc.ref}, Add: []string{"reviewed"}})
			if err != nil {
				t.Fatal(err)
			}
			action, ok := ProjectForgeActionScope(tc.provider, tc.operation, request)
			if ok != (tc.item != "") || action.Operation.Writes != tc.writes ||
				tc.item != "" && (action.Item == nil || *action.Item != tc.item) {
				t.Fatalf("unexpected label operation scope: %+v, %t", action, ok)
			}
		})
	}
}

func TestProjectForgeReviewActionsBindThePullRequest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider, operation, kind, ref, item string
	}{
		{"gitlab", CallForgeApprove.Name, "pr", "gitlab:mr:group/repo#12", "mr:12"},
		{"gitlab", CallForgeRequestChanges.Name, "pr", "gitlab:mr:group/repo#12", ""},
		{"forgejo", CallForgeRequestChanges.Name, "pr", "forgejo:pr:group/repo#12", "pr:12"},
		{"forgejo", CallForgeApprove.Name, "issue", "forgejo:issue:group/repo#12", ""},
	} {
		t.Run(tc.provider+"/"+tc.operation+"/"+tc.kind, func(t *testing.T) {
			request, err := json.Marshal(ForgeApproveRequest{Node: LineageNode{Kind: tc.kind, Ref: tc.ref}, Sha: "abc123"})
			if err != nil {
				t.Fatal(err)
			}
			action, ok := ProjectForgeActionScope(tc.provider, tc.operation, request)
			if ok != (tc.item != "") || !action.Operation.Writes ||
				tc.item != "" && (action.Item == nil || *action.Item != tc.item) {
				t.Fatalf("unexpected review operation scope: %+v, %t", action, ok)
			}
		})
	}
}

func TestProjectForgePullDetailsUseSeparateReadOperations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		operation, provider, kind, ref, item string
	}{
		{CallForgeDiff.Name, "forgejo", "pr", "forgejo:pr:group/repo#12", "pr:12"},
		{CallForgeLog.Name, "forgejo", "pr", "forgejo:pr:group/repo#12", ""},
		{CallForgeLog.Name, "gitlab", "pr", "gitlab:mr:group/repo#12", "mr:12"},
		{CallForgeDiff.Name, "gitlab", "issue", "gitlab:issue:group/repo#12", ""},
	} {
		t.Run(tc.operation+"/"+tc.provider+"/"+tc.kind, func(t *testing.T) {
			request, err := json.Marshal(ForgeNodeRequest{Node: LineageNode{Kind: tc.kind, Ref: tc.ref}})
			if err != nil {
				t.Fatal(err)
			}
			action, ok := ProjectForgeActionScope(tc.provider, tc.operation, request)
			if ok != (tc.item != "") || action.Operation.Writes ||
				tc.item != "" && (action.Item == nil || *action.Item != tc.item) {
				t.Fatalf("unexpected pull request read scope: %+v, %t", action, ok)
			}
		})
	}
}
