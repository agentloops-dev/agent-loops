package agentsd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/jiramcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"golang.org/x/sync/singleflight"
)

// The forge reads (#3129): forge/issues and forge/pulls list the issues and pull requests of
// this machine's folders, and forge/issue and forge/pull read one with its body and comments,
// in one model for every forge (wire.ForgeItem), for the Work pages (#3100, #3119). Here, on
// the machine, because the forge tokens and the folders are here; the control plane never holds
// them. The client merges the machines' answers, one copy per ref.
//
// GitHub is read with the host's GitHub connection (#1335) through the github connector's own
// client (githubmcp.RealGitHub), not a copy of it: one search for every repo the folders are
// on, so a list costs one GitHub call however many folders there are. GitLab (#3209) is read
// with the host's GitLab connection, only on its own GitLab, through gitlabmcp.RealGitLab: a
// call per project, as GitLab has no list across chosen projects. Linear (#3209, #4357) is read
// with the Linear connection, issues only, of the teams the folders' .agents/folder.json name in
// "linearTeams": one query for every team; when no folder names one, of the whole workspace,
// as the Linear connector's view lists it (#3311) (linearForge). Jira (#3260, #4358) is read with
// the jira connector's sign-in (JIRA_URL, JIRA_EMAIL and JIRA_API_TOKEN in the secrets) through
// jiramcp.RealJira, issues only, of the projects the folders' .agents/folder.json name in
// "jiraProjects": one search for every project (jiraForge). Azure Boards (#3815, #4359) is read the same way, of the projects the
// folders name in "azureBoardsProjects" (azureBoardsForge). Forgejo (#3753, #4354) is read with the
// host's Forgejo connection, only on its own Forgejo, a call per repository (forgejoForge).
// Bitbucket Cloud (#3786, #4355) is read with the host's Bitbucket connection, a call per
// repository (bitbucketForge). Azure Repos (#3803, #4356) is read with the Azure DevOps token
// here, pull requests only, a call per repository (azureDevOpsForge).
//
// A list is one page of every forge, merged by updatedAt: each forge is asked for a page, the
// newest of them all are kept, and each forge's cursor goes on after the last of its own kept.
const (
	// forgeListMost bounds a page of a list; forgeListDefault is a page when not said.
	forgeListMost    = 100
	forgeListDefault = 50
	// forgeCacheFor is how long an answer is kept: a list is read again at most once a minute,
	// however many clients and refreshes ask.
	forgeCacheFor = time.Minute
	// forgeCached bounds the answers kept: the oldest go first.
	forgeCached = 200
	// linearTestVariable is a fixture Linear's GraphQL endpoint, for a walk.
	linearTestVariable = "AGENTS_TEST_LINEAR_URL"
)

// forgeGitHub is what the forge reads ask of GitHub; a test gives a fake.
type forgeGitHub interface {
	Search(ctx context.Context, repos []string, f githubmcp.SearchFilter, after string, first int) (githubmcp.SearchPage, error)
	ItemPage(ctx context.Context, repo string, number int, before string) (githubmcp.ItemDetail, error)
	Plan(ctx context.Context, repo string, number int) (githubmcp.Plan, error)
	// Blockers are the blockers of a standing epic's children (#4200).
	Blockers(ctx context.Context, repo string, numbers []int) (map[int][]githubmcp.Ref, error)
	// Bodies are the bodies of the items the requests sweep reads, in one query (#6645).
	Bodies(ctx context.Context, repo string, numbers []int) (map[int]string, error)
	// WaitingDeploys are the runs waiting for an environment's reviewers (#3587).
	WaitingDeploys(ctx context.Context, repo, workflow, branch string) ([]githubmcp.WaitingDeploy, error)
	// Tags and Compare say what a waiting deploy of a tag ships (#3587).
	Tags(ctx context.Context, repo string) ([]string, error)
	Compare(ctx context.Context, repo, base, head string) ([]githubmcp.Commit, error)
	// Releases are a repo's newest releases (#4426).
	Releases(ctx context.Context, repo string, limit int) ([]githubmcp.RepoRelease, error)
	// Timeline is the epics and releases work/timeline reads (#4172).
	Timeline(ctx context.Context, repo, since, from string, skip func(labels []string) bool,
		kept func(number int, updatedAt string) (githubmcp.TimelineEpic, bool)) (githubmcp.Timeline, error)
	// TimelineRest reads the epics that Timeline left out (#7027).
	TimelineRest(ctx context.Context, repo string, t githubmcp.Timeline) (githubmcp.Timeline, error)
	// Milestones are the open milestones with their due dates (#4654).
	Milestones(ctx context.Context, repo string) ([]githubmcp.Milestone, error)
	forgeGitHubWrites
}

// forgeGitLab is what the forge reads ask of GitLab; a test gives a fake.
type forgeGitLab interface {
	Search(ctx context.Context, projects []string, f gitlabmcp.SearchFilter, after string, first int) (gitlabmcp.SearchPage, error)
	ItemPage(ctx context.Context, project string, number int, mr bool, before string) (gitlabmcp.ItemDetail, error)
	Plan(ctx context.Context, project string, number int) (gitlabmcp.Plan, error)
	// Blockers are the blockers of a standing epic's children (#4242).
	Blockers(ctx context.Context, project string, numbers []int) (map[int][]gitlabmcp.Ref, error)
	// Parents are the parents of a standing epic's issues, for parent: none (#4335).
	Parents(ctx context.Context, project string, numbers []int) (map[int]gitlabmcp.Ref, error)
	GroupBoard(ctx context.Context, group string, id int) (gitlabmcp.BoardScope, error)
	// Releases and Compare are a project's newest releases and a release's commits (#4426).
	Releases(ctx context.Context, project string, limit int) ([]gitlabmcp.RepoRelease, error)
	Compare(ctx context.Context, project, from, to string) ([]gitlabmcp.Commit, error)
	forgeGitLabWrites
}

// forgeJira is what the forge reads and writes ask of Jira; a test gives a fake.
type forgeJira interface {
	Search(ctx context.Context, projects []string, f jiramcp.SearchFilter, after string, first int) (jiramcp.SearchPage, error)
	ItemPage(ctx context.Context, key, before string) (jiramcp.ItemDetail, error)
	Comment(ctx context.Context, key, body string) (string, error)
	SetLabels(ctx context.Context, key string, add, remove []string) error
	Labels(ctx context.Context, key string) ([]string, map[string]string, error)
	SetState(ctx context.Context, key string, closed bool) error
	Transition(ctx context.Context, key, id string) error
	Plan(ctx context.Context, key string) (jiramcp.Plan, error)
	// Blockers are the blockers of a standing epic's children (#4242), by their keys.
	Blockers(ctx context.Context, keys []string) (map[string][]jiramcp.Ref, error)
	BoardFilter(ctx context.Context, board string) (string, error)
	// SetPriority sets the priority field (#6091).
	SetPriority(ctx context.Context, key, priority string) error
}

