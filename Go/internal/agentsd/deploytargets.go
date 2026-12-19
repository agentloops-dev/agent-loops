package agentsd

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strconv"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// deploys/targets (#5270, Work ▸ Deploys): every target this host keeps deploys of, with its
// live and next versions as lineage computes them (#5246), so a page can draw each component in
// each environment. Read from lineage-deploys.json; nothing is stored. With a project (#8766),
// only the targets of the components of the repos its folders on this host read; with a folder
// (#9434), only those of the folder's repo.

func (d *Daemon) registerDeployTargets() {
	On(d, wire.CallDeploysTargets, func(_ context.Context, _ *Client, r wire.DeployTargetsRequest) (wire.DeployTargets, error) {
		project := projectAsked(r.Project)
		if project != "" && !wire.ValidProjectID(project) {
			return wire.DeployTargets{}, Invalid("deploys/targets: project is a project's id")
		}
		if f := deref(r.Folder); f != "" {
			// A folder in no project (#9434): its window names the folder, never the whole machine.
			if !slices.Contains(d.folderPaths(), f) {
				return wire.DeployTargets{}, Invalid("deploys/targets: %s is not a folder on this machine", f)
			}
			return d.deployTargetsOf(d.folderRepos(f)), nil
		}
		return d.deployTargets(project), nil
	})
	On(d, wire.CallDeploysRerun, func(ctx context.Context, _ *Client, r wire.DeployRerunRequest) (wire.ForgeDone, error) {
		return d.deployRerun(ctx, r.Ref)
	})
}

// deployRepo is the repo a kept deploy's ref names: <system>:deploy:<repo>#<id>.
func deployRepo(ref string) (forgeRepo, bool) {
	r, err := wire.ParseRef(ref)
	if err != nil || r.Topic == "" {
		return forgeRepo{}, false
	}
	return forgeRepo{r.Provider, repoPath(r.Topic)}, true
}

func (d *Daemon) deployTargets(project string) wire.DeployTargets {
	// Read before the deploys' lock: a folder's repo may ask git. "" is nil, every repo.
	return d.deployTargetsOf(d.projectRepos(project))
}

// folderRepos is the repo one folder reads (#9434), in a set that is never nil: a folder that
// reads no forge keeps no target.
func (d *Daemon) folderRepos(folder string) repoSet {
	out := repoSet{}
	if r := d.folderRepo(folder); r.forge != "" && r.path != "" {
		out[r.text()] = true
	}
	return out
}

// deployTargetsOf is the targets of the components of repos; nil is every target.
func (d *Daemon) deployTargetsOf(repos repoSet) wire.DeployTargets {
	d.deployBookMu.Lock()
	defer d.deployBookMu.Unlock()
	f := d.deploysFileLocked()
	envs := map[string]bool{}
	for i := range f.Deploys {
		for _, e := range f.Deploys[i].Environments {
			envs[e] = true
		}
	}
	out := wire.DeployTargets{Targets: []wire.DeployTargetNow{}, At: wire.DateOf(nowFunc())}
	for _, env := range slices.Sorted(maps.Keys(envs)) {
		for _, refs := range targetDeploysLocked(f, env) {
			if repos != nil {
				if r, ok := deployRepo(refs[0]); !ok || !repos.has(r.text()) {
					continue
				}
			}
			out.Targets = append(out.Targets, targetNowLocked(f, env, refs))
		}
	}
	sort.SliceStable(out.Targets, func(i, j int) bool {
		a, b := out.Targets[i].Target, out.Targets[j].Target
		if a.Environment.Name != b.Environment.Name {
			return a.Environment.Name < b.Environment.Name
		}
		if ca, cb := componentName(a.Component), componentName(b.Component); ca != cb {
			return ca < cb
		}
		return targetLabels(wire.Deploy{Target: a}) < targetLabels(wire.Deploy{Target: b})
	})
	return out
}

// componentName is what a page calls a component: its name, else its id.
func componentName(c wire.DeployComponent) string {
	if c.Name != nil && *c.Name != "" {
		return *c.Name
	}
	return c.ID
}

