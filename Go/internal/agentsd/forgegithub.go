package agentsd

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/repoalias"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// githubForge is GitHub on the forge interface (#4329, #4352): the host's GitHub connection
// through the github connector's own client (forgeGitHub). GitHub's other methods (deploys,
// tags, the timeline, CI settings, a new repository, a request's answer) stay on forgeGitHub,
// which the rest of the daemon still asks with d.forgeGitHub. GitHub does every operation, so it
// embeds no forgeNone.
type githubForge struct {
	d      *Daemon
	scoped forgeGitHub
}

func (g githubForge) client() (forgeGitHub, error) {
	if g.scoped != nil {
		return g.scoped, nil
	}
	return g.d.forgeGitHub()
}

func (githubForge) Name() string { return "github" }

func (githubForge) Images() forgeImageHost { return githubImages{} }

func (githubForge) Caps() forgeCaps {
	return forgeCaps{
		Issues: true, PRs: true,
		Priority: true, Hold: true,
		Issue: forgeActions{Comment: true, Label: true, Assign: true, Close: true, Reopen: true, CloseNotPlanned: true},
		PR: forgeActions{Comment: true, Label: true, Assign: true, Close: true, Reopen: true, Merge: true, AutoMerge: true, Approve: true,
			RequestChanges: true, Rerun: true, Log: true, Diff: true, CancelAutoMerge: true, Ready: true},
		// GitHub's search gives the first 1,000 results of a query, and no more (#6349).
		SearchMost:  1000,
		LabelColors: true,
		Avatars:     true,
		StateReason: true,
		CreatedAt:   true, ClosedAt: true, Children: true, LinkedPulls: true, Events: true,
		Branches: true, MergedBy: true, MergeCommit: true, Size: true, Reviewers: true, Closes: true, CheckTimes: true,
		CommentCount: "exact",
		Releases:     true,
		Total:        true,
		Plan:         true, BlockedBy: true, AddChild: true,
		Reasons: map[string]string{
			actionTransition:      "only a Jira issue or an Azure Boards work item moves by a transition",
			actionCloseNotPlanned: githubPRNoReason,
		},
	}
}

// githubPRNoReason is why a pull request does not close as not planned: GitHub keeps a reason
// only for an issue.
const githubPRNoReason = "a pull request closes with no reason; only an issue closes as not planned"

// Owns is github:owner/repo#12, an issue or a pull request.
func (githubForge) Owns(node wire.LineageNode) (forgeRef, bool) {
	if node.Kind != lineage.KindIssue && node.Kind != lineage.KindPR {
		return forgeRef{}, false
	}
	repo, number, ok := nodeOfRepo(node)
	if !ok || repo.forge != "github" {
		return forgeRef{}, false
	}
	return forgeRef{Node: node, Repo: repo.path, Number: number}, true
}

// githubScope is the repos a list searches, each with a folder to act from.
type githubScope struct {
	repos    []string
	folderOf map[string]string
}

func (s githubScope) Key() []any  { return []any{s.repos} }
func (s githubScope) Empty() bool { return len(s.repos) == 0 }

func (g githubForge) Sources(_ context.Context, folders []string, _ bool) (forgeScope, error) {
	return g.scopeOf(folders), nil
}

// scopeOf is the GitHub repos the folders are on, each once, with the first folder on each.
// A repo that moved is named as it is now: GitHub's search does not follow a move, and
// answers 422 for the old name (#5335).
func (g githubForge) scopeOf(folders []string) githubScope {
	s := githubScope{folderOf: map[string]string{}}
	for _, f := range folders {
		repo := g.d.folderRepo(f)
		if repo.forge != "github" || repo.path == "" {
			continue
		}
		name := repoalias.Topic("github", repo.path)
		if _, seen := s.folderOf[name]; seen {
			continue
		}
		s.folderOf[name] = f
		s.repos = append(s.repos, name)
	}
	slices.Sort(s.repos)
	return s
}

