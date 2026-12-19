package agentsd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// fakeForgeGitHub is GitHub's search and item reads, and what each was asked.
type fakeForgeGitHub struct {
	mu sync.Mutex
	// priorityField says its repos have the Priority issue field (#6091).
	priorityField bool
	searches      []string
	items         int
	// wrote are the writes asked for (#3130).
	wrote []string
	// epics are what a list of the label epic gives, and plan what Plan gives (#3267).
	epics []githubmcp.Item
	// open, when set, is what a list of the open issues with no label gives (#3741).
	open  []githubmcp.Item
	plan  githubmcp.Plan
	plans int
	// blockers are what Blockers gives, and blocked the numbers it was asked about (#4200).
	blockers map[int][]githubmcp.Ref
	blocked  [][]int
	// timeline is what Timeline gives, and timelines how often it was asked (#4172).
	timeline  githubmcp.Timeline
	timelines int
	// timelineRests is how often TimelineRest was asked (#7027).
	timelineRests int
	// timelineRead are the epics that the last Timeline read, not kept ones (#7028).
	timelineRead []int
	// reviews are what a list by a requested reviewer gives (#3330, #5803).
	reviews []githubmcp.Item
	// waiting are each repo's deploys waiting for a reviewer (#3587).
	waiting map[string][]githubmcp.WaitingDeploy
	// deployErr is what ReviewDeployments gives (#3932).
	deployErr error
	// bare is the clone address and made lists the repositories it made (#4921).
	bare string
	made []string
	// public are the repositories MakePublicRepository was asked for, and private the ones
	// there already that are private (#4921).
	public  []string
	private []string
	// todos are what a list of the label alex-todo gives; bodies and states are ItemPage's
	// body and state by number, when set (#3865).
	todos  []githubmcp.Item
	bodies map[int]string
	// bodyReads are the numbers each Bodies read asked about (#6645).
	bodyReads [][]int
	states    map[int]string
	// authors are ItemPage's author by number, when set (#3860); its head is then h<number>.
	authors map[int]string
	// reviewers are ItemPage's reviewers by number, when set (#5803).
	reviewers map[int][]githubmcp.Reviewer
	// labeled are what a list of a label gives, when set for that label (#3661).
	labeled map[string][]githubmcp.Item
	// milestones are what Milestones gives, and milestoneReads how often it was asked (#4654).
	milestones     []githubmcp.Milestone
	milestoneReads int
	// hold, when set, keeps every Search waiting until it is closed (#5450).
	hold chan struct{}
	// sorts are each Search's sort, and entered, when set, hears each Search that hold keeps (#6538).
	sorts   []string
	entered chan struct{}
	// planHold, when set, keeps every Plan waiting until it is closed, and planEntered hears each one (#7073).
	planHold    chan struct{}
	planEntered chan struct{}
}

func (f *fakeForgeGitHub) Milestones(context.Context, string) ([]githubmcp.Milestone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.milestoneReads++
	return f.milestones, nil
}

func (f *fakeForgeGitHub) Search(_ context.Context, repos []string, sf githubmcp.SearchFilter, after string, first int) (githubmcp.SearchPage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	if f.hold != nil {
		f.mu.Lock()
		f.searches = append(f.searches, "held")
		f.mu.Unlock()
		if f.entered != nil {
			f.entered <- struct{}{}
		}
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, strings.Join(repos, ",")+" "+githubmcp.SearchQuery(repos, sf)+" after="+after)
	f.sorts = append(f.sorts, sf.Sort)
	if sf.Label == "epic" {
		return githubmcp.SearchPage{Items: f.epics}, nil
	}
	if items, ok := f.labeled[sf.Label]; ok {
		return githubmcp.SearchPage{Items: items}, nil
	}
	if f.open != nil && sf.Label == "" && sf.State == "open" && !sf.PRs {
		return githubmcp.SearchPage{Items: f.open}, nil
	}
	if sf.Reviewer != "" {
		return githubmcp.SearchPage{Items: f.reviews}, nil
	}
	if sf.Label == "alex-todo" {
		return githubmcp.SearchPage{Items: f.todos}, nil
	}
	if sf.Label == "needs-account" {
		return githubmcp.SearchPage{}, nil
	}
	if after != "" {
		return githubmcp.SearchPage{Items: []githubmcp.Item{{Repo: "alexec/web", Number: 2, PR: sf.PRs, State: "open", Title: "Older"}}}, nil
	}
	return githubmcp.SearchPage{Next: "Y3Vyc29y", Items: []githubmcp.Item{
		{Repo: "alexec/agents", Number: 12, PR: sf.PRs, State: "merged", Title: "Forge reads", URL: "https://github.com/alexec/agents/pull/12",
			Author: "alexec", Labels: []string{"enhancement", "odd"}, LabelColors: map[string]string{"enhancement": "#a2eeef"},
			Assignees: []string{"alexec"}, Milestone: "0.16", UpdatedAt: "2026-11-01T10:00:00Z", Comments: 3,
			Draft: true, Checks: "passing", Review: "approved", Mergeable: "mergeable", AutoMerge: true},
	}}, nil
}

