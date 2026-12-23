package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// followon.rising and followon.steady (#10094): the follow-on commits figure (#10090) of a
// folder's repository grew, or came back. Once a day, for each folder that pushes to a forge
// repository, the daemon takes the mean follow-on commits per merged PR over the last
// recentDays and over the baselineDays before them, from the same lineage ledger as the
// report, and raises:
//
//   - followon.rising once per crossing: the recent mean is more than risePercent above the
//     baseline, with at least minPRs merged PRs in each window (fewer is noise);
//   - followon.steady when a rising folder comes back to within steadyPercent of its
//     baseline, so a figure that hovers at the line does not flap (machine.disk_low's pair).
//
// A window with too few PRs changes nothing. The numbers are the folder's, under
// "followOnTrend" in .agents/folder.json; a key that is missing or not a positive number
// takes its default. The only thing kept is each folder's last state (rising or not), in
// <root>/follow-on/state.json.
//
// Decided: the scope is the folder (as ci.slowed's), with repo in the details and as the
// filter, because a workflow is a folder's and runs where the work is. Alex can overrule.

const (
	followOnRisingName = "followon.rising"
	followOnSteadyName = "followon.steady"
	followOnCheckEvery = 24 * time.Hour
	// followOnFirstCheck waits for the start's own work, and for the ledger to be read.
	followOnFirstCheck = 5 * time.Minute
	// followOnFoldersKept bounds state.json: past it, entries go (a folder that goes is
	// steady again, and raises followon.rising anew at its next crossing).
	followOnFoldersKept = 1000
)

// followOnTrend is a folder's thresholds (.agents/folder.json "followOnTrend").
type followOnTrend struct {
	RisePercent   float64 `json:"risePercent"`
	SteadyPercent float64 `json:"steadyPercent"`
	RecentDays    int     `json:"recentDays"`
	BaselineDays  int     `json:"baselineDays"`
	MinPRs        int     `json:"minPRs"`
}

func defaultFollowOnTrend() followOnTrend {
	return followOnTrend{RisePercent: 25, SteadyPercent: 10, RecentDays: 7, BaselineDays: 28, MinPRs: 20}
}

// followOnTrendIn is the thresholds in a folder.json, each missing or bad one at its default.
// The windows together stay within the days the ledger keeps.
func followOnTrendIn(m map[string]any) followOnTrend {
	t := defaultFollowOnTrend()
	v, ok := m["followOnTrend"]
	if !ok {
		return t
	}
	var got followOnTrend
	if b, err := json.Marshal(v); err != nil || json.Unmarshal(b, &got) != nil {
		return t
	}
	if got.RisePercent > 0 {
		t.RisePercent = got.RisePercent
	}
	if got.SteadyPercent > 0 && got.SteadyPercent < t.RisePercent {
		t.SteadyPercent = got.SteadyPercent
	} else if t.SteadyPercent >= t.RisePercent {
		t.SteadyPercent = t.RisePercent / 2
	}
	if got.RecentDays > 0 {
		t.RecentDays = got.RecentDays
	}
	if got.BaselineDays > 0 {
		t.BaselineDays = got.BaselineDays
	}
	if got.MinPRs > 0 {
		t.MinPRs = got.MinPRs
	}
	if t.RecentDays+t.BaselineDays > usageDaysKept {
		t.RecentDays, t.BaselineDays = 7, usageDaysKept-7
	}
	return t
}

// followOnState is <root>/follow-on/state.json: the folders whose figure is rising now.
type followOnState struct {
	// Rising is by folder path: when followon.rising was raised for it.
	Rising map[string]time.Time `json:"rising"`
}

type followOnBook struct {
	followOnMu   sync.Mutex
	followOnFile *followOnState
}

func (d *Daemon) followOnStatePath() string {
	return filepath.Join(d.Store.Loc.Root, "follow-on", "state.json")
}

func (d *Daemon) followOnStateLocked() *followOnState {
	if d.followOnFile == nil {
		f := &followOnState{}
		readStore(d.followOnStatePath(), f, "each folder's follow-on trend starts again as steady")
		if f.Rising == nil {
			f.Rising = map[string]time.Time{}
		}
		d.followOnFile = f
	}
	return d.followOnFile
}

func (d *Daemon) saveFollowOnStateLocked(folders []string) {
	f := d.followOnStateLocked()
	keep := map[string]bool{}
	for _, p := range folders {
		keep[p] = true
	}
	for p := range f.Rising {
		if !keep[p] {
			delete(f.Rising, p)
		}
	}
	for p := range f.Rising {
		if len(f.Rising) <= followOnFoldersKept {
			break
		}
		delete(f.Rising, p)
	}
	// store-bounds: kind=key-value; count=1000; age=until-deleted; applied=write
	if err := writeStore(d.followOnStatePath(), f); err != nil {
		log.Printf("follow-on trend: state not saved: %v", err)
	}
}

// checkFollowOnEveryDay looks at each folder's trend a few minutes after the start, then daily.
func (d *Daemon) checkFollowOnEveryDay() {
	d.goLoop("follow-on trend", func(ctx context.Context) {
		wait := time.NewTimer(followOnFirstCheck)
		defer wait.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wait.C:
			}
			d.checkFollowOnTrends(nowFunc())
			wait.Reset(followOnCheckEvery)
		}
	})
}

// followOnWindow is one window's PRs: how many, and their mean follow-on commits.
type followOnWindow struct {
	prs  int
	mean float64
}