// List is one search for every repo, so a list costs one GitHub call however many folders there
// are. A board's list is of its GitHub project.
func (g githubForge) List(ctx context.Context, scope forgeScope, f forgeFilter, cursor string, limit int) (forgePage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	s, _ := scope.(githubScope)
	gh, err := g.client()
	if err != nil {
		return forgePage{}, err
	}
	sf := githubmcp.SearchFilter{PRs: f.PRs, State: f.State, Label: f.Label, Assignee: f.Assignee, Query: f.Query, Feature: f.Feature,
		Reviewer: f.Reviewer, UpdatedSince: f.since(), UpdatedBefore: f.before(), Sort: f.Sort}
	if f.Board != nil {
		sf.Project = f.Board.project
	}
	page, err := gh.Search(ctx, s.repos, sf, cursor, limit)
	var p forgePage
	for index := range page.Items {
		i := &page.Items[index]
		p.items = append(p.items, forgeItemOf(i, s.folderOf[strings.ToLower(i.Repo)]))
	}
	p.cursors, p.next, p.total = page.Cursors, page.Next, page.Total
	return p, err
}

// idPage reads item numbers from one repository and makes Lineage nodes from them.
func (g githubForge) idPage(ctx context.Context, scope forgeScope, f *forgeFilter, cursor string, limit int) (forgePage, bool, error) {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return forgePage{}, true, err
	}
	reader, ok := gh.(interface {
		ItemNumbers(context.Context, string, bool, string, string, int) ([]int, string, error)
	})
	if !ok {
		return forgePage{}, false, nil
	}
	if !f.UpdatedBefore.IsZero() {
		return forgePage{}, true, errors.New("GitHub inventory cursor uses a date window; start again")
	}
	s := scope.(githubScope)
	repo := forgeRepo{"github", strings.ToLower(s.repos[0])}
	numbers, next, err := reader.ItemNumbers(ctx, repo.path, f.PRs, f.State, cursor, limit)
	p := forgePage{next: next}
	nodeOf := repo.issue
	if f.PRs {
		nodeOf = repo.pr
	}
	for _, n := range numbers {
		p.items = append(p.items, wire.ForgeItem{Node: nodeOf(n)})
	}
	return p, true, err
}

// githubNotFound is err as a method's answer: an item GitHub does not have is Invalid.
func githubNotFound(method string, err error) error {
	var ge *githubmcp.GitHubError
	if errors.As(err, &ge) && ge.Kind == githubmcp.NotFound {
		return Invalid("%s: %v", method, err)
	}
	return err
}