func (f *fakeForgeGitHub) ItemPage(_ context.Context, repo string, number int, before string) (githubmcp.ItemDetail, error) {
	f.mu.Lock()
	f.items++
	body, hasBody := f.bodies[number]
	state := f.states[number]
	author := f.authors[number]
	reviewers := f.reviewers[number]
	f.mu.Unlock()
	if hasBody {
		if state == "" {
			state = "open"
		}
		d := githubmcp.ItemDetail{Item: githubmcp.Item{Repo: repo, Number: number, PR: number == 12, State: state, Title: "Item", Author: author, UpdatedAt: "2026-11-01T10:00:00Z"},
			Body: body, Reviewers: reviewers}
		if author != "" {
			d.Head = fmt.Sprintf("h%d", number)
		}
		return d, nil
	}
	if number == 404 {
		return githubmcp.ItemDetail{}, &githubmcp.GitHubError{Kind: githubmcp.NotFound, Message: "not found on GitHub"}
	}
	return githubmcp.ItemDetail{
		Item: githubmcp.Item{Repo: repo, Number: number, PR: number == 12, State: "open", Title: "Forge reads", UpdatedAt: "2026-11-01T10:00:00Z"},
		Body: "The body.", Before: "b2xkZXI=",
		Thread:        []githubmcp.Comment{{Author: "coderabbitai", Body: "Looks fine.", At: "2026-11-01T10:05:00Z", URL: "u1", Bot: true}},
		CheckRuns:     []githubmcp.Check{{Name: "test", State: "failing", URL: "https://github.com/alexec/agents/actions/runs/1"}},
		ReviewThreads: 2, FilesChanged: 5, Head: "abc", MergeMethods: []string{"squash", "merge", "rebase"},
	}, nil
}

func (f *fakeForgeGitHub) asked() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.searches), f.items
}

// forgeDaemon is a daemon with three folders, two of them on one repo, and a GitHub connection
// as a fake GitHub.
func forgeDaemon(t *testing.T) (*Daemon, *conn, *fakeForgeGitHub, *connections.File) {
	t.Helper()
	personalHomeFor(t, t.TempDir())
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	file := &connections.File{Path: filepath.Join(t.TempDir(), ".agents-secrets", connections.FileName)}
	d.connStoreFor = func() (connections.Store, error) { return file, nil }
	gh := &fakeForgeGitHub{}
	d.newForgeGitHub = func(token string) forgeGitHub {
		if token != "ghu_secret" {
			t.Errorf("token %q", token)
		}
		return gh
	}
	for i, remote := range []string{"git@github.com:alexec/agents.git", "https://github.com/alexec/agents", "git@github.com:alexec/web.git"} {
		c.call(t, 100+i, "folders/add", map[string]any{"folder": "file://" + gitFolder(t, remote)})
	}
	must(t, file.Put(connections.Connection{Provider: connections.GitHub, Login: "alexec", Access: "ghu_secret",
		AccessExpiresAt: time.Now().Add(time.Hour), ConnectedAt: time.Now()}))
	return d, c, gh, file
}