// forgeLinear is what the forge reads ask of Linear; a test gives a fake.
type forgeLinear interface {
	Search(ctx context.Context, teams []string, f linearmcp.SearchFilter, after string, first int) (linearmcp.SearchPage, error)
	ItemPage(ctx context.Context, identifier, before string) (linearmcp.ItemDetail, error)
	Plan(ctx context.Context, identifier string) (linearmcp.Plan, error)
	// Blockers are the blockers of a standing epic's children (#4242), by their identifiers.
	Blockers(ctx context.Context, identifiers []string) (map[string][]linearmcp.Ref, error)
	forgeLinearWrites
}

type forgeAnswer struct {
	at   time.Time
	list *wire.ForgeList
	item *wire.ForgeItemDetail
	plan *forgePlanAnswer
	// timeline is a repo's read for work/timeline (#4172).
	timeline *githubmcp.Timeline
	// timelineFrom is when a first timeline's epics start: those closed before it are in its Rest (#7027).
	timelineFrom time.Time
	// releases is a forge/releases answer (#4426).
	releases *wire.ForgeReleases
}

// forgePlanAnswer is an epic and its children as the forge said them (#3267).
type forgePlanAnswer struct {
	epic     wire.ForgeItem
	children []planChild
	// standing is a standing epic's query (#3661), nil for any other epic.
	standing *wire.ForgeStanding
}

type forgeBook struct {
	forgeMu    sync.Mutex
	forgeCache map[string]forgeAnswer
	// forgeJoin joins the asks of one list (#6538) or one plan (#7073) that are in flight at once; a test's forgeListJoining is
	// called as each ask comes to it.
	forgeJoin        singleflight.Group
	forgeListJoining func()
	// forgePlanJoining, a test's, is called as each ask of a plan comes to forgeJoin (#7073).
	forgePlanJoining func()
	// blockers joins the blocker reads of the forge/next calls in flight (#8271).
	blockers blockerBook
	// forgeRoots is the GitLab each GitLab folder's remote is on, and its project there, read
	// once: a remote seldom changes.
	forgeRoots map[string][2]string
	// newForgeGitHub is GitHub as the token's owner; a test gives a fake.
	newForgeGitHub func(token string) forgeGitHub
	// newForgeGitLab is the GitLab at root as the token's owner; a test gives a fake.
	newForgeGitLab func(root, token string) forgeGitLab
	// newForgeLinear is Linear with the Authorization header's value; a test gives a fake.
	newForgeLinear func(key string) forgeLinear
	// newForgeJira is Jira with the connector's sign-in; a test gives a fake.
	newForgeJira func(auth jiramcp.Auth) forgeJira
	// newForgeAzureBoards is Azure Boards at base with a token; a test gives a fake.
	newForgeAzureBoards func(base, token string) forgeAzureBoards
	// newForgeForgejo is the Forgejo at root as the token's owner; a test gives a fake.
	newForgeForgejo func(root, token string) forgeForgejo
	// newForgeBitbucket is the Bitbucket API at root as the token's owner (with email for an
	// Atlassian API token); a test gives a fake.
	newForgeBitbucket func(root, email, token string) forgeBitbucket
	// newForgeAzureDevOps is the Azure DevOps at root with a token; a test gives a fake.
	newForgeAzureDevOps func(root, token string) forgeAzureDevOps
	// forgeImages are the images forge/image read (#4009), the most recent kept.
	forgeImages forgeImageCache
	// forgeImageTransport reads forge/image's images; a test gives a fake, nil is the default.
	forgeImageTransport http.RoundTripper
	// publicImageTransport reads from the hosts that the person chose; a test gives a fake, nil
	// is the package's.
	publicImageTransport http.RoundTripper
	// imagePlaces are the places at each host that the person chose: a read takes one (#7274).
	imagePlaces imageHostPlaces
	// imageWait and imageWaitMost are forgeImageWait and forgeImageWaitMost; a test gives
	// shorter ones, 0 is the constant.
	imageWait, imageWaitMost time.Duration
	// imageHosts is the hosts that the person allowed (#7138).
	imageHosts imageHostsState
	// keptGitHub is forgeGitHubKept's client, as keptGitHubToken (#6349).
	keptGitHub      forgeGitHub
	keptGitHubToken string
	// forgeUnchanged is what forge/changes last read of each GitHub source while it had not
	// changed (#6349), so a read whose probe says the same answers it again with no search.
	forgeUnchanged map[string]unchangedRead
}

func (d *Daemon) registerForge() {
	list := func(prs bool) func(context.Context, *Client, wire.ForgeListRequest) (wire.ForgeList, error) {
		return func(ctx context.Context, _ *Client, r wire.ForgeListRequest) (wire.ForgeList, error) {
			return d.forgeList(ctx, prs, &r)
		}
	}
	item := func(kind string) func(context.Context, *Client, wire.ForgeItemRequest) (wire.ForgeItemDetail, error) {
		return func(ctx context.Context, _ *Client, r wire.ForgeItemRequest) (wire.ForgeItemDetail, error) {
			return d.forgeItem(ctx, kind, r)
		}
	}
	On(d, wire.CallForgeIssues, list(false))
	On(d, wire.CallForgePulls, list(true))
	On(d, wire.CallForgeIssue, item(lineage.KindIssue))
	On(d, wire.CallForgePull, item(lineage.KindPR))
	d.registerForgePlans()
	d.registerForgeWrites()
	d.registerForgePlanFields()
	d.registerForgeBoards()
	d.registerForgeImage()
	d.registerForgeReleases()
	d.registerForgeSync()
}

// forgeCursor is a list's cursor, one per forge by its name, so a page goes on where each forge
// stopped. Done are the forges whose list has ended. Totals are each forge's count from its
// first page, so every page says the list's total (#4396). Its JSON is flat, {"github": "…",
// "done": […], "totals": {…}}, so a cursor from a daemon before the map (#4360) still reads.
type forgeCursor struct {
	At     map[string]string
	Done   []string
	Totals map[string]int
}

// set is where forge goes on from; "" is from its start.
func (c *forgeCursor) set(forge, at string) {
	if at == "" {
		delete(c.At, forge)
		return
	}
	if c.At == nil {
		c.At = map[string]string{}
	}
	c.At[forge] = at
}