func (g githubForge) Item(ctx context.Context, r forgeRef, cursor string) (wire.ForgeItemDetail, error) {
	method := itemMethod(r.Node.Kind)
	gh, err := g.client()
	if err != nil {
		return wire.ForgeItemDetail{}, err
	}
	p, err := gh.ItemPage(ctx, r.Repo, r.Number, cursor)
	if err != nil {
		return wire.ForgeItemDetail{}, githubNotFound(method, err)
	}
	if p.PR != r.pr() {
		return wire.ForgeItemDetail{}, Invalid("%s: %s#%d is not %s", method, r.Repo, r.Number,
			map[string]string{lineage.KindIssue: "an issue", lineage.KindPR: "a pull request"}[r.Node.Kind])
	}
	out := wire.ForgeItemDetail{Item: forgeItemOf(&p.Item, g.d.repoFolder(forgeRepo{"github", r.Repo})), Body: p.Body, Comments: []wire.ForgeComment{}}
	for _, c := range p.Thread {
		out.Comments = append(out.Comments, forgeCommentOf(c.Author, c.Avatar, c.Body, c.At, c.URL, c.Bot))
	}
	out.Cursor = optional(p.Before)
	if p.PR {
		out.Checks = []wire.ForgeCheck{}
		for _, c := range p.CheckRuns {
			out.Checks = append(out.Checks, wire.ForgeCheck{Name: c.Name, State: c.State, URL: optional(c.URL),
				StartedAt: forgeDateOptional(c.StartedAt), FinishedAt: forgeDateOptional(c.FinishedAt)})
		}
		out.ReviewThreads, out.FilesChanged = new(int64(p.ReviewThreads)), new(int64(p.FilesChanged))
		out.Additions, out.Deletions, out.Commits = new(int64(p.Additions)), new(int64(p.Deletions)), new(int64(p.Commits))
		out.Closes = githubLinkedOf(p.Closes)
		out.Reviewers = []wire.ForgeReviewer{}
		for _, r := range p.Reviewers {
			out.Reviewers = append(out.Reviewers, wire.ForgeReviewer{Login: r.Login, Avatar: optional(r.Avatar), State: wire.ForgeReviewerState(r.State)})
		}
		out.Head, out.MergeMethods = optional(p.Head), mergeMethodsOf(p.MergeMethods)
	} else {
		if p.PriorityField {
			if reader, ok := gh.(interface {
				PriorityOptions(context.Context, string, int) (map[string]string, error)
			}); ok {
				if names, err := reader.PriorityOptions(ctx, r.Repo, r.Number); err == nil && names != nil {
					out.PriorityOptions = priorityChoices(names)
				}
			}
		}
		out.Start = githubStart(&out.Item)
		out.Children, out.LinkedPulls = githubLinkedOf(p.Children), githubLinkedOf(p.LinkedPulls)
		out.Events = []wire.ForgeEvent{}
		for i := range p.Events {
			e := &p.Events[i]
			ev := forgeEventOf(e.Kind, e.Actor, e.At, e.Assignee, e.Label, e.LabelColor)
			if e.SourceRepo != "" {
				repo := forgeRepo{"github", strings.ToLower(e.SourceRepo)}
				ev.Source = new(map[bool]wire.LineageNode{false: repo.issue(e.SourceNumber), true: repo.pr(e.SourceNumber)}[e.SourcePR])
			}
			out.Events = append(out.Events, ev)
		}
	}
	return out, nil
}

// githubLinkedOf are an issue's sub-issues or closing pull requests in the one model (#4373).
func githubLinkedOf(ls []githubmcp.Linked) []wire.ForgeLinked {
	out := make([]wire.ForgeLinked, 0, len(ls))
	for _, l := range ls {
		repo := forgeRepo{"github", strings.ToLower(l.Repo)}
		node := repo.issue(l.Number)
		if l.PR {
			node = repo.pr(l.Number)
		}
		out = append(out, wire.ForgeLinked{Node: node, Title: l.Title, State: l.State, URL: optional(l.URL)})
	}
	return out
}

// Labels are the repo's labels, with their colours.
func (g githubForge) Labels(ctx context.Context, r forgeRef) ([]wire.ForgeLabel, error) {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return nil, err
	}
	names, colors, err := gh.RepoLabels(ctx, r.Repo)
	if err != nil {
		return nil, err
	}
	return forgeLabelsOf(names, colors), nil
}

// Plan is the epic's sub-issues, each blocked by the issues its dependencies say.
func (g githubForge) Plan(ctx context.Context, r forgeRef) (forgePlanAnswer, error) {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return forgePlanAnswer{}, err
	}
	p, err := gh.Plan(ctx, r.Repo, r.Number)
	if err != nil {
		return forgePlanAnswer{}, githubNotFound("forge/plan", err)
	}
	out := forgePlanAnswer{epic: forgeItemOf(&p.Epic, g.d.repoFolder(forgeRepo{"github", r.Repo}))}
	for index := range p.Children {
		c := &p.Children[index]
		child := forgeRepo{"github", strings.ToLower(c.Repo)}
		pc := planChild{item: forgeItemOf(&c.Item, g.d.repoFolder(child))}
		for _, b := range c.BlockedBy {
			pc.blockedBy = append(pc.blockedBy, planRef{node: forgeRepo{"github", strings.ToLower(b.Repo)}.issue(b.Number), open: b.Open})
		}
		out.children = append(out.children, pc)
	}
	return out, nil
}

