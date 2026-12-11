package agentsd

import (
	"path/filepath"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Velocity (#4595, #4596): velocity/history, the PRs the agents worked on that landed, by
// the hour and the day and by repository, shaped as usage/history is so the clients draw it
// with the same chart code. The PRs are the ones the Multiplier counts, kept in the cost
// ledger as they merge (multiplierMergesLocked): the lineage store keeps 90 days of ended
// work, so this counts from it on each ask and keeps no ledger of its own.

// velocityHistory is velocity/history at now: 168 hours and 90 days, in the host's time zone.
// It keeps only the PRs in repos (#8773, #9501); nil keeps every repo.
func (d *Daemon) velocityHistory(now time.Time, repos repoSet) wire.VelocityHistory {
	h := wire.VelocityHistory{Hours: map[string]map[string]wire.VelocityBucket{},
		Days: map[string]map[string]wire.VelocityBucket{}, Now: hourStamp(now), TimeZone: zoneName()}
	firstHour, firstDay := oldestHour(now, usageHoursKept), oldestDay(now, usageDaysKept)
	lastHour, lastDay := hourStamp(now), dayStamp(now)
	d.workMu.Lock()
	defer d.workMu.Unlock()
	nodes := d.costLedgerLocked().Nodes
	for n, m := range d.multiplierMergesLocked() {
		repo := mergeRepo(nodes, n)
		if !repos.has(repo) {
			continue
		}
		at := m.At.Time()
		if hour := hourStamp(at); hour >= firstHour && hour <= lastHour {
			addVelocity(h.Hours, hour, repo, m.Reverted)
		}
		if day := dayStamp(at); day >= firstDay && day <= lastDay {
			addVelocity(h.Days, day, repo, m.Reverted)
		}
	}
	return h
}

// addVelocity counts one PR that landed in the bucket at stamp.
func addVelocity(buckets map[string]map[string]wire.VelocityBucket, stamp, repo string, reverted bool) {
	byRepo := buckets[stamp]
	if byRepo == nil {
		byRepo = map[string]wire.VelocityBucket{}
		buckets[stamp] = byRepo
	}
	b := byRepo[repo]
	b.Merged++
	if reverted {
		b.Reverted++
	}
	byRepo[repo] = b
}

// mergeRepo is the repo a counted PR is in: its cost node's, else its ref's.
func mergeRepo(nodes map[string]wire.LineageCostNode, n wire.LineageNode) string {
	if c, ok := nodes[costKey(n)]; ok && c.Repo != nil {
		return *c.Repo
	}
	return lineage.RepoOf(n)
}

// repoSet is the repos a report keeps (#8773), in the full form; nil keeps every repo.
type repoSet map[string]bool

// has says the set keeps repo, in either form.
func (s repoSet) has(repo string) bool {
	return s == nil || s[lineage.FullRepoText(repo)]
}

// projectRepos is the forge repos of project's folders on this host (#8773, #9326): Velocity,
// Cycle time, the Multiplier and Work ▸ Deploys (#8766) in a project's window keep only these. "" is nil, every repo. It
// reads each folder's origin, so it is called with no lock held.
func (d *Daemon) projectRepos(project string) repoSet {
	if project == "" {
		return nil
	}
	out := repoSet{}
	for f := range d.projectFolders(project) {
		if r := d.folderRepo(f); r.forge != "" && r.path != "" {
			out[r.text()] = true
		}
	}
	return out
}

// scopeRepos is the repos a velocity/history or cycletime/history call counts: its project's, else
// those of the folders it names (#9501: a window of folders in no project), else nil, every repo.
func (d *Daemon) scopeRepos(r wire.ProjectScope) repoSet {
	if project := projectAsked(r.Project); project != "" || len(r.Folders) == 0 {
		return d.projectRepos(project)
	}
	out := repoSet{}
	for _, f := range r.Folders {
		// Only this machine's folders: a path it does not keep counts nothing.
		if _, ok := d.summaryFor(filepath.Clean(f)); !ok {
			continue
		}
		if repo := d.folderRepo(filepath.Clean(f)); repo.forge != "" && repo.path != "" {
			out[repo.text()] = true
		}
	}
	return out
}

// text is r in the full form a repoSet keeps.
func (r forgeRepo) text() string {
	return lineage.FullRepoText(lineage.RepoNode(wire.Ref{Provider: r.forge, Topic: r.path}).Ref)
}
