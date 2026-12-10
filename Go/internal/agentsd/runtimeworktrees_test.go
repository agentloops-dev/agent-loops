package agentsd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #9185: a worktree that a runtime made with its own tool, in the app's runtimes folder,
// goes when the last agent of that runtime in the repository is archived; with
// uncommitted changes only its build output goes. Only scratch repositories in a temp
// folder.

// runtimeWorktree makes a worktree on branch name where OpenCode makes its own, with a
// git-ignored build folder in it.
func runtimeWorktree(t *testing.T, d *Daemon, dir, name string) string {
	t.Helper()
	root := filepath.Join(d.Store.Loc.Root, "runtimes", "opencode", "data", "opencode", "worktree", "abc123", name)
	must(t, os.MkdirAll(filepath.Dir(root), 0o755))
	sweepGit(t, dir, "worktree", "add", "-q", "-b", name, root, "HEAD")
	root = canonical(root)
	must(t, os.MkdirAll(filepath.Join(root, "build", "DD"), 0o755))
	must(t, os.WriteFile(filepath.Join(root, "build", "DD", "app"), []byte("binary"), 0o600))
	return root
}

// ignoringBuild is a scratch repository whose .gitignore leaves out build/.
func ignoringBuild(t *testing.T) string {
	t.Helper()
	dir := repo(t)
	must(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o600))
	sweepGit(t, dir, "add", ".gitignore")
	sweepGit(t, dir, "commit", "-q", "-m", "ignore build")
	return dir
}

func ofRuntime(id string) func(a *wire.Agent) {
	return func(a *wire.Agent) { a.RuntimeID = id }
}

func TestARuntimesCleanWorktreeGoesWhenItsLastAgentIsArchived(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	dir := ignoringBuild(t)
	root := runtimeWorktree(t, d, dir, "lane")
	commitIn(t, root, "work.txt")
	a := seeded(t, d, dir, ofRuntime("opencode"))
	seeded(t, d, dir, ofRuntime("claude")) // another runtime's agent does not hold it
	archiveAndSweep(t, d, a.ID)
	if isDir(root) {
		t.Fatal("the runtime's clean worktree stayed after its last agent was archived")
	}
	if !hasBranch(t, dir, "lane") {
		t.Fatal("the runtime worktree's branch went with it")
	}
}

func TestARuntimesWorktreeWithChangesLosesOnlyItsBuildOutput(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	dir := ignoringBuild(t)
	root := runtimeWorktree(t, d, dir, "dirty")
	must(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("mine"), 0o600))
	a := seeded(t, d, dir, ofRuntime("opencode"))
	deleteAndSweep(t, d, a.ID)
	if !isDir(root) || !isFile(filepath.Join(root, "notes.txt")) {
		t.Fatal("a runtime worktree with uncommitted changes went")
	}
	if isDir(filepath.Join(root, "build")) {
		t.Fatal("its build output stayed")
	}
}

func TestARuntimesWorktreeStaysWhileAnAgentOfThatRuntimeIsLive(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	dir := ignoringBuild(t)
	root := runtimeWorktree(t, d, dir, "live")
	a := seeded(t, d, dir, ofRuntime("opencode"))
	seeded(t, d, dir, ofRuntime("opencode"))
	archiveAndSweep(t, d, a.ID)
	if !isDir(filepath.Join(root, "build", "DD")) {
		t.Fatal("a live OpenCode agent's worktree was swept")
	}
}

func TestARuntimesWorktreeAnAgentWorksInStays(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	dir := ignoringBuild(t)
	root := runtimeWorktree(t, d, dir, "used")
	a := seeded(t, d, dir, ofRuntime("opencode"))
	seeded(t, d, root, nil)
	archiveAndSweep(t, d, a.ID)
	if !isDir(filepath.Join(root, "build", "DD")) {
		t.Fatal("a worktree an agent works in was swept")
	}
}