// followOnWindows is repo's recent and baseline windows at now, from the lineage ledger.
func (d *Daemon) followOnWindows(now time.Time, repo string, t followOnTrend) (recent, baseline followOnWindow) {
	recentFrom := now.AddDate(0, 0, -t.RecentDays)
	baseFrom := recentFrom.AddDate(0, 0, -t.BaselineDays)
	var recentSum, baseSum int64
	want := lineage.FullRepoText(repo)
	d.workMu.Lock()
	for _, n := range d.costLedgerLocked().Nodes { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if n.Node.Kind != lineage.KindPR || n.FollowOnCommits == nil || n.EndedAt == nil ||
			n.Outcome == nil || *n.Outcome != lineage.OutcomeMerged {
			continue
		}
		r := deref(n.Repo)
		if r == "" {
			r = lineage.RepoOf(n.Node)
		}
		if lineage.FullRepoText(r) != want {
			continue
		}
		at := n.EndedAt.Time()
		switch {
		case at.After(now):
		case !at.Before(recentFrom):
			recent.prs++
			recentSum += *n.FollowOnCommits
		case !at.Before(baseFrom):
			baseline.prs++
			baseSum += *n.FollowOnCommits
		}
	}
	d.workMu.Unlock()
	if recent.prs > 0 {
		recent.mean = float64(recentSum) / float64(recent.prs)
	}
	if baseline.prs > 0 {
		baseline.mean = float64(baseSum) / float64(baseline.prs)
	}
	return recent, baseline
}

// followOnFolder is one folder to look at: its repository and its thresholds.
type followOnFolder struct {
	folder string
	repo   forgeRepo
	trend  followOnTrend
}

// checkFollowOnTrends raises followon.rising or followon.steady for each folder whose trend
// crossed a line since the last look. Origins and folder.json are read with no lock held.
func (d *Daemon) checkFollowOnTrends(now time.Time) {
	paths := d.folderPaths()
	var looks []followOnFolder
	for _, folder := range paths {
		repo := d.folderRepo(folder)
		if repo.forge == "" || repo.path == "" {
			continue
		}
		t := defaultFollowOnTrend()
		if m, err := d.approvedConfig(folder); err == nil {
			t = followOnTrendIn(m)
		}
		looks = append(looks, followOnFolder{folder: folder, repo: repo, trend: t})
	}
	d.lookAtFollowOn(now, looks, paths)
}

// lookAtFollowOn is checkFollowOnTrends for the folders given; kept is every folder of this
// machine, so the state drops the ones that went.
func (d *Daemon) lookAtFollowOn(now time.Time, looks []followOnFolder, kept []string) {
	type window struct{ recent, baseline followOnWindow }
	windows := make([]window, len(looks))
	for i := range looks {
		windows[i].recent, windows[i].baseline = d.followOnWindows(now, looks[i].repo.text(), looks[i].trend)
	}
	drafts := make([]wire.EventDraft, 0, len(looks))
	d.followOnMu.Lock()
	st := d.followOnStateLocked()
	changed := false
	for i := range looks {
		l := &looks[i]
		_, rising := st.Rising[l.folder]
		name := followOnCrossing(rising, &l.trend, windows[i].recent, windows[i].baseline)
		switch name {
		case "":
			continue
		case followOnRisingName:
			st.Rising[l.folder] = now
		default:
			delete(st.Rising, l.folder)
		}
		changed = true
		drafts = append(drafts, followOnDraft(name, l.folder, l.repo.path, &l.trend, windows[i].recent, windows[i].baseline, now))
	}
	if changed {
		d.saveFollowOnStateLocked(kept)
	}
	d.followOnMu.Unlock()
	for i := range drafts {
		d.raise(drafts[i])
	}
}

// followOnCrossing is the event a look raises: followon.rising, followon.steady, or "" for
// none. A window with too few PRs says nothing either way.
func followOnCrossing(rising bool, t *followOnTrend, recent, baseline followOnWindow) string {
	if recent.prs < t.MinPRs || baseline.prs < t.MinPRs {
		return ""
	}
	switch {
	case !rising && recent.mean > 0 && recent.mean > baseline.mean*(1+t.RisePercent/100):
		return followOnRisingName
	case rising && recent.mean <= baseline.mean*(1+t.SteadyPercent/100):
		return followOnSteadyName
	}
	return ""
}

func followOnDraft(name, folder, repo string, t *followOnTrend, recent, baseline followOnWindow, now time.Time) wire.EventDraft {
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	window := fmt.Sprintf("%dd against the %dd before", t.RecentDays, t.BaselineDays)
	sentence := fmt.Sprintf("Follow-on commits per PR in %s rose to %s over the last %d days, from %s in the %d days before.",
		repo, num(recent.mean), t.RecentDays, num(baseline.mean), t.BaselineDays)
	if name == followOnSteadyName {
		sentence = fmt.Sprintf("Follow-on commits per PR in %s are back to %s over the last %d days, near %s in the %d days before.",
			repo, num(recent.mean), t.RecentDays, num(baseline.mean), t.BaselineDays)
	}
	return wire.EventDraft{Name: name, At: wire.DateOf(now), Scope: folderScope(folder), Sentence: sentence,
		Details: map[string]string{
			"repo": repo, "current": num(recent.mean), "baseline": num(baseline.mean),
			"prs": strconv.Itoa(recent.prs), "baseline_prs": strconv.Itoa(baseline.prs), "window": window,
		}}
}
