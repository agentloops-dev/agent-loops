package agentsd

import (
	"log"
	"path/filepath"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The bound on worktrees that a runtime makes with its own tool (#9185). OpenCode makes
// one under its data home (<root>/runtimes/opencode/data/opencode/worktree/…), so the
// agent's record names no worktree and the archive sweep (#3726) does not see it. The
// free-disk-space scripts look only in .agents/worktrees, so they do not see it either.
// One archived lane left 16 GB there, mostly build output.
//
// When an agent is archived or deleted, each linked worktree of its folder's repository
// that is in the app's runtimes folder is swept, when no agent that is not archived can
// use it: none works in it or names it, and no agent of the runtime whose folder holds it
// is still live in that repository. A clean worktree is removed and its branch is kept.
// A worktree with uncommitted changes keeps them, and only its git-ignored build output
// is removed. A detached worktree (its commits can be on no branch) is kept.

// sweepRuntimeWorktreesSoon sweeps the runtime-made worktrees of a's repository off the
// caller, one sweep at a time.
func (d *Daemon) sweepRuntimeWorktreesSoon(a wire.Agent) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	folder := folderPath(&a)
	if folder == "" {
		return
	}
	d.sweeps.Add(1)
	d.goJob("runtime worktree sweep", func() {
		defer d.sweeps.Done()
		d.sweepMu.Lock()
		defer d.sweepMu.Unlock()
		for _, line := range d.sweepRuntimeWorktrees(folder) {
			log.Printf("runtime worktree sweep: %s", line)
		}
	})
}

// sweepRuntimeWorktrees sweeps the worktrees of folder's repository that are in the app's
// runtimes folder, and says what it did with each.
func (d *Daemon) sweepRuntimeWorktrees(folder string) []string {
	runtimes := canonical(filepath.Join(d.Store.Loc.Root, "runtimes"))
	list, err := worktreeList(folder)
	if err != nil {
		return nil
	}
	var said []string
	pruned := false
	for _, e := range list {
		root := canonical(e.root)
		if root == runtimes || !inside(runtimes, root) {
			continue
		}
		name := filepath.Base(root)
		if e.prunable || !isDir(root) {
			if !pruned {
				pruned = true
				if _, err := git(folder, "worktree", "prune"); err != nil {
					said = append(said, "kept "+name+": git worktree prune: "+err.Error())
				}
			}
			continue
		}
		if why := d.runtimeWorktreeInUse(root, runtimes, list); why != "" {
			said = append(said, "kept "+name+": "+why)
			continue
		}
		if e.detached || e.branch == "" {
			said = append(said, "kept "+name+": it is detached, so its commits may be on no branch")
			continue
		}
		said = append(said, d.sweepRuntimeWorktree(folder, root, name, e.branch))
	}
	return said
}

// runtimeWorktreeInUse says why an agent that is not archived may use root, or "".
// An agent works in root or names it; or an agent of the runtime whose folder holds root
// works in one of the repository's worktrees, because that runtime does not tell the app
// which worktree it made for which agent.
func (d *Daemon) runtimeWorktreeInUse(root, runtimes string, list []worktreeEntry) string {
	rel, _ := filepath.Rel(runtimes, root)
	parts := strings.Split(filepath.ToSlash(rel), "/")
	items := d.Store.Agents()
	for i := range items {
		a := &items[i]
		if a.State == wire.AgentStateArchived {
			continue
		}
		cwd := canonical(store.FolderPath(a.Cwd))
		if inside(root, cwd) || a.Worktree != nil && canonical(store.FolderPath(a.Worktree.Root)) == root {
			return "agent " + string(a.ID) + " is not archived and works in it"
		}
		if !inWorktreeOf(cwd, list) {
			continue
		}
		for _, p := range parts {
			if p != "" && p == a.RuntimeID {
				return "agent " + string(a.ID) + " of " + a.RuntimeID + " is not archived, and " + a.RuntimeID + " made this worktree"
			}
		}
	}
	return ""
}

// inWorktreeOf is whether cwd is in one of the repository's worktrees.
func inWorktreeOf(cwd string, list []worktreeEntry) bool {
	for _, e := range list {
		if inside(canonical(e.root), cwd) {
			return true
		}
	}
	return false
}

// sweepRuntimeWorktree removes a clean worktree (its branch stays), or the git-ignored
// build output of one with uncommitted changes.
func (d *Daemon) sweepRuntimeWorktree(folder, root, name, branch string) string {
	defer func() {
		d.sizeMu.Lock()
		delete(d.sizes, root)
		d.sizeMu.Unlock()
		d.noteFolders()
		d.folderChanged(folder)
	}()
	if n := porcelainCount(root); n > 0 {
		out := wire.BuildOutputRemoved{Removed: []string{}}
		if candidates := buildOutputCandidates(root); len(candidates) > 0 {
			removeIgnoredBuildOutput(root, candidates, &out)
		}
		return "kept " + name + " with its uncommitted changes; removed " + sizeWords(out.Freed.Bytes) + " of build output"
	}
	if err := d.checkpointDocuments(folder, root, "", "unknown"); err != nil {
		return "kept " + name + ": could not save artifact versions: " + err.Error()
	}
	if _, err := git(folder, "worktree", "remove", "--force", root); err != nil {
		return "kept " + name + ": git worktree remove: " + err.Error()
	}
	return "removed " + name + "; its branch " + branch + " is kept"
}