func (c forgeCursor) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	for forge, at := range c.At {
		if at != "" {
			m[forge] = at
		}
	}
	if len(c.Done) > 0 {
		m["done"] = c.Done
	}
	if len(c.Totals) > 0 {
		m["totals"] = c.Totals
	}
	return json.Marshal(m)
}

func (c *forgeCursor) UnmarshalJSON(b []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*c = forgeCursor{}
	for k, v := range m {
		if k == "done" {
			if err := json.Unmarshal(v, &c.Done); err != nil {
				return err
			}
			continue
		}
		if k == "totals" {
			if err := json.Unmarshal(v, &c.Totals); err != nil {
				return err
			}
			continue
		}
		var at string
		if err := json.Unmarshal(v, &at); err != nil {
			return err
		}
		c.set(k, at)
	}
	return nil
}

func (c forgeCursor) text() *string {
	b, _ := json.Marshal(c)
	s := base64.RawURLEncoding.EncodeToString(b)
	return &s
}

func cursorOf(s *string) (forgeCursor, error) {
	var c forgeCursor
	if s == nil || *s == "" {
		return c, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(*s)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, errors.New("the cursor is not one a list gave")
	}
	return c, nil
}

// forgeList is a page of the issues or pull requests of r.folder, or of every folder.
func (d *Daemon) forgeList(ctx context.Context, prs bool, r *wire.ForgeListRequest) (wire.ForgeList, error) {
	return d.forgeListAsked(ctx, prs, *r, "")
}

// forgeListAsked is forgeList of the pull requests with a review requested from reviewer
// (#5803), on GitHub; of every item for "".
func (d *Daemon) forgeListAsked(ctx context.Context, prs bool, r wire.ForgeListRequest, reviewer string) (wire.ForgeList, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	method := map[bool]string{false: "forge/issues", true: "forge/pulls"}[prs]
	limit, state, cursor, err := forgeListChecked(method, &r)
	if err != nil {
		return wire.ForgeList{}, err
	}
	folders, board, ok, err := d.forgeListFolders(method, prs, &r)
	if err != nil {
		return wire.ForgeList{}, err
	}
	if !ok {
		return wire.ForgeList{Items: []wire.ForgeItem{}}, nil
	}
	filter := forgeFilter{PRs: prs, State: state, Label: deref(r.Label), Assignee: deref(r.Assignee), Query: deref(r.Query),
		Feature: deref(r.Feature), Reviewer: reviewer, Board: board, Sort: deref(r.Sort)}
	if r.UpdatedSince != nil {
		filter.UpdatedSince = r.UpdatedSince.Time()
	}
	moved, scopeKeys := d.forgeListScopes(ctx, folders, prs, board, reviewer)
	key, _ := json.Marshal([]any{method, scopeKeys, board.key(), r.State, r.Label, r.Assignee, r.Query, r.Feature, reviewer, cursor, limit, r.UpdatedSince, r.Sort})
	// A Refresh (fresh) reads the forges, not the answer kept for forgeCacheFor (#6642); the key leaves it out, so
	// its answer replaces the kept one.
	fresh := r.Fresh != nil && *r.Fresh
	if a, ok := d.forgeCached(string(key)); ok && a.list != nil && !fresh {
		return *a.list, nil
	}
	// Asks of the same list at once read it once (#6538): a cold start asks each list from several places.
	// The read goes on when the first to ask goes, so the others still get it. An ask that comes just after a
	// read ends finds its answer kept.
	if d.forgeListJoining != nil {
		d.forgeListJoining()
	}
	answer, err, _ := d.forgeJoin.Do(string(key), func() (any, error) {
		if a, ok := d.forgeCached(string(key)); ok && a.list != nil && !fresh {
			return *a.list, nil
		}
		return d.forgeListRead(context.WithoutCancel(ctx), moved, cursor, filter, limit, string(key)), nil
	})
	if err != nil {
		return wire.ForgeList{}, err
	}
	return answer.(wire.ForgeList), nil
}

// forgeListRead reads a page of a list from each forge, merges them, and keeps the answer under key.
func (d *Daemon) forgeListRead(ctx context.Context, moved []forgeListScoped, cursor forgeCursor, filter forgeFilter, limit int, //nolint:gocritic // hugeParam: the body takes the address of its own copy
	key string) wire.ForgeList {
	// When the forges were read, for a client's "Last update" (#6642): a kept answer keeps it.
	out := wire.ForgeList{Items: []wire.ForgeItem{}, ReadAt: new(wire.DateOf(nowFunc()))}
	pages := forgeListPages(ctx, moved, cursor, &filter, limit)
	var more bool
	totals := listTotals(cursor, pages)
	out.Items, cursor, more = mergeForgePagesBy(pages, cursor, limit, filter.Sort == forgeSortPriority)
	cursor.Totals = totals
	names := make([]string, len(moved))
	for n, m := range moved {
		names[n] = m.forge.Name()
	}
	if total, ok := listTotal(names, totals); ok {
		out.Total = new(int64(total))
	}
	forgeListFillForgesAndErrors(&out, moved, pages)
	out.Scopes = forgeListScopeNames(moved)
	if more {
		out.Cursor = cursor.text()
	}
	d.forgeRemember(key, forgeAnswer{list: &out})
	d.resolvedFromForge(out.Items)
	return out
}

// forgeListChecked reads a list request's limit, state and cursor, and says
// which one is not valid.
func forgeListChecked(method string, r *wire.ForgeListRequest) (int, string, forgeCursor, error) {
	limit := forgeListDefault
	if r.Limit != nil {
		if *r.Limit < 1 || *r.Limit > forgeListMost {
			return 0, "", forgeCursor{}, Invalid("%s: limit is 1 to %d", method, forgeListMost)
		}
		limit = int(*r.Limit)
	}
	state := deref(r.State)
	if !slices.Contains([]string{"", "open", "closed", "all"}, state) {
		return 0, "", forgeCursor{}, Invalid("%s: state is open, closed or all", method)
	}
	if !slices.Contains([]string{"", "updated", forgeSortPriority}, deref(r.Sort)) {
		return 0, "", forgeCursor{}, Invalid("%s: sort is updated or priority", method)
	}
	cursor, err := cursorOf(r.Cursor)
	if err != nil {
		return 0, "", forgeCursor{}, Invalid("%s: %v", method, err)
	}
	return limit, state, cursor, nil
}

