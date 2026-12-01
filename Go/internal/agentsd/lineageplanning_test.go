package agentsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const planningGoalFixture = `---
type: goal
ref: ship
---

# Ship work

## Intended outcome

People can deliver work.

## Success criteria

- Someone can trace a release to its issue.
`

const planningLaneFixture = `---
type: lane
ref: planning
forge: github
query: 'repo:upstream/work is:issue is:open label:"feature:planning" label:"needs review"'
order: updated-desc
---

# Planning work

## Rationale

Show the work that is ready to plan.
`

func TestLineagePlanningPoll(t *testing.T) {
	d, c := start(t, t.TempDir())
	t.Cleanup(d.Shutdown)
	folder := gitFolder(t, "https://github.com/alexec/agents.git")
	c.call(t, 1, "folders/add", map[string]any{"folder": "file://" + folder})
	write := func(rel, contents string) string {
		t.Helper()
		path := filepath.Join(folder, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	original := write("docs/goals/ship.md", planningGoalFixture)
	write("docs/goals/bad-yaml.md", "---\ntype: goal\nref: [bad\n---\n")
	write("docs/lanes/planning.md", planningLaneFixture)
	start := time.Now()
	d.pollPlanningDocs(t.Context(), start)
	st := d.lineage()

	goal := "github:goal:alexec/agents#ship"
	lane := "github:lane:alexec/agents#planning"
	initial, ok := st.Snapshot(goal)
	if !ok || initial.Title != "Ship work" || initial.Path != "docs/goals/ship.md" {
		t.Fatalf("goal snapshot = %+v", initial)
	}
	if s, ok := st.Snapshot(lane); !ok || s.Forge != "github" || s.Order != "updated-desc" ||
		!strings.HasPrefix(s.Query, "repo:upstream/work") {
		t.Fatalf("lane snapshot = %+v", s)
	}
	if got := len(st.Snapshots()); got != 2 {
		t.Fatalf("snapshot count = %d, want 2", got)
	}
	node := wire.LineageNode{Kind: lineage.KindGoal, Ref: goal}
	if got := d.resolvedGraph(st.Walk(node, 1)).Resolved[goal].Title; got != initial.Title {
		t.Fatalf("resolved goal title = %q", got)
	}

	d.pollPlanningDocs(t.Context(), start.Add(time.Minute))
	if same, _ := st.Snapshot(goal); same.UpdatedAt != initial.UpdatedAt {
		t.Fatalf("unchanged goal advanced from %v to %v", initial.UpdatedAt, same.UpdatedAt)
	}

	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	moved := write("docs/goals/delivery/new.md", strings.Replace(planningGoalFixture, "Ship work", "Deliver work", 1))
	d.pollPlanningDocs(t.Context(), start.Add(2*time.Minute))
	if s, ok := st.Snapshot(goal); !ok || s.Title != "Deliver work" || s.Path != "docs/goals/delivery/new.md" ||
		len(st.Snapshots()) != 2 {
		t.Fatalf("renamed snapshot = %+v, snapshots = %+v", s, st.Snapshots())
	}

	write("docs/goals/duplicate.md", planningGoalFixture)
	d.pollPlanningDocs(t.Context(), start.Add(3*time.Minute))
	if s, _ := st.Snapshot(goal); s.State != lineage.SnapshotDeleted {
		t.Fatalf("ambiguous goal snapshot = %+v", s)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	d.pollPlanningDocs(t.Context(), start.Add(4*time.Minute))
	if s, _ := st.Snapshot(goal); s.State != lineage.SnapshotOpen || s.Path != "docs/goals/duplicate.md" {
		t.Fatalf("goal after duplicate removed = %+v", s)
	}
}

// A project with records in the legacy planning/ folder keeps them (#8021). Once a kind's
// docs/ folder exists, its legacy folder is not read, so a record copied across has one ref.
func TestLineagePlanningLegacyFolder(t *testing.T) {
	folder := t.TempDir()
	write := func(rel, contents string) {
		t.Helper()
		path := filepath.Join(folder, rel)
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(contents), 0o600))
	}
	read := func() map[string]string {
		t.Helper()
		paths := map[string]string{}
		err := readPlanningFolder(t.Context(), folder, wire.Ref{Provider: "folder", Topic: "mac/scratch"},
			func(path string, s lineage.Snapshot, err error) {
				if err != nil {
					t.Errorf("%s: %v", path, err)
				}
				paths[s.Ref] = path
			})
		must(t, err)
		return paths
	}
	goal, lane := "folder:goal:mac/scratch#ship", "folder:lane:mac/scratch#planning"
	write("planning/goals/ship.md", planningGoalFixture)
	write("planning/lanes/planning.md", planningLaneFixture)
	if got := read(); len(got) != 2 || got[goal] != "planning/goals/ship.md" || got[lane] != "planning/lanes/planning.md" {
		t.Fatalf("legacy records = %v", got)
	}
	write("docs/goals/ship.md", planningGoalFixture)
	if got := read(); len(got) != 2 || got[goal] != "docs/goals/ship.md" || got[lane] != "planning/lanes/planning.md" {
		t.Fatalf("records with docs/goals = %v", got)
	}
	must(t, os.RemoveAll(filepath.Join(folder, "docs")))
	write("docs", "not a folder")
	if got := read(); len(got) != 2 || got[goal] != "planning/goals/ship.md" {
		t.Fatalf("records with a docs file = %v", got)
	}
}

func TestLineagePlanningRepoDocuments(t *testing.T) {
	folder := filepath.Join("..", "..", "..")
	scope := wire.Ref{Provider: "github", Topic: "agentloops-dev/agent-loops"}
	goals, lanes := 0, 0
	err := readPlanningFolder(t.Context(), folder, scope, func(path string, s lineage.Snapshot, err error) {
		if err != nil {
			t.Errorf("%s: %v", path, err)
		} else if s.Type == lineage.KindGoal {
			goals++
		} else if s.Type == lineage.KindLane {
			lanes++
		}
	})
	if err != nil || goals < 5 || lanes < 2 {
		t.Fatalf("found %d goals and %d lanes: %v", goals, lanes, err)
	}
}

func TestLineagePlanningFormat(t *testing.T) {
	scope := wire.Ref{Provider: "folder", Topic: "mac/scratch"}
	for _, test := range []struct {
		name, from, to string
	}{
		{"type mismatch", "type: goal", "type: lane"},
		{"non-string slug", "ref: ship", "ref: 42"},
		{"duplicate YAML field", "ref: ship", "ref: ship\nref: ship"},
		{"extra title", "# Ship work", "# Ship work\n\n# More work"},
		{"empty outcome", "People can deliver work.", "<!-- Intended outcome -->"},
		{"criteria without item", "- Someone", "Someone"},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := strings.Replace(planningGoalFixture, test.from, test.to, 1)
			if _, err := parsePlanningDoc([]byte(text), "docs/goals/ship.md", lineage.KindGoal, scope); err == nil {
				t.Fatal("accepted invalid document")
			}
		})
	}
	s, err := parsePlanningDoc([]byte(planningGoalFixture), "docs/goals/ship.md", lineage.KindGoal, scope)
	if err != nil || s.Ref != "folder:goal:mac/scratch#ship" {
		t.Fatalf("folder goal = %+v, %v", s, err)
	}
	for _, query := range []string{
		"is:issue", "repo:upstream/work", "repo:upstream/work is:issue is:open is:closed",
		"repo:upstream/work is:issue no:label", "repo:upstream/work is:issue label:x,y",
		"repo:upstream/work is:issue sort:updated-asc", "repo:upstream/work is:issue label:" + strings.Repeat("a", 64),
	} {
		if err := validateLaneFilter("github", query, "updated-asc"); err == nil {
			t.Errorf("accepted unsupported query %q", query)
		}
	}
}
