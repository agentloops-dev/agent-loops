package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// executeProjectForge answers only on the authenticated machine channel. The
// local folder and the current GitHub App access must both match the request.
func (d *Daemon) executeProjectForge(call *wire.ForgeProjectExecute) (any, error) {
	if call.Operation == githubmcp.AuthorWriteOperation {
		return d.projectGitHubAuthorWrite(call)
	}
	if call.Target != nil && call.Target.Provider != "github" {
		return d.executeConfiguredProjectForge(call)
	}
	var folder string
	if wire.ValidProjectID(call.Project) {
		for _, candidate := range d.foldersInProject(call.Project) {
			if d.folderRepo(candidate) == (forgeRepo{"github", call.Repository}) {
				folder = candidate
				break
			}
		}
	}
	if folder == "" {
		return nil, errors.New("this machine has no folder for the project GitHub repository")
	}
	ctx, cancel := context.WithTimeout(d.ctx, 25*time.Second)
	defer cancel()
	target, err := d.projectGitHubToolTarget(ctx, folder)
	if err != nil {
		return nil, err
	}
	if target.project != call.Project || target.repo != call.Repository {
		return nil, errors.New("the machine's GitHub connection does not match the requested project repository")
	}
	if call.Target != nil && *call.Target != wire.GitHubConnectorTarget(target.installation, target.repository) {
		return nil, errors.New("the requested GitHub installation or repository no longer matches")
	}
	action, ok := wire.GitHubWorkAction(call.Operation, call.Request, deref(call.Person))
	if !ok || action.ID == "" {
		return nil, Invalid("Give an authorised GitHub Work action.")
	}
	checkTarget := func(ctx context.Context) error {
		_, err := d.projectGitHubActionLevel(ctx, folder, target, &action)
		return err
	}
	if err := checkTarget(ctx); err != nil {
		return nil, err
	}
	return d.runProjectForge(ctx, folder, target, call, checkTarget)
}

// projectGitHubAuthorWrite answers the control plane's question about a pull request's
// author (#10701): a webhook says CONTRIBUTOR for a member whose membership is private, and
// only this machine has the App's key to ask GitHub with an installation token.
func (d *Daemon) projectGitHubAuthorWrite(call *wire.ForgeProjectExecute) (any, error) {
	var request githubmcp.AuthorWriteRequest
	if call.Target == nil || call.Target.Provider != "github" || json.Unmarshal(call.Request, &request) != nil || request.Login == "" {
		return nil, Invalid("Give a GitHub App repository and a pull request author.")
	}
	installation, err := strconv.ParseInt(call.Target.Account, 10, 64)
	if err != nil {
		return nil, Invalid("Give a GitHub App installation.")
	}
	repository, err := strconv.ParseInt(call.Target.Container, 10, 64)
	if err != nil {
		return nil, Invalid("Give a GitHub repository.")
	}
	credential, err := d.projectGitHubCredential()
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(credential.URL, request.Hook) {
		return nil, errors.New("the GitHub App connection changed")
	}
	ctx, cancel := context.WithTimeout(d.ctx, 10*time.Second)
	defer cancel()
	bot := d.appClient()
	token, err := bot.PlatformGitHubToken(ctx, &credential, installation, repository, false)
	if err != nil {
		return nil, err
	}
	client := githubmcp.NewRealGitHub(bot.API, func() string { return token }, nil)
	client.Client = bot.HTTP
	write, err := client.CanWrite(ctx, repository, request.Login)
	if err != nil {
		return nil, err
	}
	return githubmcp.AuthorWriteAnswer{Write: write}, nil
}

// authorWrites is the machine's one cache of GitHub's write answers (#10756): an App's token
// sees a private member as CONTRIBUTOR, so its reads ask, and a burst asks once per author.
func (d *Daemon) authorWrites() *githubmcp.AuthorWriteCache {
	d.authorWriteOnce.Do(func() { d.authorWrite = githubmcp.NewAuthorWriteCache() })
	return d.authorWrite
}

