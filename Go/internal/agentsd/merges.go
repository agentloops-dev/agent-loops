package agentsd

import (
	"maps"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The merges Velocity counts (#4595): the PRs the agents worked on that merged, and the merged
// reverts, from the cost ledger the first time and kept as they happen after, so an ask reads
// no file and walks no graph. merges/changed tells every client when one merges (#9493, #10724),
// with the projects of its repo, so a project's report pages read again only for their own.

// mergesLocked is this machine's merges, all of them, counted from the ledger the first time
// and kept by noteMergeLocked after.
func (d *Daemon) mergesLocked() map[wire.LineageNode]lineage.Merge {
	if d.merges == nil {
		d.refreshCostLinksLocked()
		d.merges = lineage.Merges(ledgerNodes(d.costLedgerLocked()), lineage.AllMerges)
	}
	return d.merges
}

// noteMergeLocked keeps how c, a PR whose outcome just changed, counts, and says whether it
// is a merge or a merged revert the agents worked on. A session's links to it say so, as its
// sessions are only refreshed for a send.
func (d *Daemon) noteMergeLocked(c wire.LineageCostNode) bool { //nolint:gocritic // hugeParam: the body changes its own copy
	merges := d.mergesLocked()
	delete(merges, c.Node)
	if len(c.Sessions) == 0 {
		for _, l := range d.lineage().Links(c.Node).Links {
			if l.To == c.Node && l.From.Kind == lineage.KindSession &&
				(l.Rel == lineage.RelWorksOn || l.Rel == lineage.RelOpens || l.Rel == lineage.RelReviews) {
				c.Sessions = []string{l.From.Ref}
				break
			}
		}
	}
	for n, m := range lineage.Merges([]wire.LineageCostNode{c}, lineage.AllMerges) {
		merges[n] = m
		return true
	}
	return false
}

// mergesChanged tells every client that pr merged, away from the caller: the projects of its
// repo are a folder read each.
func (d *Daemon) mergesChanged(pr wire.LineageNode) {
	d.goJob("merges/changed", func() {
		Broadcast(d, wire.NotifyMergesChanged, wire.MergesChanged{ChangedBy: pr, Projects: d.projectsOfRepo(lineage.RepoOf(pr))})
	})
}

// projectsOfRepo is the projects whose folders on this host have repo as their forge repo,
// sorted (#9493): a project's window reads its reports again only for its own merges. It
// reads each folder's origin, so it is called with no lock held.
func (d *Daemon) projectsOfRepo(repo string) []string {
	if repo == "" {
		return nil
	}
	in := map[string]bool{}
	seen := map[string]bool{}
	check := func(f string) {
		if seen[f] {
			return
		}
		seen[f] = true
		project := projectOfFolder(f)
		if project == "" || in[project] {
			return
		}
		if r := d.folderRepo(f); r.forge != "" && r.path != "" && lineage.SameRepo(r.text(), repo) {
			in[project] = true
		}
	}
	for _, p := range d.Store.Folders() {
		check(store.FolderPath(p.Folder))
	}
	for _, f := range d.Store.AgentFolders() {
		check(f)
	}
	return slices.Sorted(maps.Keys(in))
}
