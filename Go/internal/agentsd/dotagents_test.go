package agentsd

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// readyMadeFixtureDir is a copy of agentloops-dev/dotagents at the pinned tag (#5091), in its
// layout: scripts/dotagents.sh pin writes it with the pin, and check says when it differs.
const readyMadeFixtureDir = "testdata/dotagents"

// readyMadeFixtureCommit is the commit the fixture says it is, and the tests' pin.
const readyMadeFixtureCommit = "0000000000000000000000000000000000f1x7"

var readyMadeFixtureSet *readyMadeSet

// readyMadeFixtureMu guards readyMadeFixtureSet: daemons of tests that run in parallel read
// it at their start (#5926).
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
		set.Tag, set.Commit = readyMadeTag, readyMadeFixtureCommit
		readyMadeFixtureSet = set
	}
	return readyMadeFixtureSet
}

// useReadyMadeFixture pins the commit the fixture stands for.
func useReadyMadeFixture() {
	readyMadeCommit = readyMadeFixtureCommit
}

func readyMadeIDs() []string                   { return readyMadeFixture().ids() }
func readyMadeSkillIDs() []string              { return readyMadeFixture().skillIDs() }
func readyMadeText(id string) (string, string) { return readyMadeFixture().text(id) }

// dotagentsGit runs git in dir for a test, with no global config.
func dotagentsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// dotagentsRepo is a bare repository of the fixture under base, as owner/name, tagged tag, and
// the tag's commit.
func dotagentsRepo(t *testing.T, base, repo, tag string) string {
	t.Helper()
	work := t.TempDir()
	if err := os.CopyFS(work, os.DirFS(readyMadeFixtureDir)); err != nil {
		t.Fatal(err)
	}
	dotagentsGit(t, work, "init", "-q", "-b", "main")
	dotagentsGit(t, work, "add", "-A")
	dotagentsGit(t, work, "commit", "-q", "-m", "ready-made")
	dotagentsGit(t, work, "tag", tag)
	bare := filepath.Join(base, repo+".git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	dotagentsGit(t, base, "clone", "-q", "--bare", work, bare)
	return dotagentsGit(t, work, "rev-parse", "HEAD")
}

// #5091: the ready-made workflows come from a tag of a repository, a shallow clone, and a
// commit other than the pinned one is refused, so a moved tag installs nothing.
func TestReadyMadeWorkflowsComeFromThePinnedTag(t *testing.T) {
	base := t.TempDir()
	commit := dotagentsRepo(t, base, "o/dotagents", "v9")
	setFor(t, &readyMadeGitBase, "file://"+base)

	set, err := fetchReadyMadeFromGit("o/dotagents", "v9", commit)
	if err != nil {
		t.Fatal(err)
	}
	if set.Tag != "v9" || set.Commit != commit || !slices.Equal(set.ids(), readyMadeIDs()) || !slices.Equal(set.skillIDs(), []string{"map-a-docs-server"}) {
		t.Fatalf("%+v", set)
	}
	if w, s := set.text("work-an-issue"); w == "" || !strings.Contains(s, "\nname: work-an-issue\n") {
		t.Fatalf("work-an-issue: %q", s)
	}
	if _, err := fetchReadyMadeFromGit("o/dotagents", "v9", strings.Repeat("a", 40)); err == nil || !strings.Contains(err.Error(), "not the pinned") {
		t.Fatalf("another commit: %v", err)
	}
	if _, err := fetchReadyMadeFromGit("o/dotagents", "v10", ""); err == nil {
		t.Fatal("a tag that is not there was fetched")
	}
}
