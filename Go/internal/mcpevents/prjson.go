package mcpevents

// PRJSON is a pull request's JSON in an event's data, the same on every forge: its number,
// title, branch and URL, and the work items it closes when it names any.
func PRJSON(number int, title, branch, url string, fixes []string) map[string]any {
	j := map[string]any{"number": number, "title": title, "branch": branch, "url": url}
	if len(fixes) > 0 {
		j["fixes"] = fixes
	}
	return j
}
