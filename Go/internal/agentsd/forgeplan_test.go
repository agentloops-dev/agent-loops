package agentsd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (f *fakeForgeGitHub) Plan(_ context.Context, repo string, number int) (githubmcp.Plan, error) {
	if f.planHold != nil {
		if f.planEntered != nil {
			f.planEntered <- struct{}{}
		}
		<-f.planHold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plans++
	if number == 404 {
		return githubmcp.Plan{}, &githubmcp.GitHubError{Kind: githubmcp.NotFound, Message: "no issue #404 in " + repo}
	}
	return f.plan, nil
}

func (f *fakeForgeGitHub) Blockers(_ context.Context, _ string, numbers []int) (map[int][]githubmcp.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked = append(f.blocked, numbers)
	// As the real read, only the first githubmcp.BlockersMost numbers are answered (#9474).
	out := map[int][]githubmcp.Ref{}
	for _, n := range numbers[:min(len(numbers), githubmcp.BlockersMost)] {
		if refs, ok := f.blockers[n]; ok {
			out[n] = refs
		}
	}
	return out, nil
}

// Blockers, on each forge's fake (#4242): the first asked about is blocked by an open issue and a
// closed one, the rest by none.
func (f *fakeForgeGitLab) Blockers(_ context.Context, project string, numbers []int) (map[int][]gitlabmcp.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked = append(f.blocked, fmt.Sprint(project, numbers))
	if f.blockers != nil {
		return f.blockers, nil
	}
	return map[int][]gitlabmcp.Ref{numbers[0]: {{Project: "Group/App", Number: 90, Open: true}, {Project: "ops/tool", Number: 91}}}, nil
}

// Parents, on GitLab's and Forgejo's fakes (#4335): the first asked about is a child of the
// epic #5, the rest have no parent.
func (f *fakeForgeGitLab) Parents(_ context.Context, project string, numbers []int) (map[int]gitlabmcp.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.parented = append(f.parented, fmt.Sprint(project, numbers))
	if f.parents != nil {
		return f.parents, nil
	}
	return map[int]gitlabmcp.Ref{numbers[0]: {Project: "Group/App", Number: 5, Open: true}}, nil
}

func (f *fakeForgeLinear) Blockers(_ context.Context, identifiers []string) (map[string][]linearmcp.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked = append(f.blocked, fmt.Sprint(identifiers))
	return map[string][]linearmcp.Ref{identifiers[0]: {{Identifier: "OPS-1", Open: true}, {Identifier: "ENG-2"}}}, nil
}

func (f *fakeForgeGitLab) Plan(_ context.Context, project string, number int) (gitlabmcp.Plan, error) {
	return gitlabmcp.Plan{Epic: gitlabmcp.Item{Project: project, Number: number, State: "open", Title: "GitLab epic", Labels: []string{"epic"},
		SubTotal: 2, SubDone: 0},
		Children: []gitlabmcp.PlanChild{
			{Item: gitlabmcp.Item{Project: project, Number: 6, State: "open", Title: "Second", ParentProject: project, ParentNumber: number},
				BlockedBy: []gitlabmcp.Ref{{Project: project, Number: 7, Open: true}}},
			{Item: gitlabmcp.Item{Project: project, Number: 7, State: "open", Title: "First", ParentProject: project, ParentNumber: number}, BlockedBy: []gitlabmcp.Ref{}},
		}}, nil
}

func (f *fakeForgeLinear) Plan(_ context.Context, identifier string) (linearmcp.Plan, error) {
	return linearmcp.Plan{Epic: linearmcp.Item{Identifier: identifier, Team: "ENG", State: "open", Title: "Linear epic", Labels: []string{"Epic", "feature:Billing"}},
		Children: []linearmcp.PlanChild{
			{Item: linearmcp.Item{Identifier: "ENG-6", Team: "ENG", State: "open", Title: "Child", Parent: identifier},
				BlockedBy: []linearmcp.Ref{{Identifier: "OPS-1", Open: true}}},
		}}, nil
}

func planIssue(n int, state string, labels ...string) githubmcp.Item {
	return githubmcp.Item{Repo: "alexec/agents", Number: n, State: state, Title: "Issue", Labels: labels, UpdatedAt: "2026-11-01T10:00:00Z"}
}

// #3267: a child's step is one more than its blockers' in the plan; a blocker outside the plan
// adds no step but is said when open; a loop shares the step after the rest.
func TestPlanOfPutsChildrenInSteps(t *testing.T) {
	t.Parallel()

	node := func(n string) wire.LineageNode { return wire.LineageNode{Kind: "issue", Ref: "github:issue:a/b#" + n} }
	child := func(n string, blockers ...planRef) planChild {
		return planChild{item: wire.ForgeItem{Node: node(n)}, blockedBy: blockers}
	}
	p := planOf(&wire.ForgeItem{Node: node("1")}, []planChild{
		child("4", planRef{node("3"), false}, planRef{node("2"), false}),
		child("2"),
		child("3", planRef{node("2"), false}, planRef{node("99"), true}, planRef{node("98"), false}),
		child("5", planRef{node("6"), true}),
		child("6", planRef{node("5"), true}),
	}, false)
	got := make([]string, 0, len(p.Children))
	for _, c := range p.Children {
		got = append(got, c.Item.Node.Ref[len("github:issue:a/b#"):]+"@"+strconv.FormatInt(c.Step, 10))
	}
	if strings.Join(got, " ") != "2@1 3@2 4@3 5@4 6@4" {
		t.Fatalf("steps: %v", got)
	}
	if len(p.Steps) != 4 || len(p.Steps[3].Nodes) != 2 || p.Steps[0].Step != 1 {
		t.Fatalf("steps: %+v", p.Steps)
	}
	if c := p.Children[1]; len(c.BlockedBy) != 3 || len(c.BlockedOutside) != 1 || c.BlockedOutside[0] != node("99") {
		t.Fatalf("blockers: %+v", c)
	}
	if p := planOf(&wire.ForgeItem{}, nil, false); p.Children == nil || p.Steps == nil {
		t.Fatalf("an empty plan: %+v", p)
	}
}

// #3267: the level and the feature come from the labels; the parent and progress from the forge.
func TestForgeItemsSayTheirHierarchy(t *testing.T) {
	t.Parallel()

	i := planIssue(3268, "open", "enhancement", "Story", "feature:work")
	i.ParentRepo, i.ParentNumber, i.SubTotal, i.SubDone = "alexec/Agents", 3265, 0, 0
	out := forgeItemOf(&i, "")
	if deref(out.Level) != "story" || deref(out.Feature) != "work" || out.Parent == nil || out.Parent.Ref != "github:issue:alexec/agents#3265" || out.Progress != nil {
		t.Fatalf("item: %+v", out)
	}
	e := planIssue(3265, "open", "epic")
	e.SubTotal, e.SubDone = 6, 2
	if out := forgeItemOf(&e, ""); deref(out.Level) != "epic" || out.Feature != nil || out.Progress == nil || out.Progress.Done != 2 || out.Progress.Total != 6 {
		t.Fatalf("epic: %+v", out)
	}
	if out := linearItemOf(&linearmcp.Item{Identifier: "ENG-6", Parent: "ENG-5", Labels: []string{"feature:"}}, ""); out.Parent == nil ||
		out.Parent.Ref != "linear:issue:eng#ENG-5" || out.Feature != nil {
		t.Fatalf("linear: %+v", out)
	}
	pr := planIssue(12, "open", "task")
	pr.PR = true
	if out := forgeItemOf(&pr, ""); out.Level != nil {
		t.Fatalf("a pull request has no level: %+v", out)
	}
}

// #3267: forge/plan reads the epic's children in steps, with the lead session from lineage (a
// session labelled #<epic> and lead); the same plan again within forgeCacheFor asks GitHub
// nothing, but its lead is read again.
func TestForgePlanStepsAndLead(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	gh.plan = githubmcp.Plan{Epic: planIssue(3265, "open", "epic", "feature:work"), Children: []githubmcp.PlanChild{
		{Item: planIssue(3268, "open", "story"), BlockedBy: []githubmcp.Ref{{Repo: "alexec/agents", Number: 3267, Open: true}}},
		{Item: planIssue(3267, "closed", "task"), BlockedBy: []githubmcp.Ref{}},
	}}
	gh.plan.Epic.SubTotal, gh.plan.Epic.SubDone = 2, 1
	epic := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#3265"}
	plan := mustPlan(t, d, wire.ForgePlanRequest{Node: epic})
	if plan.Item.Node != epic || plan.Item.Progress == nil || plan.Item.Progress.Done != 1 || len(plan.Children) != 2 ||
		plan.Children[0].Item.Node.Ref != "github:issue:alexec/agents#3267" || plan.Children[1].Step != 2 || plan.Lead != nil {
		t.Fatalf("plan: %+v", plan)
	}

	var folder string
	for _, f := range d.folderPaths() {
		if d.folderRepo(f) == (forgeRepo{"github", "alexec/agents"}) {
			folder = f
		}
	}
	lead := seeded(t, d, folder, func(a *wire.Agent) {
		a.Title, a.State = new("Plans lead"), wire.AgentStateRunning
		a.Persona = new(leadPersona)
		withRefs(a, "github", "alexec/agents", "#3265")
	})
	lane := seeded(t, d, folder, func(a *wire.Agent) {
		withRefs(a, "github", "alexec/agents", "#3265")
	})
	d.noteLineage(nil, lead)
	d.noteLineage(nil, lane)
	d.lineageSettle(5 * time.Second)
	plan = wire.ForgePlan{}
	plan = mustPlan(t, d, wire.ForgePlanRequest{Node: epic})
	if plan.Lead == nil || plan.Lead.Session != lead.ID || deref(plan.Lead.Title) != "Plans lead" || plan.Lead.State != wire.AgentStateRunning {
		t.Fatalf("lead: %+v", plan.Lead)
	}
	if gh.plans != 1 {
		t.Fatalf("GitHub was asked for the plan %d times", gh.plans)
	}
	if _, err := d.forgePlan(context.Background(), wire.ForgePlanRequest{Node: wire.LineageNode{Kind: "pr", Ref: "github:pr:alexec/agents#12"}}); err == nil {
		t.Fatal("a pull request has a plan")
	}
	if _, err := d.forgePlan(context.Background(), wire.ForgePlanRequest{Node: wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#404"}}); err == nil {
		t.Fatal("a missing issue has a plan")
	}
}

// #7073: an epic's page asks forge/plan, lineage/estimate and lineage/forecast at once; the three
// read the plan from GitHub once, and each gets it.
func TestThreeAsksOfOnePlanAtOnceReadItOnce(t *testing.T) {
	t.Parallel()

	d, _, gh, _ := forgeDaemon(t)
	gh.plan = githubmcp.Plan{Epic: planIssue(3265, "open", "epic", "feature:work"), Children: []githubmcp.PlanChild{
		{Item: planIssue(3267, "open", "task"), BlockedBy: []githubmcp.Ref{}},
	}}
	gh.planHold, gh.planEntered = make(chan struct{}), make(chan struct{}, 3)
	joining := make(chan struct{}, 3)
	d.forgePlanJoining = func() { joining <- struct{}{} }
	epic := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#3265"}
	var wg sync.WaitGroup
	children := make([]int, 3)
	ask := func(n int) {
		wg.Go(func() {
			_, c, _, err := d.forgePlanRead(context.Background(), "forge/plan", epic)
			if err != nil {
				t.Error(err)
			}
			children[n] = len(c)
		})
	}
	// The first ask's read is held; the other two come to the join while it is.
	ask(0)
	<-joining
	<-gh.planEntered
	ask(1)
	ask(2)
	<-joining
	<-joining
	close(gh.planHold)
	wg.Wait()
	gh.mu.Lock()
	plans := gh.plans
	gh.mu.Unlock()
	if plans != 1 {
		t.Fatalf("three asks at once read the plan %d times", plans)
	}
	if children[0] != 1 || children[1] != 1 || children[2] != 1 {
		t.Fatalf("children: %v", children)
	}
}

// #3267: GitLab's and Linear's plans are in the one model, each child with its parent.
func TestForgePlanOnGitLabAndLinear(t *testing.T) {
	t.Parallel()

	d, _, _, _, _, _ := allForgesDaemon(t)
	plan := mustPlan(t, d, wire.ForgePlanRequest{Node: wire.LineageNode{Kind: "issue", Ref: "gitlab:issue:group/app#5"}})
	if len(plan.Children) != 2 || plan.Children[0].Item.Node.Ref != "gitlab:issue:group/app#7" || plan.Children[1].Step != 2 ||
		plan.Children[0].Item.Parent == nil || plan.Children[0].Item.Parent.Ref != "gitlab:issue:group/app#5" || deref(plan.Item.Level) != "epic" ||
		plan.Item.Progress == nil || plan.Item.Progress.Total != 2 {
		t.Fatalf("GitLab plan: %+v", plan)
	}
	plan = wire.ForgePlan{}
	plan = mustPlan(t, d, wire.ForgePlanRequest{Node: wire.LineageNode{Kind: "issue", Ref: "linear:issue:eng#ENG-5"}})
	if deref(plan.Item.Feature) != "Billing" || deref(plan.Item.Level) != "epic" || len(plan.Children) != 1 ||
		len(plan.Children[0].BlockedOutside) != 1 || plan.Children[0].BlockedOutside[0].Ref != "linear:issue:ops#OPS-1" || plan.Children[0].Step != 1 {
		t.Fatalf("Linear plan: %+v", plan)
	}
}

// #3267: feature narrows a list to the label feature:<name>.
func TestForgeFeatureFilter(t *testing.T) {
	t.Parallel()

	_, c, gh, _ := forgeDaemon(t)
	c.call(t, 1, "forge/issues", wire.ForgeListRequest{Feature: new("work")})
	if searches, _ := gh.asked(); len(searches) != 1 || !strings.Contains(searches[0], `label:"feature:work"`) {
		t.Fatalf("searches: %q", searches)
	}
}

// mustPlan is the plan read that forge/next and lineage/estimate use (forge/plan, the method, is gone: #10533).
func mustPlan(t *testing.T, d *Daemon, r wire.ForgePlanRequest) wire.ForgePlan {
	t.Helper()
	p, err := d.forgePlan(t.Context(), r)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	return p
}