func (d *Daemon) runProjectForge(ctx context.Context, folder string, target projectGitHubToolTarget, call *wire.ForgeProjectExecute,
	checkTarget func(context.Context) error) (any, error) {
	credential, err := d.projectGitHubCredential()
	if err != nil || credential.URL != target.hook {
		return nil, errors.New("the GitHub App connection changed")
	}
	bot := d.appClient()
	token, err := bot.PlatformGitHubToken(ctx, &credential, target.installation, target.repository, call.Operation == wire.CallForgeComment.Name)
	if err != nil {
		return nil, err
	}
	client := githubmcp.NewRealGitHub(bot.API, func() string { return token }, nil)
	client.Client = bot.HTTP
	client.TrustWriters(target.repo, target.repository, d.authorWrites())
	forge := githubForge{d: d, scoped: client}
	if err := checkTarget(ctx); err != nil {
		return nil, err
	}
	switch call.Operation {
	case wire.CallForgeIssues.Name, wire.CallForgePulls.Name:
		scope := githubScope{repos: []string{call.Repository}, folderOf: map[string]string{call.Repository: folder}}
		return d.projectForgeList(ctx, forge, scope, call)
	case wire.CallForgeIssue.Name, wire.CallForgePull.Name:
		return projectForgeItem(ctx, forge, call)
	case wire.CallForgeChecks.Name:
		return projectForgeChecks(ctx, client, call)
	case wire.CallForgeComment.Name:
		return d.projectForgeComment(ctx, forge, call, checkTarget)
	default:
		return nil, Invalid("That operation is unavailable for the project GitHub connection.")
	}
}

func (d *Daemon) projectForgeList(ctx context.Context, forge Forge, scope forgeScope, call *wire.ForgeProjectExecute) (wire.ForgeList, error) {
	var r wire.ForgeListRequest
	if err := json.Unmarshal(call.Request, &r); err != nil {
		return wire.ForgeList{}, Invalid("Give a project forge list request.")
	}
	limit, state, cursor, err := forgeListChecked(call.Operation, &r)
	if err != nil {
		return wire.ForgeList{}, err
	}
	if deref(r.Board) != "" {
		return wire.ForgeList{}, Invalid("Board lists are unavailable with the project forge connection.")
	}
	filter := forgeFilter{PRs: call.Operation == wire.CallForgePulls.Name, State: state, Label: deref(r.Label),
		Assignee: deref(r.Assignee), Sort: deref(r.Sort), Query: deref(r.Query), Feature: deref(r.Feature)}
	if r.UpdatedSince != nil {
		filter.UpdatedSince = r.UpdatedSince.Time()
	}
	// Use only the position from the cursor. Counts come from the scoped provider request.
	after := cursor.At[forge.Name()]
	page, err := forge.List(ctx, scope, filter, after, limit)
	if err != nil {
		return wire.ForgeList{}, err
	}
	page, _ = sinceBounded(&page, filter)
	out := projectForgeListPage(&page, forge.Name(), call.Repository, after)
	if !wire.ProjectForgeListInScope(&out, forge.Name(), call.Repository) {
		return wire.ForgeList{}, errors.New("the forge did not return a repository-scoped list")
	}
	for i := range out.Items {
		item := &out.Items[i]
		if item.Parent != nil && !wire.ProjectForgeNodeInScope(item.Parent, forge.Name(), call.Repository) {
			item.Parent = nil
		}
	}
	if len(out.Items) > 0 {
		out.Forges = []wire.ForgeCapabilities{forge.Caps().wire(forge.Name())}
	}
	d.resolvedFromForge(out.Items)
	return out, nil
}

func projectForgeListPage(page *forgePage, forge, repository, after string) wire.ForgeList {
	out := wire.ForgeList{Items: append([]wire.ForgeItem{}, page.items...), ReadAt: new(wire.DateOf(nowFunc())),
		Scopes: []string{forge + ":" + repository}}
	if page.total != nil {
		out.Total = new(int64(*page.total))
	} else if after == "" && page.next == "" {
		out.Total = new(int64(len(page.items)))
	}
	if page.next != "" {
		next := forgeCursor{}
		next.set(forge, page.next)
		out.Cursor = next.text()
	}
	return out
}