// Blockers is one read for each repo the children are on (the epic's own, as a rule), and for
// each chunk of githubmcp.BlockersMost children there.
func (g githubForge) Blockers(ctx context.Context, children []forgeRef) (map[forgeRef][]planRef, error) {
	if len(children) == 0 {
		return nil, nil
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return nil, err
	}
	out := map[forgeRef][]planRef{}
	byRepo := map[string][]forgeRef{}
	var repos []string
	for _, c := range children {
		if _, seen := byRepo[c.Repo]; !seen {
			repos = append(repos, c.Repo)
		}
		byRepo[c.Repo] = append(byRepo[c.Repo], c)
	}
	for _, repo := range repos {
		// One read keeps githubmcp.BlockersMost numbers, so more are read a chunk at a time (#9474).
		for left := byRepo[repo]; len(left) > 0; {
			chunk := left[:min(len(left), githubmcp.BlockersMost)]
			left = left[len(chunk):]
			numbers := make([]int, len(chunk))
			for n, c := range chunk {
				numbers[n] = c.Number
			}
			by, err := gh.Blockers(ctx, repo, numbers)
			if err != nil {
				return nil, err
			}
			for _, c := range chunk {
				for _, b := range by[c.Number] {
					out[c] = append(out[c], planRef{node: forgeRepo{"github", strings.ToLower(b.Repo)}.issue(b.Number), open: b.Open})
				}
			}
		}
	}
	return out, nil
}

func (g githubForge) Diff(ctx context.Context, r forgeRef) (wire.ForgeDiff, error) {
	if !r.pr() {
		return wire.ForgeDiff{}, cannot(actionDiff)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDiff{}, err
	}
	out, err := gh.PRDiff(ctx, r.Repo, r.Number, "")
	if err != nil {
		return wire.ForgeDiff{}, err
	}
	return diffOf(out)
}

// failedRuns reads the pull request now, not from the cache: its head may have moved.
func (g githubForge) failedRuns(ctx context.Context, gh forgeGitHub, r forgeRef, only string) ([]int, error) {
	p, err := gh.ItemPage(ctx, r.Repo, r.Number, "")
	if err != nil {
		return nil, err
	}
	var checks []forgeCheckLink
	for _, c := range p.CheckRuns {
		checks = append(checks, forgeCheckLink{c.Name, c.State, c.URL})
	}
	return failedRuns(checks, only), nil
}

// Log is the failed jobs' logs of the failing checks' Actions runs, or of the one check named.
func (g githubForge) Log(ctx context.Context, r forgeRef, check string) (wire.ForgeLog, error) {
	if !r.pr() {
		return wire.ForgeLog{}, cannot(actionLog)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeLog{}, err
	}
	runs, err := g.failedRuns(ctx, gh, r, check)
	if err != nil {
		return wire.ForgeLog{}, err
	}
	if len(runs) == 0 {
		return wire.ForgeLog{Text: "No failed Actions run."}, nil
	}
	var parts []string
	for _, run := range runs {
		text, err := gh.FailedLog(ctx, r.Repo, run, check)
		if err != nil {
			return wire.ForgeLog{}, err
		}
		parts = append(parts, text)
	}
	return wire.ForgeLog{Text: strings.Join(parts, "\n\n")}, nil
}

func (g githubForge) Comment(ctx context.Context, r forgeRef, body string) (wire.ForgeDone, error) {
	gh, err := g.client()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	out, err := gh.CommentOnPR(ctx, r.Repo, r.Number, body)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	url, _ := out["url"].(string)
	return wire.ForgeDone{URL: optional(url)}, nil
}

func (g githubForge) SetLabels(ctx context.Context, r forgeRef, add, remove []string) error {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.SetLabels(ctx, r.Repo, r.Number, add, remove)
}