// forgeListFolders is the folders a list request is of, and its board when it
// names one. ok is false when the board is in none of the folders: the list is empty.
func (d *Daemon) forgeListFolders(method string, prs bool, r *wire.ForgeListRequest) ([]string, *forgeBoard, bool, error) {
	folders := d.folderPaths()
	if f := deref(r.Folder); f != "" {
		if !slices.Contains(folders, f) {
			return nil, nil, false, Invalid("%s: %s is not a folder on this machine", method, f)
		}
		folders = []string{f}
	} else if p := projectAsked(r.Project); p != "" {
		// A project's window (#9433): only its folders, so the search names only its repos and the
		// total is its own. A machine with none of its folders lists nothing.
		if folders = d.foldersInProject(p); len(folders) == 0 {
			return nil, nil, false, nil
		}
	}
	var board *forgeBoard
	var boardWire wire.ProjectBoard
	if url := deref(r.Board); url != "" {
		var in []string
		var ok bool
		if boardWire, in, ok = d.boardIn(folders, url); !ok {
			return nil, nil, false, nil
		}
		folders = in
	}
	if deref(r.Board) != "" {
		board = narrowToBoard(boardWire, folders, prs)
	}
	return folders, board, true, nil
}

// forgeListScoped is one forge on the interface (#4329) in a list: its scope,
// and why it left folders out.
type forgeListScoped struct {
	forge Forge
	scope forgeScope
	err   error
}

// forgeListScopes is the forges that a list asks, each with its scope, and the
// keys of those scopes for the cache.
func (d *Daemon) forgeListScopes(ctx context.Context, folders []string, prs bool, board *forgeBoard, reviewer string) ([]forgeListScoped, []any) {
	var moved []forgeListScoped
	scopeKeys := []any{}
	for _, f := range d.forges() {
		// A board's list is of the board's forge only, and a list by reviewer of GitHub's.
		if board != nil && board.forge != f.Name() || reviewer != "" && f.Name() != "github" {
			continue
		}
		s, err := f.Sources(ctx, folders, prs)
		if board != nil {
			// A board's list is of the board's own projects: it says nothing of folders left out.
			err = nil
		}
		if s == nil || s.Empty() && err == nil {
			continue
		}
		moved = append(moved, forgeListScoped{f, s, err})
		scopeKeys = append(scopeKeys, f.Name(), s.Key())
	}
	return moved, scopeKeys
}

