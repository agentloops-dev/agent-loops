package agentsd

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A session search for #<n> (#3899): the sessions on issue n, on its sub-issues (the issues
// part-of it, #3582) and on the PRs that fix them, from the links lineage already has. It goes
// along those links only, one way, so a session's other issues do not come in, as a walk's would.
//
// It also says the issues, for a search for an epic to group its sessions under (#3900): the
// issue first, then its sub-issues in the forge's order (lineageparent.go keeps it; by number
// for any it has not said), each with its title from the resolve cache. A session on two of them
// is on the first.

// mostSubIssues bounds the sub-issues one search reads, as Lineage's epic plan does.
const mostSubIssues = 100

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
		children, more := subIssueNodes(graph, root)
		if more {
			limited = true
		}
		issues := append([]wire.LineageNode{root}, inEpicOrder(children, d.subIssueOrder(root))...)
		for _, issue := range issues {
			out.Issues = append(out.Issues, d.sessionIssue(issue))
			sessionsWorkingOnIssue(graph, issue, add)
		}
	}
	if limited {
		out.Limited = &limited
	}
	return out
}

// subIssueNodes gives the sub-issues of root, at most mostSubIssues of them, and says when
// it left some out.
func subIssueNodes(graph lineage.Store, root wire.LineageNode) (children []wire.LineageNode, limited bool) {
	for _, l := range graph.Links(root).Links {
		if l.To == root && l.Rel == lineage.RelPartOf && l.From.Kind == lineage.KindIssue && !slices.Contains(children, l.From) {
			if len(children) >= mostSubIssues {
				return children, true
			}
			children = append(children, l.From)
		}
	}
	return children, false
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

// inEpicOrder is children in the forge's order of the epic's sub-issues, then those it did not
// say, by number.
func inEpicOrder(children, order []wire.LineageNode) []wire.LineageNode {
	at := func(n wire.LineageNode) int {
		if i := slices.Index(order, n); i >= 0 {
			return i
		}
		return len(order)
	}
	number := func(n wire.LineageNode) int {
		_, i, _ := askedNode(n)
		return i
	}
	out := slices.Clone(children)
	slices.SortStableFunc(out, func(a, b wire.LineageNode) int {
		if c := cmp.Compare(at(a), at(b)); c != 0 {
			return c
		}
		return cmp.Compare(number(a), number(b))
	})
	return out
}

// sessionIssue is an issue's heading: its title as the resolve cache holds it, sent to be
// resolved when it holds none, so the next search has it.
func (d *Daemon) sessionIssue(n wire.LineageNode) wire.LineageSessionIssue {
	out := wire.LineageSessionIssue{Node: n}
	d.resolveMu.Lock()
	e, ok := d.resolveCache[n]
	d.resolveMu.Unlock()
	if ok && e.ok && e.resolved.Title != "" {
		title := e.resolved.Title
		out.Title = &title
	}
	d.resolveSoon(n)
	return out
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