// targetNowLocked is one target of env, from its deploys newest first: the newest deploy's
// target, in the environment node's name (a job's notice can name another environment than its
// forge's), with its tier; its live versions, the most traffic first; its next deploys.
func targetNowLocked(f *deploysFile, env string, refs []string) wire.DeployTargetNow {
	target := f.Deploys[refs[0]].Deploy.Target
	if r, err := wire.ParseRef(env); err == nil && r.ID != target.Environment.Name {
		// The tier the forge gave is its own environment's; the notice's goes by its name when
		// its name says one.
		if tier := mcpevents.TierByName(r.ID); tier != wire.EnvironmentTierOther {
			target.Environment.Tier = tier
		}
		target.Environment.Name = r.ID
		target.Environment.URL = nil
	}
	now := wire.DeployTargetNow{Target: target, Live: []wire.DeployOnTarget{}, Next: []wire.DeployOnTarget{}}
	live := liveOfTargetLocked(f, refs)
	sort.SliceStable(live, func(i, j int) bool { return live[i].share > live[j].share })
	for i := range live {
		l := &live[i]
		on := deployOnTargetLocked(f, l.ref, l.rec)
		on.Since = new(wire.DateOf(l.since))
		on.Share = new(l.share)
		now.Live = append(now.Live, on)
	}
	if failed := failedOfTargetLocked(f, refs, live); failed != "" {
		on := deployOnTargetLocked(f, failed, f.Deploys[failed])
		on.Deploy.Ref = new(failed)
		now.Failed = &on
	}
	for _, k := range nextLocked(f, env) {
		o := f.Deploys[k]
		if targetLabels(o.Deploy) == targetLabels(f.Deploys[refs[0]].Deploy) {
			now.Next = append(now.Next, deployOnTargetLocked(f, k, o))
		}
	}
	return now
}

// deployOnTargetLocked is a kept deploy as the page says it: rollback set when it is one, and
// its release's lineage ref when a v* tag names its version.
func deployOnTargetLocked(f *deploysFile, ref string, rec deployRecord) wire.DeployOnTarget { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	dep := rec.Deploy
	if rollbackLocked(f, ref, &rec) {
		dep.Rollback = new(true)
	}
	on := wire.DeployOnTarget{Deploy: dep}
	if v := dep.Version.Name; v != nil && isReleaseTag(*v) {
		if r, err := wire.ParseRef(ref); err == nil {
			on.Release = new(forgeRepo{r.Provider, repoPath(r.Topic)}.release(*v).Ref)
		}
	}
	return on
}

// failedOfTargetLocked is the ref of the target's newest deploy (refs are newest first) when it
// failed and began after the newest live one began (#8766), else "": a failure that a later
// deploy put right is history, not news.
func failedOfTargetLocked(f *deploysFile, refs []string, live []liveVersion) string {
	if len(refs) == 0 || f.Deploys[refs[0]].Deploy.State != wire.DeployStateFailed {
		return ""
	}
	newest := f.Deploys[refs[0]]
	for i := range live {
		if !deployStart(newest).After(deployStart(live[i].rec)) {
			return ""
		}
	}
	return refs[0]
}

// deployRerun is deploys/rerun (#8766, Try Again): the failed jobs of the Actions run that made
// the deploy, run again. Only GitHub's deploys name a run that can be run again.
func (d *Daemon) deployRerun(ctx context.Context, ref string) (wire.ForgeDone, error) {
	const method = "deploys/rerun"
	d.deployBookMu.Lock()
	rec, ok := d.deploysFileLocked().Deploys[ref]
	d.deployBookMu.Unlock()
	if !ok {
		return wire.ForgeDone{}, Invalid("%s: no deploy %s on this machine", method, ref)
	}
	repo, _ := deployRepo(ref)
	url := deref(rec.Deploy.URL)
	m := actionsRun.FindStringSubmatch(url)
	if repo.forge != "github" || m == nil {
		return wire.ForgeDone{}, Invalid("%s: this deploy's job cannot be run again from here; open it on %s", method, rec.Deploy.System)
	}
	run, err := strconv.Atoi(m[1])
	if err != nil {
		return wire.ForgeDone{}, Invalid("%s: %s names no run", method, url)
	}
	gh, err := d.forgeGitHub()
	if err != nil {
		return wire.ForgeDone{}, err
	}
	out, err := gh.RerunFailed(ctx, repo.path, run)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	done, _ := out["url"].(string)
	if done == "" {
		done = url
	}
	return wire.ForgeDone{URL: optional(done), Reran: new(int64(1))}, nil
}