// forgeListScopeNames is what a list reads (#6641), sorted: each repo or project as sourcesOf names it
// (github:owner/repo), else one forge:key for a forge's whole scope. Two machines whose lists say the same give the
// same list, so a client asks one of them.
func forgeListScopeNames(moved []forgeListScoped) []string {
	names := []string{}
	for _, m := range moved {
		sources := sourcesOf(m.forge.Name(), m.scope)
		for _, s := range sources {
			names = append(names, s.name)
		}
		if len(sources) == 0 {
			key, _ := json.Marshal(m.scope.Key())
			names = append(names, m.forge.Name()+":"+string(key))
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// forgeListPages reads one page from each forge that the cursor has not done.
func forgeListPages(ctx context.Context, moved []forgeListScoped, cursor forgeCursor, filter *forgeFilter, limit int) []forgePage {
	var pages []forgePage
	for _, m := range moved {
		name := m.forge.Name()
		if slices.Contains(cursor.Done, name) {
			continue
		}
		p := forgePage{err: m.err}
		if p.err == nil {
			p, p.err = m.forge.List(ctx, m.scope, *filter, cursor.At[name], limit)
			p, _ = sinceBounded(&p, *filter)
		}
		p.forge = name
		pages = append(pages, p)
	}
	return pages
}

// forgeListFillForgesAndErrors adds to out what each forge with an item on the
// page fills, so a client draws its rows (#4361), and why each page could not be read.
func forgeListFillForgesAndErrors(out *wire.ForgeList, moved []forgeListScoped, pages []forgePage) {
	for _, m := range moved {
		if slices.ContainsFunc(out.Items, func(i wire.ForgeItem) bool { _, ok := m.forge.Owns(i.Node); return ok }) {
			out.Forges = append(out.Forges, m.forge.Caps().wire(m.forge.Name()))
		}
	}
	for _, p := range pages {
		if p.err != nil {
			out.Errors = append(out.Errors, forgeListError(p.forge, p.err))
		}
	}
}

// forgePage is one forge's page of a list: cursors[i] goes on after items[i], next after the
// page ("" at its end); or why the forge could not be read. total is how many items the forge's
// whole list has, given on its first page where Caps().Total says so (#4396).
type forgePage struct {
	forge   string
	items   []wire.ForgeItem
	cursors []string
	next    string
	total   *int
	err     error
}

// listTotals are each forge's count of a list (#4396): from's, and the count on each page that
// is its forge's first. A forge whose first page is its last counts its items, so a forge that
// gives no count has one then; one that could not be read has none yet.
func listTotals(from forgeCursor, pages []forgePage) map[string]int {
	totals := maps.Clone(from.Totals)
	for _, p := range pages {
		if p.err != nil || from.At[p.forge] != "" {
			continue
		}
		n := len(p.items)
		switch {
		case p.total != nil:
			n = *p.total
		case p.next != "":
			continue
		}
		if totals == nil {
			totals = map[string]int{}
		}
		totals[p.forge] = n
	}
	return totals
}

// listTotal is the sum of the forges' totals, and false while one of them has none.
func listTotal(forges []string, totals map[string]int) (int, bool) {
	sum := 0
	for _, f := range forges {
		n, ok := totals[f]
		if !ok {
			return 0, false
		}
		sum += n
	}
	return sum, true
}

// mergeForgePages keeps the newest limit items of the forges' pages, each forge's in its own
// order, and the cursor that goes on after them: each forge from the last of its own kept, a
// forge whose page was all kept and was its last is done, and a forge that failed is asked
// again from where it was. more says some forge goes on.
func mergeForgePages(pages []forgePage, from forgeCursor, limit int) ([]wire.ForgeItem, forgeCursor, bool) {
	return mergeForgePagesBy(pages, from, limit, false)
}

// forgeSortPriority is a list request's sort in priority order (#6538).
const forgeSortPriority = "priority"

// mergeForgePagesBy is mergeForgePages, by priority first when byPriority (#6538): each forge's
// page is in that order already, so the merge keeps it.
func mergeForgePagesBy(pages []forgePage, from forgeCursor, limit int, byPriority bool) ([]wire.ForgeItem, forgeCursor, bool) {
	items := []wire.ForgeItem{}
	taken := make([]int, len(pages))
	before := func(a, b wire.ForgeItem) bool {
		if byPriority {
			if ra, rb := standingRank(&a), standingRank(&b); ra != rb {
				return ra < rb
			}
		}
		return a.UpdatedAt > b.UpdatedAt
	}
	for len(items) < limit {
		best := -1
		for n, p := range pages {
			if taken[n] < len(p.items) && (best < 0 || before(p.items[taken[n]], pages[best].items[taken[best]])) {
				best = n
			}
		}
		if best < 0 {
			break
		}
		items = append(items, pages[best].items[taken[best]])
		taken[best]++
	}
	next := forgeCursor{At: maps.Clone(from.At), Done: slices.Clone(from.Done)}
	more := false
	for n, p := range pages {
		switch {
		case p.err != nil:
		case taken[n] == len(p.items) && p.next == "":
			next.Done = append(next.Done, p.forge)
			next.set(p.forge, "")
			continue
		case taken[n] == len(p.items):
			next.set(p.forge, p.next)
		case taken[n] > 0 && taken[n] <= len(p.cursors):
			next.set(p.forge, p.cursors[taken[n]-1])
		}
		more = more || p.err == nil
	}
	return items, next, more
}

// gitlabProjectAt is the GitLab a folder's remote is on (connected first), and its project there.
func (d *Daemon) gitlabProjectAt(ctx context.Context, folder, connected string) (root, project string) {
	at := d.forgeRootAt(ctx, folder+" "+connected, folder, func(remotes []string) [2]string {
		var roots []string
		if connected != "" {
			roots = append(roots, connected)
		}
		root, project, _ := gitlabmcp.ProjectIn(remotes, append(roots, connections.GitLabCom))
		return [2]string{root, project}
	})
	return at[0], at[1]
}

// forgeRootAt is what find says of folder's git remotes, kept under key, so a folder's
// remotes are read once for each forge (the forge's root and repository). A read that fails
// says "not known" and keeps nothing, so the next call reads again (#6064): a folder is not
// put off its forge for good by one slow git.
func (d *Daemon) forgeRootAt(ctx context.Context, key, folder string, find func(remotes []string) [2]string) [2]string {
	d.forgeMu.Lock()
	at, ok := d.forgeRoots[key]
	d.forgeMu.Unlock()
	if ok {
		return at
	}
	remotes, err := folderRemotes(ctx, folder)
	if err != nil {
		log.Printf("forge of %s: %s", strconv.Quote(folder), strconv.Quote(err.Error()))
		return [2]string{}
	}
	at = find(remotes)
	d.forgeMu.Lock()
	defer d.forgeMu.Unlock()
	if d.forgeRoots == nil || len(d.forgeRoots) >= forgeCached {
		d.forgeRoots = map[string][2]string{}
	}
	d.forgeRoots[key] = at
	return at
}

// folderLinearTeams is the Linear teams, by key, that a folder's .agents/folder.json names for
// its tasks: "linearTeams": ["ENG"].
func (d *Daemon) folderLinearTeams(folder string) []string {
	return d.folderKeys(folder, "linearTeams")
}

// linearFolder is the first folder whose .agents/folder.json names team, or, when no folder
// names any, the folder the whole workspace acts from (#3311); else "".
func (d *Daemon) linearFolder(team string) string {
	for _, f := range d.folderPaths() {
		if slices.Contains(d.folderLinearTeams(f), team) {
			return f
		}
	}
	if d.anyLinearTeams() {
		return ""
	}
	return d.linearHome()
}

// anyLinearTeams says some folder here names Linear teams: then Work lists only theirs.
func (d *Daemon) anyLinearTeams() bool {
	for _, f := range d.folderPaths() {
		if len(d.folderLinearTeams(f)) > 0 {
			return true
		}
	}
	return false
}

// linearHome is the folder a workspace's Linear issues act from (Start Agent): the first one
// whose Linear connector is set up and approved, as the connector's row was (#2032), else the
// first folder.
func (d *Daemon) linearHome() string {
	folders := d.folderPaths()
	for _, f := range folders {
		for _, name := range d.viewServerNames(f) {
			if s, problem := d.viewServerFor(name, f); problem == 0 {
				if ours, ok := oursForServer(&s); ok && ours.ID == "agents/linear" {
					return f
				}
			}
		}
	}
	if len(folders) == 0 {
		return ""
	}
	return folders[0]
}

// folderJiraProjects is the Jira projects, by key, that a folder's .agents/folder.json names
// for its tasks: "jiraProjects": ["PROJ"] (#3260).
func (d *Daemon) folderJiraProjects(folder string) []string {
	return d.folderKeys(folder, "jiraProjects")
}

// folderKeys is the team or project keys (ENG, PROJ) a folder's .agents/folder.json lists
// under name, in capitals.
func (d *Daemon) folderKeys(folder, name string) []string {
	m, err := d.approvedConfig(folder)
	if err != nil {
		return nil
	}
	list, _ := m[name].([]any)
	var keys []string
	for _, v := range list {
		if t, ok := v.(string); ok && linearTeam.MatchString(strings.ToUpper(t)) {
			keys = append(keys, strings.ToUpper(t))
		}
	}
	return keys
}

// jiraFolder is the first folder whose .agents/folder.json names project, or "".
func (d *Daemon) jiraFolder(project string) string {
	for _, f := range d.folderPaths() {
		if slices.Contains(d.folderJiraProjects(f), project) {
			return f
		}
	}
	return ""
}

// forgeItem is one issue or pull request, with its body and a page of its comments.
func (d *Daemon) forgeItem(ctx context.Context, kind string, r wire.ForgeItemRequest) (wire.ForgeItemDetail, error) {
	method := itemMethod(kind)
	if r.Node.Kind != kind {
		return wire.ForgeItemDetail{}, Invalid("%s: the node's kind is %s, not %s", method, r.Node.Kind, kind)
	}
	key, _ := json.Marshal([]any{method, r.Node.Ref, r.Cursor})
	if a, ok := d.forgeCached(string(key)); ok && a.item != nil {
		return *a.item, nil
	}
	f, ref, ok := d.forgeOwning(r.Node)
	if !ok {
		return wire.ForgeItemDetail{}, Invalid("%s: %s is not an issue or a pull request on GitHub, GitLab, Forgejo, Bitbucket, Azure DevOps, Linear, Jira or Azure Boards", method, r.Node.Ref)
	}
	out, err := f.Item(ctx, ref, deref(r.Cursor))
	if err != nil {
		return wire.ForgeItemDetail{}, forgeCannotErr(method, f, err)
	}
	if out.Start != nil {
		out.Start.WorksOn = forgeWorkRefs(&out.Item)
	}
	out.Actions = f.Caps().itemActions(out)
	if slices.Contains(out.Actions, wire.ForgeActionPriority) && out.PriorityOptions == nil {
		out.PriorityOptions = priorityChoices(map[string]string{
			"urgent": "Urgent", "high": "High", "medium": "Medium", "": "None", "low": "Low", "lowest": "Lowest",
		})
	}
	if kind == lineage.KindPR {
		out.Viewer = d.forgeViewer(f.Name())
	}
	d.forgeRemember(string(key), forgeAnswer{item: &out})
	d.resolvedFromForge([]wire.ForgeItem{out.Item})
	return out, nil
}

// forgeViewer is the login the person's connection to the forge named name has (#5804): the
// one forge/approve reviews as, so a client knows which reviewer and which author is the
// person. nil where the connection does not say it. It is kept in memory (#6531) until a
// write to the store, or forgeCacheFor.
func (d *Daemon) forgeViewer(name string) *string {
	switch name {
	case connections.GitHub, connections.GitLab, connections.Forgejo, connections.Bitbucket, connections.AzureDevOps:
	default:
		return nil
	}
	d.viewerMu.Lock()
	kept, ok := d.viewers[name]
	gen := d.viewerGen
	d.viewerMu.Unlock()
	if ok && nowFunc().Sub(kept.at) < forgeCacheFor {
		return kept.login
	}
	at := nowFunc()
	c, found, err := d.readConnection(name)
	if err != nil {
		// A store that does not read is not kept: the next call reads it again.
		return nil
	}
	var login *string
	if found && c.Login != "" {
		login = &c.Login
	}
	d.viewerMu.Lock()
	if d.viewerGen == gen {
		if d.viewers == nil {
			d.viewers = map[string]keptViewer{}
		}
		d.viewers[name] = keptViewer{login, at}
	}
	d.viewerMu.Unlock()
	return login
}

// gitlabOf is the connected GitLab, the project of repo there and a folder on it: a node names
// its project's path only, so a folder on it says which GitLab that is.
func (d *Daemon) gitlabOf(ctx context.Context, method string, repo forgeRepo) (forgeGitLab, string, string, error) {
	gl, connected := d.gitlabConnection()
	if !connected || !gl.Usable(nowFunc()) {
		return nil, "", "", errors.New(gitlabmcp.NotConnected)
	}
	root := gitlabmcp.BaseURL(gl.URL)
	folder := d.repoFolder(repo)
	if folder == "" {
		return nil, "", "", Invalid("%s: no folder here is on %s", method, repo.path)
	}
	at, project := d.gitlabProjectAt(ctx, folder, gl.URL)
	if at != root {
		return nil, "", "", Invalid("%s: %s is not on the connected GitLab, %s", method, repo.path, root)
	}
	return d.forgeGitLab(root), project, folder, nil
}

func forgeEventOf(kind, actor, at, assignee, label, color string) wire.ForgeEvent {
	event := wire.ForgeEvent{
		Kind: wire.ForgeEventKind(kind), Actor: optional(actor),
		At: forgeDate(at), Assignee: optional(assignee),
	}
	if label != "" {
		event.Label = &wire.ForgeLabel{Name: label, Color: optional(color)}
	}
	return event
}

func forgeCommentOf(author, avatar, body, at, url string, bot bool) wire.ForgeComment {
	c := wire.ForgeComment{Author: author, Avatar: optional(avatar), Body: body, At: forgeDate(at), URL: optional(url)}
	if bot {
		c.Bot = new(true)
	}
	return c
}

// forgeGitHub is GitHub as the person's connection on this host, or why there is none.
func (d *Daemon) forgeGitHub() (forgeGitHub, error) {
	c, ok := d.githubConnection()
	if !ok || !c.Usable(nowFunc()) {
		return nil, errors.New(githubmcp.NotConnected)
	}
	return d.forgeGitHubAs(c.Access), nil
}

// forgeGitHubAs is GitHub as token.
func (d *Daemon) forgeGitHubAs(token string) forgeGitHub {
	if d.newForgeGitHub != nil {
		return d.newForgeGitHub(token)
	}
	// A walk points GitHub at its fixture server (AGENTS_TEST_GITHUB_URL), as the skill catalogue does.
	api := ""
	if e := d.catalogEndpoints(); !e.IsLive() {
		api = e.API
	}
	return githubmcp.NewRealGitHub(api, func() string { return token }, nil)
}

// forgeGitHubKept is GitHub as the person's connection, one client kept for as long as the
// token is the same (#6349), so the ETags of its GET answers are kept from call to call and an
// unchanged answer is a 304, which costs no rate limit. forgeGitHub makes a new one each call.
func (d *Daemon) forgeGitHubKept() (forgeGitHub, error) {
	c, ok := d.githubConnection()
	if !ok || !c.Usable(nowFunc()) {
		return nil, errors.New(githubmcp.NotConnected)
	}
	d.forgeMu.Lock()
	defer d.forgeMu.Unlock()
	if d.keptGitHub == nil || d.keptGitHubToken != c.Access {
		d.keptGitHub, d.keptGitHubToken = d.forgeGitHubAs(c.Access), c.Access
	}
	return d.keptGitHub, nil
}

// forgeGitLab is the GitLab at root as the person's connection; the caller has checked there is one.
func (d *Daemon) forgeGitLab(root string) forgeGitLab {
	c, _ := d.gitlabConnection()
	if d.newForgeGitLab != nil {
		return d.newForgeGitLab(root, c.Access)
	}
	token := c.Access
	return gitlabmcp.NewRealGitLab(root, func() string { return token }, nil)
}

// forgeLinear is Linear as the person's connection on this host, or why there is none.
func (d *Daemon) forgeLinear() (forgeLinear, error) {
	s, err := d.connectionStore()
	var c connections.Connection
	ok := false
	if err == nil {
		c, ok, err = s.Get(connections.Linear)
	}
	if err != nil || !ok || !c.Usable(nowFunc()) {
		return nil, errors.New("Linear is not connected, or its token ended: connect Linear in Connectors")
	}
	// The connection's token is OAuth's, which says Bearer.
	key := "Bearer " + c.Access
	if d.newForgeLinear != nil {
		return d.newForgeLinear(key), nil
	}
	// A walk points Linear at its fixture server (#3311), as AGENTS_TEST_GITHUB_URL does GitHub.
	return linearmcp.NewRealLinear(os.Getenv(linearTestVariable), func() string { return key }), nil
}

// linearConnected says this host has a Linear connection, usable or not: a list without one
// leaves Linear out, with no error, as most people have no Linear.
func (d *Daemon) linearConnected() bool {
	s, err := d.connectionStore()
	if err != nil {
		return false
	}
	_, ok, err := s.Get(connections.Linear)
	return err == nil && ok
}

// forgeJira is Jira as the jira connector's sign-in on this host (its secrets), or why there is none.
func (d *Daemon) forgeJira() (forgeJira, error) {
	secrets := d.secrets()
	auth := jiramcp.TokenAuth(secrets["JIRA_URL"], secrets["JIRA_EMAIL"], secrets["JIRA_API_TOKEN"])
	if auth.Site == "" || auth.Header == "" {
		return nil, errors.New("Jira is not signed in: add the Jira connector in Connectors, with its site and API token")
	}
	if d.newForgeJira != nil {
		return d.newForgeJira(auth), nil
	}
	return jiramcp.NewRealJira(func() jiramcp.Auth { return auth }), nil
}

// forgeItemOf is a GitHub item in the one model, from folder.
func forgeItemOf(i *githubmcp.Item, folder string) wire.ForgeItem {
	// Lineage refs are lower case; GitHub says the repo as its owner wrote it.
	repo := forgeRepo{"github", strings.ToLower(i.Repo)}
	node := repo.issue(i.Number)
	if i.PR {
		node = repo.pr(i.Number)
	}
	out := wire.ForgeItem{Node: node, Title: i.Title, State: i.State, URL: optional(i.URL), Folder: optional(folder),
		Author: optional(i.Author), AuthorAvatar: optional(i.AuthorAvatar), StateReason: optional(i.StateReason), Assignees: i.Assignees, Milestone: optional(i.Milestone),
		Labels: forgeLabelsOf(i.Labels, i.LabelColors), UpdatedAt: forgeDate(i.UpdatedAt), Comments: int64(i.Comments),
		CreatedAt: forgeDateOptional(i.CreatedAt), ClosedAt: forgeDateOptional(i.ClosedAt), MilestoneDue: forgeDueOptional(i.MilestoneDue)}
	if out.Assignees == nil {
		out.Assignees = []string{}
	}
	if i.PR {
		withPlanLabels(&out, forgeOwn{})
		out.Draft, out.AutoMerge = new(i.Draft), new(i.AutoMerge)
		out.Checks, out.Review, out.Mergeable = optional(i.Checks), optional(i.Review), optional(i.Mergeable)
		withPullRefs(&out, i.HeadRef, i.BaseRef, i.MergedBy, i.MergeCommit)
		return out
	}
	var parent *wire.LineageNode
	if i.ParentRepo != "" {
		parent = new(forgeRepo{"github", strings.ToLower(i.ParentRepo)}.issue(i.ParentNumber))
	}
	withHierarchy(&out, parent, i.SubTotal, i.SubDone)
	out.Priority, out.PriorityName = optional(i.Priority), optional(i.PriorityName)
	withPlanLabels(&out, forgeOwn{priority: i.PriorityField})
	return out
}

// gitlabItemOf is a GitLab item in the one model, from folder.
func gitlabItemOf(i *gitlabmcp.Item, folder string) wire.ForgeItem {
	repo := forgeRepo{"gitlab", strings.ToLower(i.Project)}
	node := repo.issue(i.Number)
	if i.MR {
		node = repo.pr(i.Number)
	}
	out := wire.ForgeItem{Node: node, Title: i.Title, State: i.State, URL: optional(i.URL), Folder: optional(folder),
		Labels: forgeLabelsOf(i.Labels, i.LabelColors), Author: optional(i.Author), AuthorAvatar: optional(i.AuthorAvatar), Assignees: i.Assignees,
		Milestone: optional(i.Milestone), UpdatedAt: forgeDate(i.UpdatedAt), CreatedAt: forgeDateOptional(i.CreatedAt), ClosedAt: forgeDateOptional(i.ClosedAt), Comments: int64(i.Comments),
		MilestoneDue: forgeDueOptional(i.MilestoneDue)}
	if out.Assignees == nil {
		out.Assignees = []string{}
	}
	if i.MR {
		withPlanLabels(&out, forgeOwn{})
		out.Draft, out.AutoMerge = new(i.Draft), new(i.AutoMerge)
		out.Checks, out.Review, out.Mergeable = optional(i.Checks), optional(i.Review), optional(i.Mergeable)
		withPullRefs(&out, i.HeadRef, i.BaseRef, i.MergedBy, i.MergeCommit)
		return out
	}
	var parent *wire.LineageNode
	if i.ParentProject != "" {
		parent = new(forgeRepo{"gitlab", strings.ToLower(i.ParentProject)}.issue(i.ParentNumber))
	}
	withHierarchy(&out, parent, i.SubTotal, i.SubDone)
	withPlanLabels(&out, forgeOwn{})
	return out
}

// linearItemOf is a Linear issue in the one model, from folder.
func linearItemOf(i *linearmcp.Item, folder string) wire.ForgeItem {
	out := wire.ForgeItem{Node: linearNode(i.Identifier), Title: i.Title, State: i.State,
		URL: optional(i.URL), Folder: optional(folder), Labels: forgeLabelsOf(i.Labels, i.LabelColors), Author: optional(i.Author), AuthorAvatar: optional(i.AuthorAvatar), StateReason: optional(i.StateReason),
		Assignees: i.Assignees, Milestone: optional(i.Milestone), UpdatedAt: forgeDate(i.UpdatedAt), CreatedAt: forgeDateOptional(i.CreatedAt), ClosedAt: forgeDateOptional(i.ClosedAt), Comments: int64(i.Comments),
		MilestoneDue: forgeDueOptional(i.MilestoneDue), Priority: optional(i.Priority), PriorityName: optional(i.PriorityName)}
	if out.Assignees == nil {
		out.Assignees = []string{}
	}
	var parent *wire.LineageNode
	if i.Parent != "" {
		parent = new(linearNode(i.Parent))
	}
	withHierarchy(&out, parent, i.SubTotal, i.SubDone)
	// Linear has a priority on every issue, and no hold state.
	withPlanLabels(&out, forgeOwn{priority: true})
	return out
}

// jiraItemOf is a Jira issue in the one model, from folder.
func jiraItemOf(i *jiramcp.Item, folder string) wire.ForgeItem {
	out := wire.ForgeItem{Node: jiraNode(i.Key), Title: i.Title, State: i.State,
		Status: optional(i.Status), URL: optional(i.URL), Folder: optional(folder), Labels: forgeLabelsOf(i.Labels, nil),
		Author: optional(i.Author), AuthorAvatar: optional(i.AuthorAvatar), StateReason: optional(i.StateReason), Assignees: i.Assignees, Milestone: optional(i.Milestone), UpdatedAt: forgeDate(i.UpdatedAt), CreatedAt: forgeDateOptional(i.CreatedAt), ClosedAt: forgeDateOptional(i.ClosedAt),
		Comments: int64(i.Comments), MilestoneDue: forgeDueOptional(i.MilestoneDue), Priority: optional(i.Priority), PriorityName: optional(i.PriorityName)}
	if out.Assignees == nil {
		out.Assignees = []string{}
	}
	var parent *wire.LineageNode
	if i.Parent != "" {
		parent = new(jiraNode(i.Parent))
	}
	withHierarchy(&out, parent, i.SubTotal, i.SubDone)
	// Jira has no hold of its own; a status named On hold is the usual one.
	if isHoldName(i.Status) {
		out.OnHold = new(true)
	}
	withPlanLabels(&out, forgeOwn{priority: i.PriorityField})
	return out
}

// forgeLabelsOf gives each label its colour as #rrggbb (#4362). A forge that gives rrggbb with no
// #, or in capitals, is put right here; a colour that is not six hex digits (a name) is left out,
// and the client draws a neutral chip.
func forgeLabelsOf(names []string, colors map[string]string) []wire.ForgeLabel {
	out := make([]wire.ForgeLabel, 0, len(names))
	for _, name := range names {
		out = append(out, wire.ForgeLabel{Name: name, Color: optional(forgeLabelColor(colors[name]))})
	}
	return out
}

var forgeHexColor = regexp.MustCompile(`^#?[0-9a-fA-F]{6}$`)

// forgeLabelColor is c as #rrggbb, or "" when c is not six hex digits.
func forgeLabelColor(c string) string {
	c = strings.TrimSpace(c)
	if !forgeHexColor.MatchString(c) {
		return ""
	}
	return "#" + strings.ToLower(strings.TrimPrefix(c, "#"))
}

// resolvedFromForge keeps what the lists read in the lineage cache (#3089), so a walk to an
// item a page has shown has its title without asking the forge again.
func (d *Daemon) resolvedFromForge(items []wire.ForgeItem) {
	if d.resolvedFromForgeLocked(items) {
		d.refreshPrioritiesSoon()
	}
}

// resolvedFromForgeLocked is resolvedFromForge under resolveMu; true when an issue's priority
// changed, so the sessions on it are worked out again (#5847).
func (d *Daemon) resolvedFromForgeLocked(items []wire.ForgeItem) (priorityChanged bool) {
	now := nowFunc()
	d.resolveMu.Lock()
	defer d.resolveMu.Unlock()
	if d.resolveCache == nil {
		d.resolveCache = map[wire.LineageNode]resolvedEntry{}
	}
	for j := range items {
		i := &items[j]
		labels := make([]string, len(i.Labels))
		for n, l := range i.Labels {
			labels[n] = l.Name
		}
		had, cached := d.resolveCache[i.Node]
		if !cached && len(d.resolveCache) >= resolvedCached {
			d.dropOldestResolvedLocked()
		}
		state := i.State
		parent := had.parent
		if i.Parent != nil {
			p := *i.Parent
			parent = &p
		}
		milestone := had.milestone
		if i.Milestone != nil {
			milestone = *i.Milestone
		}
		priority := deref(i.Priority)
		if priority != had.priority {
			priorityChanged = true
		}
		d.resolveCache[i.Node] = resolvedEntry{resolved: wire.LineageResolved{Title: i.Title, State: &state, Labels: labels, CreatedAt: i.CreatedAt, ClosedAt: i.ClosedAt}, ok: true, at: now,
			parent: parent, milestone: milestone, priority: priority}
	}
	return priorityChanged
}

func (d *Daemon) forgeCached(key string) (forgeAnswer, bool) {
	d.forgeMu.Lock()
	defer d.forgeMu.Unlock()
	a, ok := d.forgeCache[key]
	if !ok || nowFunc().Sub(a.at) >= forgeCacheFor {
		return forgeAnswer{}, false
	}
	return a, true
}

// forgeRemember keeps an answer for forgeCacheFor; an answer with an error is not kept, so
// the next ask tries again.
func (d *Daemon) forgeRemember(key string, a forgeAnswer) { //nolint:gocritic // hugeParam: the body changes its own copy
	if a.list != nil && len(a.list.Errors) > 0 || a.releases != nil && len(a.releases.Errors) > 0 {
		return
	}
	a.at = nowFunc()
	d.forgeMu.Lock()
	defer d.forgeMu.Unlock()
	if d.forgeCache == nil {
		d.forgeCache = map[string]forgeAnswer{}
	}
	if _, ok := d.forgeCache[key]; !ok && len(d.forgeCache) >= forgeCached {
		var oldest string
		var at time.Time
		for k, e := range d.forgeCache {
			if at.IsZero() || e.at.Before(at) {
				oldest, at = k, e.at
			}
		}
		delete(d.forgeCache, oldest)
	}
	d.forgeCache[key] = a
}

// forgeDate is an RFC 3339 time from the forge on the wire; 0 when it says none.
func forgeDate(s string) wire.Date {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return wire.DateOf(t)
}

// withPullRefs puts a pull request's branches on i, and who merged it and its merge commit when
// it merged (#4409); a forge's "" is none.
func withPullRefs(i *wire.ForgeItem, head, base, mergedBy, mergeCommit string) {
	i.HeadRef, i.BaseRef = optional(head), optional(base)
	if i.State == "merged" {
		i.MergedBy, i.MergeCommit = optional(mergedBy), optional(mergeCommit)
	}
}

// withPullSize puts a pull request's lines added and deleted and its commits on its page (#4682).
func withPullSize(d *wire.ForgeItemDetail, additions, deletions, commits int) {
	d.Additions, d.Deletions, d.Commits = new(int64(additions)), new(int64(deletions)), new(int64(commits))
}

// forgeReviewerOf is a reviewer in the one model: state is approved, changes_requested,
// commented or pending (#4682).
func forgeReviewerOf(login, avatar, state string) wire.ForgeReviewer {
	return wire.ForgeReviewer{Login: login, Avatar: optional(avatar), State: wire.ForgeReviewerState(state)}
}

// forgeCheckOf is a check with its times, when the forge gives them (#4682).
func forgeCheckOf(name, state, url, startedAt, finishedAt string) wire.ForgeCheck {
	return wire.ForgeCheck{Name: name, State: state, URL: optional(url), StartedAt: forgeDateOptional(startedAt), FinishedAt: forgeDateOptional(finishedAt)}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// forgeDueOptional is a milestone's due date (#5688): a forge says it as a day (2026-12-01:
// GitLab, Linear, Jira) or as a time (GitHub, Forgejo); nil for none or one it cannot read.
func forgeDueOptional(s string) *wire.Date {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		d := wire.DateOf(t)
		return &d
	}
	return forgeDateOptional(s)
}
