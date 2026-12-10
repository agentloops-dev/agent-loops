package agentsd

import "testing"

// #2941: a page's address is its issue or pull request, as lineage refs name it.
func TestNodeOfURL(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"https://github.com/alexec/Agents/issues/7":                   "issue github:issue:alexec/agents#7",
		"https://github.com/alexec/Agents/pull/9/files":               "pr github:pr:alexec/agents#9",
		"https://gitlab.com/group/sub/project/-/issues/3":             "issue gitlab:issue:group/sub/project#3",
		"https://gitlab.example.com/group/project/-/merge_requests/4": "pr gitlab:mr:group/project#4",
		"https://linear.app/acme/issue/eng-4/fix-the-walk":            "issue linear:issue:eng#ENG-4",
		"https://acme.atlassian.net/browse/proj-12":                   "issue jira:issue:proj#PROJ-12",
		"https://jira.example.com/browse/OPS-3?focusedCommentId=1":    "issue jira:issue:ops#OPS-3",
		"https://github.com/browse/ENG-1":                             "",
		"https://acme.atlassian.net/browse/PROJ":                      "",
		"https://github.com/alexec/Agents/-/issues/7":                 "",
		"https://example.com/a/b/issues/7":                            "",
		"https://codeberg.org/kim/Notes/issues/3":                     "issue forgejo:issue:kim/notes#3",
		"https://codeberg.org/kim/notes/pulls/4":                      "pr forgejo:pr:kim/notes#4",
		"https://forgejo.example.com/kim/notes/-/issues/3":            "",
		"https://bitbucket.org/walkalex/App/issues/7/fix-the-walk":    "issue bitbucket:issue:walkalex/app#7",
		"https://bitbucket.org/walkalex/app/pull-requests/8":          "pr bitbucket:pr:walkalex/app#8",
		"javascript:alert(1)":                                         "",
		"":                                                            "",
	} {
		n, _, ok := nodeOfURL(raw)
		got := ""
		if ok {
			got = n.Kind + " " + n.Ref
		}
		if got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}
