package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The Multiplier (#3903): multiplier/state, which the Mac window asks on each open, and
// multiplier/changed, told when a PR the agents worked on merges or a revert merges. With a
// control plane the figure is the person's over all their machines (multiplier/count, kept
// there by their lineage objects' tags); with none, or when it cannot answer, it is this
// machine's, from its merges in the cost ledger, kept as they happen so an ask reads no
// file and walks no graph. The baseline is the person's (#3991): their PRs a week and line in
// the display preferences, sent with multiplier/count so every machine counts the same.

// multiplierPatience is how long an ask of the control plane may take.
const multiplierPatience = 5 * time.Second

// The person's baseline in the display preferences (#3991), from Settings ▸ Cost ▸
// Multiplier: a number, and the line under the figures. Absent is the default.
const (
	multiplierPRsPerWeekKey = "multiplierPRsPerWeek"
	multiplierLineKey       = "multiplierLine"
)

// multiplierBaseline is the person's baseline, from the display preferences.
func (d *Daemon) multiplierBaseline() wire.MultiplierBaseline {
	prefs := d.preferences()
	var prs float64
	var line string
	// Absent, or of the wrong kind, is the default (above).
	_ = json.Unmarshal(prefs[multiplierPRsPerWeekKey], &prs)
	_ = json.Unmarshal(prefs[multiplierLineKey], &line)
	return lineage.BaselineOf(prs, line)
}

// multiplierState is multiplier/state.
func (d *Daemon) multiplierState(ctx context.Context) wire.Multiplier {
	now := nowFunc()
	b := d.multiplierBaseline()
	m, ok := d.multiplierOfControl(ctx, b)
	if ok {
		// The line is this host's to say; the control plane counts with the figure only.
		m.Baseline.Line = b.Line
	} else {
		d.workMu.Lock()
		merges := d.multiplierMergesLocked()
		m = lineage.MultiplierOf(merges, now, b)
		m.BestWeek = lineage.BestWeekOf(merges, now, time.Local, b)
		m.FirstMergeAt = lineage.FirstMergeOf(merges)
		d.workMu.Unlock()
	}
	m.AgentsWorking = d.agentsWorking()
	m.MostAtOnce = d.mostAtOnce()
	return m
}

// projectMultiplier is multiplier/state for one project (#8773): this machine's merges in the
// repos of the project's folders, and its agents working there. The control plane's count and
// the record of most agents at once are the person's over every project, so it has neither.
func (d *Daemon) projectMultiplier(project string) wire.Multiplier {
	now := nowFunc()
	b := d.multiplierBaseline()
	repos := d.projectRepos(project)
	d.workMu.Lock()
	nodes := d.costLedgerLocked().Nodes
	merges := map[wire.LineageNode]lineage.Merge{}
	for n, m := range d.multiplierMergesLocked() {
		if repos.has(mergeRepo(nodes, n)) {
			merges[n] = m
		}
	}
	d.workMu.Unlock()
	m := lineage.MultiplierOf(merges, now, b)
	m.BestWeek = lineage.BestWeekOf(merges, now, time.Local, b)
	m.FirstMergeAt = lineage.FirstMergeOf(merges)
	var working int64
	projects := projectsOfFolders{}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if (a.State == wire.AgentStateStarting || a.State == wire.AgentStateRunning) && projects.of(&a) == project {
			working++
		}
	}
	m.AgentsWorking = working
	return m
}

// mostAtOnce is the time history's record of agents in a turn at once (#3988), nil when
// none has run.
func (d *Daemon) mostAtOnce() *int64 {
	d.timeMu.Lock()
	defer d.timeMu.Unlock()
	rec := d.timeLocked().Records.MostAgents
	if rec == nil || rec.Value < 1 {
		return nil
	}
	n := int64(rec.Value)
	return &n
}

// multiplierOfControl is the control plane's count against b, when this machine has one and
// it answered.
func (d *Daemon) multiplierOfControl(ctx context.Context, b wire.MultiplierBaseline) (wire.Multiplier, bool) {
	ask := d.askControl.Load()
	if ask == nil {
		return wire.Multiplier{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, multiplierPatience)
	defer cancel()
	raw, err := (*ask)(ctx, wire.CallMultiplierCount.Name, wire.MultiplierCountParams{TimeZone: zoneName(), PrsPerWeek: &b.PrsPerWeek})
	var m wire.Multiplier
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil {
		log.Printf("multiplier/count: this machine's own figure instead: %v", err)
		return wire.Multiplier{}, false
	}
	return m, true
}

// agentsWorking is this machine's agents with a turn starting or running.
func (d *Daemon) agentsWorking() int64 {
	var n int64
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if a.State == wire.AgentStateStarting || a.State == wire.AgentStateRunning {
			n++
		}
	}
	return n
}

// multiplierMergesLocked is this machine's merges, all of them for the best week (#3988),
// counted from the ledger the first time and kept by noteMergeLocked after.
func (d *Daemon) multiplierMergesLocked() map[wire.LineageNode]lineage.Merge {
	if d.multiplierMerges == nil {
		d.refreshCostLinksLocked()
		d.multiplierMerges = lineage.Merges(ledgerNodes(d.costLedgerLocked()), lineage.AllMerges)
	}
	return d.multiplierMerges
}

// noteMergeLocked keeps how c, a PR whose outcome just changed, counts, and says whether it
// is a merge or a merged revert the agents worked on: one that changes the figure. A session's
// links to it say so, as its sessions are only refreshed for a send.
func (d *Daemon) noteMergeLocked(c wire.LineageCostNode) bool { //nolint:gocritic // hugeParam: the body changes its own copy
	merges := d.multiplierMergesLocked()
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

// baselineChanged tells every client the figure against the person's new baseline (#3991),
// away from the caller, when change, a preferences/set, has a baseline key.
func (d *Daemon) baselineChanged(change map[string]wire.JSONValue) {
	_, prs := change[multiplierPRsPerWeekKey]
	_, line := change[multiplierLineKey]
	if !prs && !line {
		return
	}
	d.goJob("multiplier/changed", func() {
		Broadcast(d, wire.NotifyMultiplierChanged, d.multiplierState(d.ctx))
	})
}

// multiplierChanged tells every client the figure after pr merged, away from the caller.
// With a control plane, the work goes to it first, so its count has the merge.
func (d *Daemon) multiplierChanged(pr wire.LineageNode) {
	d.goJob("multiplier/changed", func() {
		if d.askControl.Load() != nil {
			d.sendReport()
		}
		m := d.multiplierState(d.ctx)
		m.ChangedBy = &pr
		m.Projects = d.projectsOfRepo(lineage.RepoOf(pr))
		Broadcast(d, wire.NotifyMultiplierChanged, m)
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
