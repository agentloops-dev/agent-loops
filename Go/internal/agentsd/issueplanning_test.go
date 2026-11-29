package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestStampIssuePlanning(t *testing.T) {
	const (
		ship    = "github:goal:alexec/agents#ship"
		speed   = "github:goal:alexec/agents#speed"
		bugs    = "github:lane:alexec/agents#bugs"
		urgent  = "github:lane:alexec/agents#urgent"
		review  = "folder:lane:mac/planning#review"
		foreign = "github:lane:elsewhere/agents#bugs"
	)
	lanes := []lineage.Snapshot{
		{Ref: bugs, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:alexec/agents is:issue is:open label:bug", Order: "updated-desc"},
		{Ref: urgent, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:alexec/agents is:issue is:open label:urgent", Order: "updated-desc"},
		{Ref: foreign, Type: lineage.KindLane, State: lineage.SnapshotOpen, Forge: "github",
			Query: "repo:elsewhere/agents is:issue label:bug", Order: "updated-desc"},
	}
	var cache laneFilterCache
	for _, test := range []struct {
		name, explicit, lane, reason string
		labels                       []string
		truncated                    bool
	}{
		{name: "explicit wins over two matches", explicit: review, lane: review, labels: []string{"bug", "urgent"}},
		{name: "one match in the issue repo", lane: bugs, labels: []string{"Bug"}},
		{name: "two matches", reason: "More than one lane query matches the issue.", labels: []string{"bug", "urgent"}},
		{name: "no match", reason: "No lane query matches the issue."},
		{name: "another match is possible", reason: "The issue labels are incomplete, so the lane cannot be determined.", labels: []string{"bug"}, truncated: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			issue := issueLaneInput{repo: forgeRepo{"github", "alexec/agents"}, state: lineage.SnapshotOpen,
				labels: test.labels, labelsTruncated: test.truncated}
			body, reason, err := cache.stampIssuePlanning("Issue text.", []string{ship, speed, ship}, test.explicit, issue, lanes)
			if err != nil {
				t.Fatal(err)
			}
			want := "Issue text.\n\nGoal: " + ship + "\nGoal: " + speed
			if test.lane != "" {
				want += "\nLane: " + test.lane
			}
			if body != want || reason != test.reason {
				t.Fatalf("body = %q, want %q; reason = %q, want %q", body, want, reason, test.reason)
			}

			// The forge poll must read the stamped body as lineage references.
			item := wire.ForgeItem{Node: issue.repo.issue(1)}
			edges := lineageForgeEdges(item, wire.ForgeItemDetail{Body: body}, nil)
			wantRefs := []string{ship, speed}
			if test.lane != "" {
				wantRefs = append(wantRefs, test.lane)
			}
			if len(edges) != len(wantRefs) {
				t.Fatalf("edges = %+v, want refs %v", edges, wantRefs)
			}
			for i, ref := range wantRefs {
				if edges[i].Rel != lineage.RelReferences || edges[i].To.Ref != ref {
					t.Fatalf("edge %d = %+v, want reference to %s", i, edges[i], ref)
				}
			}
		})
	}
}

func TestStampIssuePlanningRejectsWrongRefKind(t *testing.T) {
	var cache laneFilterCache
	const body = "Issue text."
	stamped, _, err := cache.stampIssuePlanning(body, nil, "github:goal:alexec/agents#ship", issueLaneInput{}, nil)
	if err == nil || stamped != body {
		t.Fatalf("body = %q, error = %v", stamped, err)
	}
}

func TestAgentIssueWriteStampsPlanning(t *testing.T) {
	d, _, _ := planningIssueDaemon(t)
	self, err := os.Executable()
	must(t, err)
	t.Setenv("AGENTS_FAKE_MCP", "1")
	t.Setenv("AGENTS_FAKE_MCP_ECHO", "1")
	path, err := d.hostedUse(sdk.McpServerStdio{Name: "github", Command: self}, nil, t.TempDir(), "test")
	must(t, err)
	d.hostedMu.Lock()
	host := d.hostedByPath(path)
	d.hostedMu.Unlock()

	for _, test := range []struct {
		name, method, repo, body, want string
	}{
		{"create", "create", "agents", "Draft", "Draft\n\n" + planningIssueStamp},
		{"update", "update", "agents", "Draft", "Draft"},
		{"other repo", "create", "no-planning", "Draft", "Draft"},
		{"existing attribution", "create", "agents", planningIssueStamp, planningIssueStamp},
		{"explicit goal", "create", "agents", "Goal: github:goal:alexec/agents#other", "Goal: github:goal:alexec/agents#other\n\nLane: github:lane:alexec/agents#planning"},
	} {
		t.Run(test.name, func(t *testing.T) {
			params, err := json.Marshal(map[string]any{"name": "issue_write", "arguments": map[string]any{
				"method": test.method, "owner": "alexec", "repo": test.repo, "title": "New issue",
				"body": test.body, "labels": []string{"feature:work"}, "assignees": []string{"alexec"},
			}})
			must(t, err)
			result, callErr := d.hostedSessionCall(host, "tools/call", params)
			if callErr != nil {
				t.Fatal(callErr)
			}
			var got struct {
				Arguments struct {
					Body, Title, Method string
					Labels, Assignees   []string
				}
			}
			mustUnmarshal(t, result, &got)
			a := got.Arguments
			if a.Body != test.want || a.Method != test.method || a.Title != "New issue" ||
				!slices.Equal(a.Labels, []string{"feature:work"}) || !slices.Equal(a.Assignees, []string{"alexec"}) {
				t.Fatalf("forwarded arguments = %+v, want body %q and other draft fields", a, test.want)
			}
		})
	}
}

func TestNewEpicChildStampsPlanning(t *testing.T) {
	_, c, gh := planningIssueDaemon(t)
	gh.plan = githubmcp.Plan{Epic: planIssue(3265, "open", "epic", "feature:work")}
	epic := wire.LineageNode{Kind: "issue", Ref: "github:issue:alexec/agents#3265"}
	c.call(t, 2, "forge/add-child", wire.ForgeAddChildRequest{Node: epic, Title: new("New child"), Level: new("task")})
	want := []string{"create alexec/agents New child [task,feature:work]", "body " + planningIssueStamp,
		"sub alexec/agents#3265 alexec/agents#50"}
	if got := gh.writes(); !slices.Equal(got, want) {
		t.Fatalf("writes = %q, want %q", got, want)
	}
}

const planningIssueStamp = "Goal: github:goal:alexec/agents#ship\nLane: github:lane:alexec/agents#planning"

func planningIssueDaemon(t *testing.T) (*Daemon, *conn, *fakeForgeGitHub) {
	t.Helper()
	d, c, gh, _ := forgeDaemon(t)
	folder := d.repoFolder(forgeRepo{"github", "alexec/agents"})
	for rel, contents := range map[string]string{
		"planning/goals/ship.md": planningGoalFixture,
		"planning/lanes/planning.md": strings.Replace(planningLaneFixture,
			`repo:upstream/work is:issue is:open label:"feature:planning" label:"needs review"`,
			"repo:alexec/agents is:issue is:open label:feature:work", 1),
	} {
		path := filepath.Join(folder, rel)
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(contents), 0o600))
	}
	d.pollPlanningDocs(t.Context(), time.Now())
	return d, c, gh
}