// #3129: forge/pulls lists the pull requests of every repo the folders are on in one search,
// each repo once, in the one model; the next page goes on from the cursor; the same list again
// within forgeCacheFor asks GitHub nothing; and what a list read is in the lineage cache.
func TestForgePullsListsEveryRepoInOneSearch(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement")}), &list)
	searches, _ := gh.asked()
	if len(searches) != 1 || !strings.HasPrefix(searches[0], "alexec/agents,alexec/web is:pr is:open repo:alexec/agents repo:alexec/web label:\"enhancement\"") {
		t.Fatalf("searches: %q", searches)
	}
	if len(list.Items) != 1 || list.Cursor == nil || len(list.Errors) != 0 {
		t.Fatalf("list: %+v", list)
	}
	i := list.Items[0]
	if i.Node != (wire.LineageNode{Kind: "pr", Ref: "github:pr:alexec/agents#12"}) || i.State != "merged" || i.Title != "Forge reads" ||
		deref(i.Folder) == "" || deref(i.Author) != "alexec" || deref(i.Milestone) != "0.16" || i.Comments != 3 ||
		len(i.Assignees) != 1 || i.UpdatedAt.Time().UTC().Format(time.RFC3339) != "2026-11-01T10:00:00Z" {
		t.Fatalf("item: %+v", i)
	}
	if len(i.Labels) != 2 || deref(i.Labels[0].Color) != "#a2eeef" || i.Labels[1].Color != nil {
		t.Fatalf("labels: %+v", i.Labels)
	}
	if !*i.Draft || !*i.AutoMerge || *i.Checks != "passing" || *i.Review != "approved" || *i.Mergeable != "mergeable" {
		t.Fatalf("pull request fields: %+v", i)
	}
	if !slices.Contains(d.folderPaths(), *i.Folder) || d.folderRepo(*i.Folder) != (forgeRepo{"github", "alexec/agents"}) {
		t.Fatalf("folder %q is not on alexec/agents", *i.Folder)
	}

	mustUnmarshal(t, c.call(t, 2, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement")}), &list)
	if searches, _ = gh.asked(); len(searches) != 1 {
		t.Fatalf("the same list within a minute asked again: %q", searches)
	}

	var next wire.ForgeList
	mustUnmarshal(t, c.call(t, 3, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement"), Cursor: list.Cursor}), &next)
	if searches, _ = gh.asked(); len(searches) != 2 || !strings.HasSuffix(searches[1], "after=Y3Vyc29y") {
		t.Fatalf("next page: %q", searches)
	}
	if len(next.Items) != 1 || next.Items[0].Title != "Older" || next.Cursor != nil {
		t.Fatalf("next page: %+v", next)
	}

	d.resolveMu.Lock()
	e := d.resolveCache[i.Node]
	d.resolveMu.Unlock()
	if !e.ok || e.resolved.Title != "Forge reads" || deref(e.resolved.State) != "merged" || len(e.resolved.Labels) != 2 {
		t.Fatalf("lineage cache: %+v", e)
	}
}

// One folder's list is its repo's only; issues are is:issue and state all has no state.
func TestForgeIssuesOfOneFolder(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	var web string
	for _, f := range d.folderPaths() {
		if d.folderRepo(f).path == "alexec/web" {
			web = f
		}
	}
	c.call(t, 1, "forge/issues", wire.ForgeListRequest{Folder: &web, State: new("all"), Assignee: new("alexec"), Query: new("flaky test")})
	searches, _ := gh.asked()
	if len(searches) != 1 || !strings.HasPrefix(searches[0], "alexec/web is:issue repo:alexec/web assignee:alexec flaky test sort:updated-desc") {
		t.Fatalf("searches: %q", searches)
	}
}

// With no GitHub connection the list still answers, empty, and says why; nothing is kept, so
// the next ask after connecting reads GitHub.
func TestForgeListSaysGitHubIsNotConnected(t *testing.T) {
	t.Parallel()

	_, c, gh, file := forgeDaemon(t)
	must(t, file.Delete(connections.GitHub))
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/issues", wire.ForgeListRequest{}), &list)
	if len(list.Items) != 0 || len(list.Errors) != 1 || list.Errors[0].Forge != "github" || list.Errors[0].Message != githubmcp.NotConnected {
		t.Fatalf("list: %+v", list)
	}
	must(t, file.Put(connections.Connection{Provider: connections.GitHub, Access: "ghu_secret", ConnectedAt: time.Now()}))
	var connected wire.ForgeList
	mustUnmarshal(t, c.call(t, 2, "forge/issues", wire.ForgeListRequest{}), &connected)
	if searches, _ := gh.asked(); len(searches) != 1 || len(connected.Errors) != 0 || len(connected.Items) != 1 {
		t.Fatalf("after connecting: %q %+v", searches, connected)
	}
}

// What a list refuses: a limit over 100, a state it does not know, a cursor it did not give,
// a folder not on this machine.
func TestForgeListRefusals(t *testing.T) {
	t.Parallel()

	_, c, _, _ := forgeDaemon(t)
	for i, r := range []wire.ForgeListRequest{{Limit: new(int64(101))}, {Limit: new(int64(0))}, {State: new("merged")},
		{Cursor: new("not a cursor")}, {Folder: new("/no/such/folder")}} {
		if e := c.callError(t, i+1, "forge/pulls", r); e == nil || !strings.Contains(e.Message, "forge/pulls") {
			t.Fatalf("%+v: %v", r, e)
		}
	}
}

// #3129: forge/pull is one pull request with its body, a page of comments and its cursor, its
// checks, review threads and files; forge/issue on a pull request's number, an issue node to
// forge/pull, an item GitHub does not have, a forge it does not know and a Linear pull request
// are refused.
func TestForgePullReadsOne(t *testing.T) {
	t.Parallel()

	_, c, gh, _ := forgeDaemon(t)
	pr := wire.LineageNode{Kind: "pr", Ref: "github:pr:alexec/agents#12"}
	var p wire.ForgeItemDetail
	mustUnmarshal(t, c.call(t, 1, "forge/pull", wire.ForgeItemRequest{Node: pr}), &p)
	if p.Item.Node != pr || p.Body != "The body." || deref(p.Cursor) != "b2xkZXI=" || deref(p.Item.Folder) == "" {
		t.Fatalf("pull: %+v", p)
	}
	if len(p.Comments) != 1 || p.Comments[0].Author != "coderabbitai" || p.Comments[0].Bot == nil || !*p.Comments[0].Bot ||
		p.Comments[0].At == 0 || deref(p.Comments[0].URL) != "u1" {
		t.Fatalf("comments: %+v", p.Comments)
	}
	if len(p.Checks) != 1 || p.Checks[0].State != "failing" || *p.ReviewThreads != 2 || *p.FilesChanged != 5 {
		t.Fatalf("checks: %+v", p)
	}
	// #5804: the login the connection writes as, so a client knows which reviewer is the person.
	if deref(p.Viewer) != "alexec" {
		t.Fatalf("viewer: %v", p.Viewer)
	}
	c.call(t, 2, "forge/pull", wire.ForgeItemRequest{Node: pr})
	if _, items := gh.asked(); items != 1 {
		t.Fatalf("the same pull within a minute asked %d times", items)
	}
	for i, ask := range []struct {
		method string
		node   wire.LineageNode
	}{
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#12"}},
		{"forge/pull", wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#13"}},
		{"forge/pull", wire.LineageNode{Kind: "pr", Ref: "github:pr:alexec/agents#404"}},
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "bitbucket:ENG-4"}},
		{"forge/pull", wire.LineageNode{Kind: "pr", Ref: "linear:issue:eng#ENG-4"}},
	} {
		if e := c.callError(t, 10+i, ask.method, wire.ForgeItemRequest{Node: ask.node}); e == nil || !strings.Contains(e.Message, ask.method) {
			t.Fatalf("%s %s: %v", ask.method, ask.node.Ref, e)
		}
	}
}

// fakeForgeGitLab is GitLab's lists and item reads, and what each was asked.
type fakeForgeGitLab struct {
	mu       sync.Mutex
	searches []string
	items    []string
	// blocked are the numbers Blockers was asked about (#4242).
	blocked []string
	// parented are the numbers Parents was asked about (#4335).
	parented []string
	// epics, parents and blockers, when set, are what a list of label epic, Parents and
	// Blockers say instead (#7343).
	epics    []gitlabmcp.Item
	parents  map[int]gitlabmcp.Ref
	blockers map[int][]gitlabmcp.Ref
	// wrote are the writes asked for (#3130).
	wrote []string
}

func (f *fakeForgeGitLab) Search(_ context.Context, projects []string, sf gitlabmcp.SearchFilter, after string, first int) (gitlabmcp.SearchPage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, strings.Join(projects, ",")+" after="+after)
	if len(sf.Board.Labels) > 0 || sf.Board.Milestone != "" {
		f.searches[len(f.searches)-1] += " board=" + strings.Join(sf.Board.Labels, ",") + "@" + sf.Board.Milestone
	}
	if after != "" {
		return gitlabmcp.SearchPage{Items: []gitlabmcp.Item{}, Cursors: []string{}}, nil
	}
	if f.epics != nil && sf.Label == "epic" {
		return gitlabmcp.SearchPage{Items: f.epics, Cursors: []string{}}, nil
	}
	return gitlabmcp.SearchPage{Next: "gl-end", Cursors: []string{"gl-1", "gl-2"}, Items: []gitlabmcp.Item{
		{Project: "Group/App", Number: 4, MR: sf.MRs, State: "open", Title: "GitLab newest", UpdatedAt: "2026-11-01T11:00:00Z",
			Labels: []string{"bug"}, LabelColors: map[string]string{"bug": "#d9534f"}, Draft: true, Review: "review_required", Mergeable: "mergeable"},
		{Project: "Group/App", Number: 3, MR: sf.MRs, State: "open", Title: "GitLab oldest", UpdatedAt: "2026-11-01T07:00:00Z"},
	}}, nil
}

func (f *fakeForgeGitLab) ItemPage(_ context.Context, project string, number int, mr bool, before string) (gitlabmcp.ItemDetail, error) {
	f.mu.Lock()
	f.items = append(f.items, project)
	f.mu.Unlock()
	if number == 404 {
		return gitlabmcp.ItemDetail{}, &gitlabmcp.GitLabError{Kind: gitlabmcp.NotFound, Message: "not found on GitLab"}
	}
	return gitlabmcp.ItemDetail{Item: gitlabmcp.Item{Project: project, Number: number, MR: mr, State: "merged", Title: "A merge request",
		UpdatedAt: "2026-11-01T10:00:00Z"}, Body: "The body.", Before: "2",
		Thread:    []gitlabmcp.Comment{{Author: "kim", Body: "Fine.", At: "2026-11-01T10:05:00Z", URL: "u1"}},
		CheckRuns: []gitlabmcp.Check{{Name: "check: test", State: "passing"}}, ReviewThreads: 1, FilesChanged: 3, Head: "head4", Pipeline: 99}, nil
}

// GroupBoard is a group board's scope (#3282): board 5 of Group shows Team A's issues in 0.17.
func (f *fakeForgeGitLab) GroupBoard(_ context.Context, group string, id int) (gitlabmcp.BoardScope, error) {
	if group != "Group" || id != 5 {
		return gitlabmcp.BoardScope{}, &gitlabmcp.GitLabError{Kind: gitlabmcp.NotFound, Message: "no such board"}
	}
	return gitlabmcp.BoardScope{Labels: []string{"team-a"}, Milestone: "0.17"}, nil
}

// fakeForgeLinear is Linear's lists and item reads, and what each was asked.
type fakeForgeLinear struct {
	mu       sync.Mutex
	searches []string
	key      string
	// blocked are the identifiers Blockers was asked about (#4242).
	blocked []string
	// wrote are the writes asked for (#3130).
	wrote []string
}

func (f *fakeForgeLinear) Search(_ context.Context, teams []string, _ linearmcp.SearchFilter, after string, _ int) (linearmcp.SearchPage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, strings.Join(teams, ",")+" after="+after)
	return linearmcp.SearchPage{Cursors: []string{"ln-1"}, Items: []linearmcp.Item{
		{Identifier: "ENG-4", Team: "ENG", State: "open", Title: "Sync the billing export", UpdatedAt: "2026-11-01T09:00:00Z", Assignees: []string{"alex"}},
	}}, nil
}

func (f *fakeForgeLinear) ItemPage(_ context.Context, identifier, before string) (linearmcp.ItemDetail, error) {
	if identifier != "ENG-4" {
		return linearmcp.ItemDetail{}, &linearmcp.LinearError{Kind: linearmcp.NotFound, Message: "Linear issue " + identifier + " was not found"}
	}
	return linearmcp.ItemDetail{Item: linearmcp.Item{Identifier: identifier, Team: "ENG", State: "closed", Title: "Sync the billing export",
		UpdatedAt: "2026-11-01T09:00:00Z"}, Body: "Linear's body.",
		Thread: []linearmcp.Comment{{Author: "GitHub", Body: "Linked.", Bot: true}}}, nil
}

// allForgesDaemon is forgeDaemon with a GitLab folder on the connected gitlab.com, one on a
// GitLab it is not connected to, and Linear teams named by a folder's .agents/folder.json.
func allForgesDaemon(t *testing.T) (*Daemon, *conn, *fakeForgeGitHub, *fakeForgeGitLab, *fakeForgeLinear, *connections.File) {
	t.Helper()
	d, c, gh, file := forgeDaemon(t)
	gl, ln := &fakeForgeGitLab{}, &fakeForgeLinear{}
	d.newForgeGitLab = func(root, token string) forgeGitLab {
		if root != connections.GitLabCom || token != "gloas-secret" {
			t.Errorf("GitLab %q token %q", root, token)
		}
		return gl
	}
	d.newForgeLinear = func(key string) forgeLinear {
		ln.mu.Lock()
		ln.key = key
		ln.mu.Unlock()
		return ln
	}
	app := gitFolder(t, "git@gitlab.com:Group/App.git")
	must(t, os.MkdirAll(filepath.Join(app, ".agents"), 0o755))                                                                          //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(app, ".agents", "folder.json"), []byte(`{"linearTeams": ["eng", "not a team", "OPS"]}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	c.call(t, 200, "folders/add", map[string]any{"folder": "file://" + app})
	c.call(t, 201, "folders/add", map[string]any{"folder": "file://" + gitFolder(t, "git@gitlab.example.com:ops/tool.git")})
	must(t, file.Put(connections.Connection{Provider: connections.GitLab, Login: "kim", Access: "gloas-secret", URL: connections.GitLabCom,
		AccessExpiresAt: time.Now().Add(time.Hour), ConnectedAt: time.Now()}))
	must(t, file.Put(connections.Connection{Provider: connections.Linear, Login: "kim", Access: "lin_oauth", AccessExpiresAt: time.Now().Add(time.Hour),
		ConnectedAt: time.Now()}))
	return d, c, gh, gl, ln, file
}

// #3209: forge/issues reads GitHub, the projects on the connected GitLab (not one on another
// GitLab) and the folders' Linear teams, merges them by updatedAt, keeps limit, and each forge's
// cursor goes on after the last of its own kept; a forge whose list ended is not asked again.
func TestForgeIssuesMergesEveryForgeByTime(t *testing.T) {
	t.Parallel()

	_, c, gh, gl, ln, _ := allForgesDaemon(t)
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/issues", wire.ForgeListRequest{Limit: new(int64(3))}), &list)
	refs := make([]string, 0, len(list.Items))
	for _, i := range list.Items {
		refs = append(refs, i.Node.Ref)
	}
	// GitHub 10:00, GitLab 11:00 and 07:00, Linear 09:00: the newest three.
	if strings.Join(refs, " ") != "gitlab:issue:group/app#4 github:issue:alexec/agents#12 linear:issue:eng#ENG-4" || len(list.Errors) != 0 || list.Cursor == nil {
		t.Fatalf("list: %v %+v", refs, list.Errors)
	}
	if searches, _ := gh.asked(); len(searches) != 1 {
		t.Fatalf("GitHub: %q", searches)
	}
	if len(gl.searches) != 1 || gl.searches[0] != "Group/App after=" || len(ln.searches) != 1 || ln.searches[0] != "ENG,OPS after=" ||
		ln.key != "Bearer lin_oauth" {
		t.Fatalf("GitLab %q, Linear %q %q", gl.searches, ln.searches, ln.key)
	}
	g, l := list.Items[0], list.Items[2]
	if deref(g.Folder) == "" || len(g.Labels) != 1 || deref(g.Labels[0].Color) != "#d9534f" || g.Draft != nil {
		t.Fatalf("GitLab item: %+v", g)
	}
	if l.Node.Kind != "issue" || deref(l.Folder) != deref(g.Folder) || len(l.Assignees) != 1 {
		t.Fatalf("Linear item: %+v", l)
	}
	cursor, _ := cursorOf(list.Cursor)
	if cursor.At["github"] != "Y3Vyc29y" || cursor.At["gitlab"] != "gl-1" || cursor.At["linear"] != "" || !slices.Equal(cursor.Done, []string{"linear", "jira", "azureboards"}) {
		t.Fatalf("cursor: %+v", cursor)
	}

	var next wire.ForgeList
	mustUnmarshal(t, c.call(t, 2, "forge/issues", wire.ForgeListRequest{Limit: new(int64(3)), Cursor: list.Cursor}), &next)
	if len(ln.searches) != 1 || len(gl.searches) != 2 || gl.searches[1] != "Group/App after=gl-1" {
		t.Fatalf("next page: GitLab %q, Linear %q", gl.searches, ln.searches)
	}
	if len(next.Items) != 1 || next.Items[0].Title != "Older" || next.Cursor != nil {
		t.Fatalf("next page: %+v", next)
	}
}

// forge/pulls asks no Linear: it has no pull requests. A GitLab merge request is a ! node with
// a merge request's own fields.
func TestForgePullsHasNoLinear(t *testing.T) {
	t.Parallel()

	_, c, _, _, ln, _ := allForgesDaemon(t)
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/pulls", wire.ForgeListRequest{}), &list)
	if len(ln.searches) != 0 || len(list.Items) != 3 || list.Items[0].Node != (wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/app#4"}) ||
		!*list.Items[0].Draft || *list.Items[0].Review != "review_required" {
		t.Fatalf("pulls: %+v (Linear %q)", list.Items, ln.searches)
	}
}

// Without a GitLab connection a list says so for GitLab, and still lists the others.
func TestForgeListSaysGitLabIsNotConnected(t *testing.T) {
	t.Parallel()

	_, c, _, gl, _, file := allForgesDaemon(t)
	must(t, file.Delete(connections.GitLab))
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/issues", wire.ForgeListRequest{}), &list)
	if len(gl.searches) != 0 || len(list.Errors) != 1 || list.Errors[0].Forge != "gitlab" || list.Errors[0].Message != gitlabmcp.NotConnected ||
		len(list.Items) != 2 {
		t.Fatalf("list: %+v", list)
	}
}

// #3209: forge/pull reads a GitLab merge request in its project on the connected GitLab, and
// forge/issue a Linear issue, with the folder that names its team; ones the forge does not have,
// and a project on another GitLab, are refused.
func TestForgeReadsAGitLabAndALinearItem(t *testing.T) {
	t.Parallel()

	_, c, _, gl, _, _ := allForgesDaemon(t)
	mr := wire.LineageNode{Kind: "pr", Ref: "gitlab:mr:group/app#4"}
	var p wire.ForgeItemDetail
	mustUnmarshal(t, c.call(t, 1, "forge/pull", wire.ForgeItemRequest{Node: mr}), &p)
	if p.Item.Node != mr || p.Body != "The body." || deref(p.Cursor) != "2" || p.Item.State != "merged" || deref(p.Item.Folder) == "" ||
		len(p.Comments) != 1 || len(p.Checks) != 1 || *p.ReviewThreads != 1 || *p.FilesChanged != 3 {
		t.Fatalf("merge request: %+v", p)
	}
	if len(gl.items) != 1 || gl.items[0] != "Group/App" {
		t.Fatalf("GitLab asked: %q", gl.items)
	}

	var i wire.ForgeItemDetail
	mustUnmarshal(t, c.call(t, 2, "forge/issue", wire.ForgeItemRequest{Node: wire.LineageNode{Kind: "issue", Ref: "linear:issue:eng#ENG-4"}}), &i)
	if i.Body != "Linear's body." || i.Item.State != "closed" || deref(i.Item.Folder) != deref(p.Item.Folder) || len(i.Comments) != 1 ||
		i.Comments[0].Bot == nil || i.Checks != nil {
		t.Fatalf("Linear issue: %+v", i)
	}

	for n, ask := range []struct {
		method string
		node   wire.LineageNode
	}{
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:group/app#404"}},
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:ops/tool#1"}},
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:nobody/here#1"}},
		{"forge/issue", wire.LineageNode{Kind: "issue", Ref: "linear:issue:eng#ENG-404"}},
	} {
		if e := c.callError(t, 10+n, ask.method, wire.ForgeItemRequest{Node: ask.node}); e == nil || !strings.Contains(e.Message, ask.method) {
			t.Fatalf("%s %s: %v", ask.method, ask.node.Ref, e)
		}
	}
}

// #3311: with no folder naming linearTeams, forge/issues lists the whole Linear workspace (no
// teams), each issue acting from a folder here, as its forge/issue does; with no Linear
// connection it leaves Linear out, with no error.
func TestForgeIssuesListsTheLinearWorkspace(t *testing.T) {
	t.Parallel()

	d, c, _, file := forgeDaemon(t)
	ln := &fakeForgeLinear{}
	d.newForgeLinear = func(string) forgeLinear { return ln }
	var list wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/issues", wire.ForgeListRequest{}), &list)
	if len(ln.searches) != 0 || len(list.Errors) != 0 {
		t.Fatalf("no Linear: %q %+v", ln.searches, list.Errors)
	}

	must(t, file.Put(connections.Connection{Provider: connections.Linear, Login: "kim", Access: "lin_oauth", AccessExpiresAt: time.Now().Add(time.Hour),
		ConnectedAt: time.Now()}))
	mustUnmarshal(t, c.call(t, 2, "forge/issues", wire.ForgeListRequest{}), &list)
	if len(ln.searches) != 1 || ln.searches[0] != " after=" || len(list.Errors) != 0 {
		t.Fatalf("Linear asked %q, errors %+v", ln.searches, list.Errors)
	}
	var l wire.ForgeItem
	for _, i := range list.Items {
		if i.Node.Ref == "linear:issue:eng#ENG-4" {
			l = i
		}
	}
	if folders := d.folderPaths(); len(folders) == 0 || deref(l.Folder) != folders[0] {
		t.Fatalf("Linear item: %+v (folders %v)", l, d.folderPaths())
	}
	var i wire.ForgeItemDetail
	mustUnmarshal(t, c.call(t, 3, "forge/issue", wire.ForgeItemRequest{Node: wire.LineageNode{Kind: "issue", Ref: "linear:issue:eng#ENG-4"}}), &i)
	if deref(i.Item.Folder) != deref(l.Folder) || i.Start == nil {
		t.Fatalf("Linear issue: %+v", i)
	}

	mustUnmarshal(t, c.call(t, 4, "forge/pulls", wire.ForgeListRequest{}), &list)
	if len(ln.searches) != 1 {
		t.Fatalf("pulls asked Linear: %q", ln.searches)
	}
}

// mergeForgePages: a forge that failed is asked again from where it was, and with nothing else
// going on there is no next page.
func TestMergeForgePagesKeepsAFailedForgesPlace(t *testing.T) {
	t.Parallel()

	at := func(s string) wire.Date { return forgeDate(s) }
	pages := []forgePage{
		{forge: "github", items: []wire.ForgeItem{{UpdatedAt: at("2026-11-01T10:00:00Z")}}, cursors: []string{"g1"}},
		{forge: "gitlab", err: errors.New("GitLab: HTTP 500")},
	}
	items, next, more := mergeForgePages(pages, forgeCursor{At: map[string]string{"gitlab": "was"}}, 10)
	if len(items) != 1 || more || next.At["gitlab"] != "was" || !slices.Equal(next.Done, []string{"github"}) {
		t.Fatalf("%v %+v %v", items, next, more)
	}
}

// A cursor that an earlier daemon gave, with a field per forge, still reads (#4360), and one the
// map gives has the same keys.
func TestForgeCursorReadsAnEarlierDaemons(t *testing.T) {
	t.Parallel()

	was := base64.RawURLEncoding.EncodeToString([]byte(`{"github":"g1","azureboards":"b2","done":["jira"]}`))
	c, err := cursorOf(&was)
	if err != nil || c.At["github"] != "g1" || c.At["azureboards"] != "b2" || len(c.At) != 2 || !slices.Equal(c.Done, []string{"jira"}) {
		t.Fatalf("%+v %v", c, err)
	}
	c.set("github", "")
	b, _ := json.Marshal(c)
	if string(b) != `{"azureboards":"b2","done":["jira"]}` {
		t.Fatalf("%s", b)
	}
}

// A list's total (#4396): each forge's count from its first page, kept in the cursor, so a page
// after a forge is done still counts it; a forge with no count counts its items when its first
// page is its last, and the list has no total while a forge has none.
func TestListTotalsKeepEachForgesFirstCount(t *testing.T) {
	t.Parallel()

	item := wire.ForgeItem{UpdatedAt: forgeDate("2026-11-01T10:00:00Z")}
	pages := []forgePage{
		{forge: "github", items: []wire.ForgeItem{item}, next: "g1", total: new(57)},
		{forge: "linear", items: []wire.ForgeItem{item, item}},
		{forge: "forgejo", items: []wire.ForgeItem{item}, next: "f1"},
		{forge: "jira", err: errors.New("Jira: HTTP 500")},
	}
	totals := listTotals(forgeCursor{}, pages)
	if !maps.Equal(totals, map[string]int{"github": 57, "linear": 2}) {
		t.Fatalf("first page: %v", totals)
	}
	if n, ok := listTotal([]string{"github", "linear"}, totals); !ok || n != 59 {
		t.Fatalf("total %d %v", n, ok)
	}
	if _, ok := listTotal([]string{"github", "linear", "forgejo"}, totals); ok {
		t.Fatal("a forge with no count gave a total")
	}
	// A later page keeps the first page's count, and counts a forge that failed then.
	from := forgeCursor{At: map[string]string{"github": "g1"}, Done: []string{"linear"}, Totals: totals}
	later := listTotals(from, []forgePage{
		{forge: "github", items: []wire.ForgeItem{item}, total: new(58)},
		{forge: "jira", items: []wire.ForgeItem{item}, total: new(3)},
	})
	if !maps.Equal(later, map[string]int{"github": 57, "linear": 2, "jira": 3}) || len(from.Totals) != 2 {
		t.Fatalf("later page: %v, from %v", later, from.Totals)
	}
	// The cursor carries them.
	c := forgeCursor{At: map[string]string{"github": "g2"}, Totals: later}
	back, err := cursorOf(c.text())
	if err != nil || !maps.Equal(back.Totals, later) || back.At["github"] != "g2" {
		t.Fatalf("%+v %v", back, err)
	}
}

// A label's colour reaches the wire as #rrggbb whatever form the forge gives it in (#4362).
func TestForgeLabelColor(t *testing.T) {
	t.Parallel()

	//nolint:gocritic // mapKey: " a2eeef " has spaces on purpose: the parse trims them.
	for in, want := range map[string]string{
		"#d73a4a": "#d73a4a", "D73A4A": "#d73a4a", "#A2EEEF": "#a2eeef", " a2eeef ": "#a2eeef",
		"": "", "red": "", "#fff": "", "#d73a4a00": "", "zzzzzz": "",
	} {
		if got := forgeLabelColor(in); got != want {
			t.Errorf("forgeLabelColor(%q) = %q, want %q", in, got, want)
		}
	}
	if l := forgeLabelsOf([]string{"bug", "odd"}, map[string]string{"bug": "D73A4A", "odd": "red"}); deref(l[0].Color) != "#d73a4a" || l[1].Color != nil {
		t.Errorf("forgeLabelsOf: %+v", l)
	}
}

// #6642: a kept list keeps the time of its read, and a Refresh (fresh) reads the forge again, not the kept answer.
func TestForgeListFreshReadsAgainAndKeepsItsReadTime(t *testing.T) {
	t.Parallel()

	_, c, gh, _ := forgeDaemon(t)
	var first, kept, fresh wire.ForgeList
	mustUnmarshal(t, c.call(t, 1, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement")}), &first)
	if first.ReadAt == nil {
		t.Fatalf("no readAt: %+v", first)
	}
	mustUnmarshal(t, c.call(t, 2, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement")}), &kept)
	if searches, _ := gh.asked(); len(searches) != 1 {
		t.Fatalf("the same list within a minute asked again: %q", searches)
	}
	if kept.ReadAt == nil || !kept.ReadAt.Time().Equal(first.ReadAt.Time()) {
		t.Fatalf("the kept answer's readAt %v is not its read's %v", kept.ReadAt, first.ReadAt)
	}
	mustUnmarshal(t, c.call(t, 3, "forge/pulls", wire.ForgeListRequest{Label: new("enhancement"), Fresh: new(true)}), &fresh)
	if searches, _ := gh.asked(); len(searches) != 2 {
		t.Fatalf("a fresh list did not read the forge: %q", searches)
	}
	if fresh.ReadAt == nil || fresh.ReadAt.Time().Before(first.ReadAt.Time()) || len(fresh.Items) != 1 {
		t.Fatalf("fresh: %+v", fresh)
	}
}

// #9433: a list asked for a project searches only the repos of its folders, so a project's
// window gets its own items and total; a project with no folder here lists nothing and asks
// GitHub nothing.
func TestForgeListOfAProjectSearchesOnlyItsRepos(t *testing.T) {
	t.Parallel()

	d, c, gh, _ := forgeDaemon(t)
	shop, other := wire.NewProjectID(), wire.NewProjectID()
	for _, f := range d.folderPaths() {
		project := other
		if d.folderRepo(f) == (forgeRepo{"github", "alexec/agents"}) {
			project = shop
		}
		must(t, setFolderConfig(f, "project", project))
	}
	for i, tc := range []struct{ project, repos string }{
		{shop, "alexec/agents is:issue"},
		{other, "alexec/web is:issue"},
	} {
		before, _ := gh.asked()
		var list wire.ForgeList
		mustUnmarshal(t, c.call(t, 1+i, "forge/issues", wire.ForgeListRequest{Project: new(tc.project)}), &list)
		searches, _ := gh.asked()
		if len(searches) != len(before)+1 || !strings.HasPrefix(searches[len(searches)-1], tc.repos) {
			t.Fatalf("project %s searched %q, want one search of %q", tc.project, searches[len(before):], tc.repos)
		}
	}
	before, _ := gh.asked()
	var none wire.ForgeList
	mustUnmarshal(t, c.call(t, 9, "forge/issues", wire.ForgeListRequest{Project: new(wire.NewProjectID())}), &none)
	if searches, _ := gh.asked(); len(none.Items) != 0 || len(searches) != len(before) {
		t.Fatalf("a project with no folder here listed %+v after %q", none, searches[len(before):])
	}
}