func projectForgeItem(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute) (wire.ForgeItemDetail, error) {
	var r wire.ForgeItemRequest
	if err := json.Unmarshal(call.Request, &r); err != nil {
		return wire.ForgeItemDetail{}, Invalid("Give a project forge item request.")
	}
	ref, ok := forge.Owns(r.Node)
	kind := lineage.KindIssue
	if call.Operation == wire.CallForgePull.Name {
		kind = lineage.KindPR
	}
	if !ok || !wire.ProjectForgeNodeInScope(&r.Node, forge.Name(), call.Repository) || ref.Node.Kind != kind {
		return wire.ForgeItemDetail{}, Invalid("Give an item from the project's repository.")
	}
	out, err := forge.Item(ctx, ref, deref(r.Cursor))
	if err != nil {
		return out, err
	}
	if out.Item.Node.Ref != ref.Node.Ref {
		return wire.ForgeItemDetail{}, errors.New("the forge did not return the requested item")
	}
	restrictProjectForgeDetail(&out, forge.Name(), call.Repository)
	if out.Start != nil {
		out.Start.WorksOn = forgeWorkRefs(&out.Item)
	}
	out.Actions = []wire.ForgeAction{}
	if ref.pr() || forge.Name() != "github" {
		out.Actions = append(out.Actions, wire.ForgeActionComment)
	}
	if wire.ConfiguredProjectForge(forge.Name()) {
		available := []wire.ForgeAction{wire.ForgeActionLabel, wire.ForgeActionClose, wire.ForgeActionReopen, wire.ForgeActionTransition,
			wire.ForgeActionApprove, wire.ForgeActionRequestChanges, wire.ForgeActionAssign, wire.ForgeActionDiff, wire.ForgeActionLog,
			wire.ForgeActionMerge, wire.ForgeActionAutoMerge, wire.ForgeActionRerun, wire.ForgeActionReady, wire.ForgeActionCancelAutoMerge,
			wire.ForgeActionPriority, wire.ForgeActionHold}
		for _, action := range forge.Caps().itemActions(out) {
			if slices.Contains(available, action) {
				out.Actions = append(out.Actions, action)
			}
		}
	}
	return out, nil
}

func restrictProjectForgeDetail(out *wire.ForgeItemDetail, provider, repository string) {
	foreign := func(node *wire.LineageNode) bool {
		return node != nil && !wire.ProjectForgeNodeInScope(node, provider, repository)
	}
	if foreign(out.Item.Parent) {
		out.Item.Parent = nil
	}
	foreignLink := func(link wire.ForgeLinked) bool { return foreign(&link.Node) }
	out.Closes = slices.DeleteFunc(out.Closes, foreignLink)
	out.Children = slices.DeleteFunc(out.Children, foreignLink)
	out.LinkedPulls = slices.DeleteFunc(out.LinkedPulls, foreignLink)
	out.Events = slices.DeleteFunc(out.Events, func(event wire.ForgeEvent) bool { return foreign(event.Source) })
}

func projectForgeChecks(ctx context.Context, client forgeGitHubChecks, call *wire.ForgeProjectExecute) (wire.ForgeChecks, error) {
	var r wire.ForgeChecksRequest
	if json.Unmarshal(call.Request, &r) != nil || r.Source != "github:"+call.Repository {
		return wire.ForgeChecks{}, Invalid("Give a check request for the project's GitHub repository.")
	}
	numbers, err := checksNumbers(call.Operation, r.Numbers)
	if err != nil {
		return wire.ForgeChecks{}, err
	}
	items, err := client.PullChecks(ctx, call.Repository, numbers)
	if err != nil {
		return wire.ForgeChecks{}, err
	}
	out := wire.ForgeChecks{At: wire.DateOf(nowFunc()), Pulls: []wire.ForgeChecksRow{}}
	for i := range items {
		out.Pulls = append(out.Pulls, checksRow(forgeItemOf(&items[i], "")))
	}
	return out, nil
}

func (d *Daemon) projectForgeComment(ctx context.Context, forge githubForge, call *wire.ForgeProjectExecute, checkTarget func(context.Context) error) (wire.ForgeDone, error) {
	var r wire.ForgeCommentRequest
	if err := json.Unmarshal(call.Request, &r); err != nil {
		return wire.ForgeDone{}, Invalid("Give a project GitHub comment request.")
	}
	ref, ok := forge.Owns(r.Node)
	if !ok || ref.Repo != call.Repository || !ref.pr() {
		return wire.ForgeDone{}, Invalid("Give a pull request from the project's GitHub repository.")
	}
	body := strings.TrimSpace(r.Body)
	if body == "" || len(body) > forgeCommentMost {
		return wire.ForgeDone{}, Invalid("Give a comment of 1 to %d bytes.", forgeCommentMost)
	}
	// An issue and pull request share the comments API. Verify the kind
	// before writing so an issue number cannot stand in for a pull request.
	item, err := forge.scoped.ItemPage(ctx, ref.Repo, ref.Number, "")
	if err != nil || !item.PR {
		return wire.ForgeDone{}, errors.New("GitHub could not verify this project's pull request")
	}
	if err := checkTarget(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	out, err := forge.Comment(ctx, ref, body)
	if err != nil {
		return wire.ForgeDone{}, errors.New("GitHub did not confirm whether it posted the comment")
	}
	d.forgeWrote()
	return out, nil
}