func (g githubForge) SetAssignees(ctx context.Context, r forgeRef, add, remove []string) error {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	if len(add) > 0 {
		if err := gh.Assign(ctx, r.Repo, r.Number, add); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		return gh.Unassign(ctx, r.Repo, r.Number, remove)
	}
	return nil
}

func (g githubForge) SetState(ctx context.Context, r forgeRef, closed bool, transition string) error {
	if transition != "" {
		return cannot(actionTransition)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.SetState(ctx, r.Repo, r.Number, closed)
}

func (g githubForge) CloseNotPlanned(ctx context.Context, r forgeRef) error {
	if r.pr() {
		return cannot(actionCloseNotPlanned)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.CloseAs(ctx, r.Repo, r.Number, string(wire.ForgeCloseReasonNotPlanned))
}

// Merge merges at sha by method, or by the repo's default when none is said.
func (g githubForge) Merge(ctx context.Context, r forgeRef, sha, method string, auto bool) (wire.ForgeDone, error) {
	if !r.pr() {
		return wire.ForgeDone{}, cannot(actionMerge)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	if method == "" {
		p, err := gh.ItemPage(ctx, r.Repo, r.Number, "")
		if err != nil {
			return wire.ForgeDone{}, err
		}
		if len(p.MergeMethods) == 0 {
			return wire.ForgeDone{}, Invalid("forge/merge: %s allows no merge method", r.Repo)
		}
		method = p.MergeMethods[0]
	}
	out, err := gh.MergeBy(ctx, r.Repo, r.Number, sha, method, auto)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	url, _ := out["url"].(string)
	return wire.ForgeDone{URL: optional(url), Auto: optionalTrue(auto)}, nil
}

func (g githubForge) CancelAutoMerge(ctx context.Context, r forgeRef) error {
	if !r.pr() {
		return cannot(actionCancelAuto)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.DisableAutoMerge(ctx, r.Repo, r.Number)
}

func (g githubForge) Ready(ctx context.Context, r forgeRef) error {
	if !r.pr() {
		return cannot(actionReady)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.MarkReady(ctx, r.Repo, r.Number)
}

func (g githubForge) Approve(ctx context.Context, r forgeRef, sha string) (wire.ForgeDone, error) {
	if !r.pr() {
		return wire.ForgeDone{}, cannot(actionApprove)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	out, err := gh.ReviewPR(ctx, r.Repo, r.Number, sha, true, "")
	if err != nil {
		return wire.ForgeDone{}, err
	}
	url, _ := out["url"].(string)
	return wire.ForgeDone{URL: optional(url)}, nil
}

// RequestChanges asks for changes at the head the page shows, with body as the review text.
func (g githubForge) RequestChanges(ctx context.Context, r forgeRef, sha, body string) (wire.ForgeDone, error) {
	if !r.pr() {
		return wire.ForgeDone{}, cannot(actionRequestChanges)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	out, err := gh.ReviewPR(ctx, r.Repo, r.Number, sha, false, body)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	url, _ := out["url"].(string)
	return wire.ForgeDone{URL: optional(url)}, nil
}

// Rerun reruns the failed jobs of the failing checks' Actions runs.
func (g githubForge) Rerun(ctx context.Context, r forgeRef) (wire.ForgeDone, error) {
	if !r.pr() {
		return wire.ForgeDone{}, cannot(actionRerun)
	}
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	runs, err := g.failedRuns(ctx, gh, r, "")
	if err != nil {
		return wire.ForgeDone{}, err
	}
	if len(runs) == 0 {
		return wire.ForgeDone{}, Invalid("forge/rerun: %s has no failed Actions run to rerun", r.Node.Ref)
	}
	var url string
	for _, run := range runs {
		out, err := gh.RerunFailed(ctx, r.Repo, run)
		if err != nil {
			return wire.ForgeDone{}, err
		}
		url, _ = out["url"].(string)
	}
	return wire.ForgeDone{URL: optional(url), Reran: new(int64(len(runs)))}, nil
}

// AddChild makes a new issue in the epic's repo and makes it a sub-issue, or makes the issue
// that child.Issue names (#12, owner/repo#12 or its URL) one.
func (g githubForge) AddChild(ctx context.Context, epic forgeRef, child forgeChild) (wire.ForgeDone, error) {
	const method = "forge/add-child"
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	if child.Issue == "" {
		n, url, err := gh.CreateIssue(ctx, epic.Repo, child.Title, "", child.Labels)
		if err == nil {
			err = gh.AddSubIssue(ctx, epic.Repo, epic.Number, epic.Repo, n)
		}
		return wire.ForgeDone{URL: optional(url)}, err
	}
	m := githubIssueRef.FindStringSubmatch(child.Issue)
	if m == nil {
		return wire.ForgeDone{}, Invalid("%s: %q is not a GitHub issue: give #12, owner/repo#12 or its URL", method, child.Issue)
	}
	repo := strings.ToLower(m[1] + m[2])
	if repo == "" {
		repo = epic.Repo
	}
	n, _ := strconv.Atoi(m[3])
	if (forgeRepo{"github", repo}).issue(n) == epic.Node {
		return wire.ForgeDone{}, Invalid("%s: an epic is not its own child", method)
	}
	return wire.ForgeDone{}, gh.AddSubIssue(ctx, epic.Repo, epic.Number, repo, n)
}

func (g githubForge) SetBlockedBy(ctx context.Context, r, blocker forgeRef, blocked bool) error {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	return gh.SetBlockedBy(ctx, r.Repo, r.Number, blocker.Repo, blocker.Number, blocked)
}

// githubStart is the new-agent form for a GitHub issue (Start Agent), as the GitHub issues view
// fills it (#834): the prompt names the issue and how to read it, and the session is labelled with it.
func githubStart(i *wire.ForgeItem) *wire.ForgeStart {
	repo, n, ok := nodeOfRepo(i.Node)
	if !ok {
		return nil
	}
	on := " --repo " + repo.path
	return numberedStart(fmt.Sprintf("#%d: %s\n\nWork on this GitHub issue (`gh issue view %d%s`).\n\n"+
		"First assign it to yourself: `gh issue edit %d%s --add-assignee @me`.", n, i.Title, n, on, n, on), n, i.Title)
}

// SetPriority writes the repo's Priority issue field where it has one (#6091), else the labels.
func (g githubForge) SetPriority(ctx context.Context, r forgeRef, priority string) error {
	gh, err := g.d.forgeGitHub()
	if err != nil {
		return err
	}
	if has, err := gh.SetPriorityField(ctx, r.Repo, r.Number, priority); has || err != nil {
		return err
	}
	if priority == "" {
		return labelPriority(ctx, g, r, priority)
	}
	// The add's answer has the labels, so no read before it (#6644): one request, and one
	// more for each old priority label it takes off.
	have, err := gh.AddLabels(ctx, r.Repo, r.Number, []string{"priority:" + priority})
	if err != nil {
		return err
	}
	_, remove := priorityLabelEdit(have, priority)
	return setLabelsIf(ctx, g, r, nil, remove)
}

// SetHold is the label on hold: GitHub has no hold field (#6091).
func (g githubForge) SetHold(ctx context.Context, r forgeRef, on bool) error {
	return labelHold(ctx, g, r, on)
}

type gitHubPlatformSetup struct {
	organisation string
	hook         string
	expiresAt    time.Time
}

func (d *Daemon) registerGitHubPlatformTools() {
	On(d, wire.CallConnectionsGithubPlatformStart, func(ctx context.Context, _ *Client, req wire.GitHubPlatformCreate) (wire.ConnectionBotStart, error) {
		return d.startGitHubPlatform(ctx, req)
	})
	On(d, wire.CallConnectionsGithubPlatformComplete, func(ctx context.Context, _ *Client, req wire.ConnectionBotCompleteRequest) (wire.GitHubPlatformApp, error) {
		return d.completeGitHubPlatform(ctx, req)
	})
	On(d, wire.CallConnectionsGithubPlatformInstall, func(ctx context.Context, _ *Client, req wire.GitHubPlatformInstall) (wire.GitHubPlatformRoute, error) {
		return d.installGitHubPlatform(ctx, req)
	})
	On(d, wire.CallConnectionsGithubPlatformStatus, func(ctx context.Context, _ *Client, req wire.GitHubPlatformInstall) (wire.GitHubPlatformStatus, error) {
		return d.gitHubPlatformStatus(ctx, req)
	})
}

func (d *Daemon) gitHubPlatformStatus(ctx context.Context, req wire.GitHubPlatformInstall) (wire.GitHubPlatformStatus, error) {
	var status wire.GitHubPlatformStatus
	if !wire.ValidProjectID(req.ProjectId) || len(d.foldersInProject(req.ProjectId)) == 0 {
		return status, invalid("This machine has no folder in the selected project.")
	}
	store, err := d.connectionStore()
	if err != nil {
		return status, err
	}
	credential, found, err := store.Get(connections.GitHubPlatform)
	if err != nil || !found {
		return status, err
	}
	bot := connections.Bot{Slug: credential.Login}
	status.InstallUrl = new(bot.InstallURL())
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsGithubPlatform1) {
		return status, nil
	}
	_, _, _, repository, err := d.botClient().PlatformGitHubRepository(ctx, &credential, req.Repository)
	if err != nil {
		return status, nil //nolint:nilerr // keep installation instructions when verification cannot complete
	}
	raw, err := (*ask)(ctx, wire.CallConnectorsGithubPlatformAccess.Name, wire.GitHubPlatformAccess{
		ProjectId: req.ProjectId, Hook: credential.URL, Repository: repository,
	})
	var route wire.GitHubPlatformRoute
	if err == nil && json.Unmarshal(raw, &route) == nil && route.TopicId != "" {
		status.TopicId = &route.TopicId
	}
	return status, nil
}

func (d *Daemon) startGitHubPlatform(ctx context.Context, req wire.GitHubPlatformCreate) (wire.ConnectionBotStart, error) {
	var result wire.ConnectionBotStart
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsGithubPlatform1) {
		return result, invalid("This machine needs a control plane with platform connector setup.")
	}
	store, err := d.connectionStore()
	if err != nil {
		return result, err
	}
	if _, found, err := store.Get(connections.GitHubPlatform); err != nil {
		return result, err
	} else if found {
		return result, invalid("This machine already has a GitHub App. Install or verify that App.")
	}
	origin, err := connections.CleanOrigin(req.Origin)
	if err != nil && req.Origin != "" {
		return result, invalid("The GitHub App setup did not come from a recognised page.")
	}
	raw, err := (*ask)(ctx, wire.CallConnectorsGithubPlatformPrepare.Name, wire.Empty{})
	if err != nil {
		return result, err
	}
	var setup wire.GitHubPlatformSetup
	if err := json.Unmarshal(raw, &setup); err != nil || setup.Hook == "" {
		return result, invalid("The control plane did not return a GitHub webhook address.")
	}
	start, err := connections.NewPlatformGitHubStart(req.Organisation, origin, setup.WebhookUrl)
	if err != nil {
		return result, invalid("The GitHub App setup could not start: " + err.Error() + ".")
	}
	now := time.Now()
	expires := now.Add(botSetupLimit)
	d.botMu.Lock()
	defer d.botMu.Unlock()
	if d.platformGitHubSetups == nil {
		d.platformGitHubSetups = make(map[string]gitHubPlatformSetup)
	}
	for state, pending := range d.platformGitHubSetups {
		if !now.Before(pending.expiresAt) {
			delete(d.platformGitHubSetups, state)
		}
	}
	if len(d.platformGitHubSetups) >= 8 {
		return result, invalid("Too many GitHub App setups are already open.")
	}
	d.platformGitHubSetups[start.State] = gitHubPlatformSetup{organisation: req.Organisation, hook: setup.Hook, expiresAt: expires}
	return wire.ConnectionBotStart{
		Action: start.Action, Manifest: start.Manifest, State: start.State, ExpiresAt: wire.DateOf(expires),
	}, nil
}

func (d *Daemon) takeGitHubPlatformSetup(state string) (gitHubPlatformSetup, bool) {
	d.botMu.Lock()
	defer d.botMu.Unlock()
	for expected, pending := range d.platformGitHubSetups {
		if subtle.ConstantTimeCompare([]byte(expected), []byte(state)) == 1 {
			delete(d.platformGitHubSetups, expected)
			return pending, time.Now().Before(pending.expiresAt)
		}
	}
	return gitHubPlatformSetup{}, false
}

func (d *Daemon) completeGitHubPlatform(ctx context.Context, req wire.ConnectionBotCompleteRequest) (wire.GitHubPlatformApp, error) {
	var result wire.GitHubPlatformApp
	setup, ok := d.takeGitHubPlatformSetup(req.State)
	if !ok || deref(req.Code) == "" || deref(req.Error) != "" {
		return result, invalid("GitHub App setup ended or returned without a matching code.")
	}
	store, err := d.connectionStore()
	if err != nil {
		return result, err
	}
	work, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	credential, err := d.botClient().ConvertPlatformGitHub(work, *req.Code, setup.organisation, setup.hook)
	if err != nil {
		return result, err
	}
	d.connRenew.Lock()
	if _, found, readErr := store.Get(connections.GitHubPlatform); readErr != nil {
		err = readErr
	} else if found {
		err = errors.New("this machine already has a GitHub App")
	} else {
		err = store.Put(credential)
	}
	d.connRenew.Unlock()
	if err != nil {
		return result, invalid("This machine could not keep the GitHub App's key.")
	}
	bot := connections.Bot{Slug: credential.Login}
	return wire.GitHubPlatformApp{InstallUrl: bot.InstallURL()}, nil
}

func (d *Daemon) installGitHubPlatform(ctx context.Context, req wire.GitHubPlatformInstall) (wire.GitHubPlatformRoute, error) {
	var result wire.GitHubPlatformRoute
	ask := d.askControl.Load()
	if ask == nil || !d.controlHas(wire.CapConnectorsGithubPlatform1) {
		return result, invalid("This machine needs a control plane with platform connector setup.")
	}
	if !wire.ValidProjectID(req.ProjectId) || len(d.foldersInProject(req.ProjectId)) == 0 {
		return result, invalid("This machine has no folder in the selected project.")
	}
	store, err := d.connectionStore()
	if err != nil {
		return result, err
	}
	credential, found, err := store.Get(connections.GitHubPlatform)
	if err != nil {
		return result, err
	}
	if !found {
		return result, invalid("Set up the organisation's GitHub App on this machine first.")
	}
	work, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	app, installation, owner, repository, err := d.botClient().PlatformGitHubRepository(work, &credential, req.Repository)
	if err != nil {
		return result, err
	}
	raw, err := (*ask)(work, wire.CallConnectorsGithubPlatformRegister.Name, wire.GitHubPlatformRegister{
		Hook: credential.URL, App: app, Installation: installation, Owner: owner, WebhookSecret: credential.Refresh,
		Repositories: []int64{repository}, ProjectId: req.ProjectId, Repository: repository, RepositoryName: req.Repository,
	})
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.TopicId == "" {
		return wire.GitHubPlatformRoute{}, invalid("The control plane did not return the registered GitHub topic.")
	}
	d.goJob("sync project GitHub workflows", func() { d.syncProjectWorkflowChanges(true) })
	return result, nil
}
