package agentsd

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session search for #<n> (#3899): the sessions on issue n and on the PRs that fix it, from
// the links lineage already has. It goes along those links only, one way, so a session's other
// issues do not come in, as a walk's would. Sub-issues are not searched: the search that
// grouped an epic's sessions under its sub-issues is gone (#10156).

// issueToken is a search's #<n> or issue:#<n> (issue:<n> too), as a word of its own.
var issueToken = regexp.MustCompile(`(?i)(?:^|\s)(?:issue:)?#([0-9]{1,9})(?:\s|$)|(?:^|\s)issue:([0-9]{1,9})(?:\s|$)`)

// issueNumberIn is the issue a search names, or 0.
func issueNumberIn(query string) int {
	m := issueToken.FindStringSubmatch(query)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return n
}

func (d *Daemon) registerLineageSessions() {
	On(d, wire.CallLineageSessions, func(_ context.Context, _ *Client, r wire.LineageSessionsRequest) (wire.LineageSessions, error) {
		if r.Number <= 0 {
			return wire.LineageSessions{}, Invalid("lineage/sessions: an issue number is 1 or more")
		}
		project, err := askedProject(r.Project)
		if err != nil {
			return wire.LineageSessions{}, err
		}
		return d.sessionsOnIssueIn(int(r.Number), project), nil
	})
}

// issueNodes is #n in the forge repo of each of this machine's folders, each once: of the
// folders in project only, when it is not "" (#8959).
func (d *Daemon) issueNodes(n int, project string) []wire.LineageNode {
	seen := map[forgeRepo]bool{}
	var out []wire.LineageNode
	for _, p := range d.Store.Folders() {
		folder := store.FolderPath(p.Folder)
		r := d.folderRepo(folder)
		if r.forge == "" || seen[r] || project != "" && projectOfFolder(folder) != project {
			continue
		}
		seen[r] = true
		out = append(out, r.issue(n))
	}
	return out
}

// sessionsOnIssue is lineage/sessions. Ended links count: a session that worked on an issue
// stays one of its sessions, as the cost rollup counts it.
func (d *Daemon) sessionsOnIssue(n int) wire.LineageSessions { return d.sessionsOnIssueIn(n, "") }

// sessionsOnIssueIn is sessionsOnIssue of the repositories of project's folders only, when
// project is not "": lineage/sessions names an issue by its number alone (#8959).
func (d *Daemon) sessionsOnIssueIn(n int, project string) wire.LineageSessions {
	out := wire.LineageSessions{Matches: []wire.LineageSessionMatch{}}
	limited := false
	seen := map[string]bool{}
	add := func(session wire.LineageNode, on wire.LineageNode) {
		id, ok := lineage.SessionID(session.Ref)
		if !ok || seen[id] {
			return
		}
		if len(out.Matches) >= lineage.MostAnswer {
			limited = true
			return
		}
		seen[id] = true
		out.Matches = append(out.Matches, wire.LineageSessionMatch{AgentID: wire.UUID(id), On: on})
	}
	graph := d.lineage()
	for _, root := range d.issueNodes(n, project) {
		sessionsWorkingOnIssue(graph, root, add)
	}
	if limited {
		out.Limited = &limited
	}
	return out
}

// sessionsWorkingOnIssue calls add for each session that works on issue, or on a PR that
// fixes or closes it.
func sessionsWorkingOnIssue(graph lineage.Store, issue wire.LineageNode, add func(session, on wire.LineageNode)) {
	var prs []wire.LineageNode
	for _, l := range graph.Links(issue).Links {
		switch {
		case l.To != issue:
		case l.From.Kind == lineage.KindSession && worksOnIt(l.Rel):
			add(l.From, issue)
		case l.From.Kind == lineage.KindPR && (l.Rel == lineage.RelFixes || l.Rel == lineage.RelCloses):
			prs = append(prs, l.From)
		}
	}
	for _, pr := range prs {
		for _, l := range graph.Links(pr).Links {
			if l.To == pr && l.From.Kind == lineage.KindSession && worksOnIt(l.Rel) {
				add(l.From, issue)
			}
		}
	}
}

// worksOnIt says a session's link to an issue or a PR is work on it.
func worksOnIt(rel string) bool {
	return rel == lineage.RelWorksOn || rel == lineage.RelOpens || rel == lineage.RelReviews
}

// issueSearch is a search that names an issue (#3899): the sessions on it, as lineage/sessions
// finds them, and those with its #<n> label or #<n> in their title. agents/list sends them all,
// archived ones too, and leaves the rest of the words to the client, as it does for label:.
type issueSearch struct {
	label string
	on    map[wire.UUID]bool
}

// issueSearchOf is the issue search a query asks for, or nil when it names no issue.
func (d *Daemon) issueSearchOf(query string) *issueSearch {
	n := issueNumberIn(query)
	if n == 0 {
		return nil
	}
	s := &issueSearch{label: "#" + strconv.Itoa(n), on: map[wire.UUID]bool{}}
	for _, m := range d.sessionsOnIssue(n).Matches {
		s.on[m.AgentID] = true
	}
	return s
}

func (s *issueSearch) matches(a *wire.Agent) bool {
	return s.on[a.ID] || a.Title != nil && namesIssue(*a.Title, s.label) ||
		slices.ContainsFunc(a.WorksOn, func(w wire.SessionWorkRef) bool {
			return w.Ref.Key.ItemKind == "issue" && "#"+w.Ref.Key.ItemID == s.label
		})
}

// namesIssue says text holds #<n> as a number of its own: #38 is not in "#3899".
func namesIssue(text, label string) bool {
	for i := strings.Index(text, label); i >= 0; {
		end := i + len(label)
		if end == len(text) || text[end] < '0' || text[end] > '9' {
			return true
		}
		next := strings.Index(text[end:], label)
		if next < 0 {
			break
		}
		i = end + next
	}
	return false
}
