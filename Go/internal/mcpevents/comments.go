package mcpevents

import "strings"

// AgentMarker starts a comment an agent posted as the person (#3860), where agents post as the
// person's own account: pr.commented leaves it out, so a comment it raises is a person's.
const AgentMarker = "<!-- agent -->"

// ByAgent says a comment's body starts with AgentMarker, after any leading space.
func ByAgent(body string) bool {
	return strings.HasPrefix(strings.TrimSpace(body), AgentMarker)
}

// PRCommentedData is pr.commented's data, the same on every forge: pr is the forge's PRJSON.
func PRCommentedData(pr map[string]any, at, author, url, body string) map[string]any {
	return map[string]any{"pr": pr, "commentedAt": at, "comment": map[string]any{"author": author, "url": url, "body": body}}
}

// PRReviewedData is pr.reviewed's data, the same on every forge: state is approved,
// changes_requested or commented, and commit the commit it reviewed.
func PRReviewedData(pr map[string]any, at, author, state, body, url, commit string) map[string]any {
	return map[string]any{"pr": pr, "reviewedAt": at,
		"review": map[string]any{"author": author, "state": state, "body": body, "url": url, "commit": commit}}
}
