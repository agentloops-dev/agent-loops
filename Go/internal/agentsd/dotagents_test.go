package agentsd

import (
	"os"
	"path/filepath"
	"sync"
)

// The ready-made workflows and skills (#5091) are in agentloops-dev/dotagents. agentsd no longer
// fetches, keeps or installs from them (#10407). A release still pins one tag of it and that tag's
// commit, in testdata/dotagents.pin, and keeps a copy of that tag in testdata/dotagents for the
// tests, which never use the network. scripts/dotagents.sh pins and checks it.

// readyMadeFixtureDir is a copy of agentloops-dev/dotagents at the pinned tag (#5091), in its
// layout: scripts/dotagents.sh pin writes it with the pin, and check says when it differs.
const readyMadeFixtureDir = "testdata/dotagents"

// readyMadeWorkflow is one ready-made workflow and its skill.
type readyMadeWorkflow struct {
	Workflow string
	Skill    string
}

// readyMadeSet is the fixture: the workflows (each with its skill) and the standalone skills.
type readyMadeSet struct {
	Workflows map[string]readyMadeWorkflow
	Skills    map[string]string // with no workflow
}

var readyMadeFixtureSet *readyMadeSet

// readyMadeFixtureMu guards readyMadeFixtureSet: tests that run in parallel read it (#5926).
var readyMadeFixtureMu sync.Mutex

// readyMadeFixture is the fixture, read once.
func readyMadeFixture() *readyMadeSet {
	readyMadeFixtureMu.Lock()
	defer readyMadeFixtureMu.Unlock()
	if readyMadeFixtureSet == nil {
		set, err := readReadyMadeDir(readyMadeFixtureDir)
		if err != nil {
			panic(err)
		}
		readyMadeFixtureSet = set
	}
	return readyMadeFixtureSet
}

// readReadyMadeDir reads a copy of the repository: workflows/<id>.md and skills/<id>/SKILL.md. A
// workflow with no skill of its id is left out.
func readReadyMadeDir(dir string) (*readyMadeSet, error) {
	set := &readyMadeSet{Workflows: map[string]readyMadeWorkflow{}, Skills: map[string]string{}}
	skills, _ := os.ReadDir(filepath.Join(dir, "skills"))
	for _, e := range skills {
		id := e.Name()
		if !e.IsDir() || !validWorkflowID(id) {
			continue
		}
		skill, err := os.ReadFile(filepath.Join(dir, "skills", id, "SKILL.md"))
		if err != nil {
			continue
		}
		if workflow, err := os.ReadFile(filepath.Join(dir, "workflows", id+".md")); err == nil {
			set.Workflows[id] = readyMadeWorkflow{Workflow: string(workflow), Skill: string(skill)}
		} else {
			set.Skills[id] = string(skill)
		}
	}
	return set, nil
}

func readyMadeIDs() []string {
	return sortedKeys(readyMadeFixture().Workflows)
}

func readyMadeText(id string) (string, string) {
	w := readyMadeFixture().Workflows[id]
	return w.Workflow, w.Skill
}
