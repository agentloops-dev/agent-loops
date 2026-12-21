package agentsd

import (
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// followonHistory is followon/history at now (#10090), of the merged PRs in repos (nil: every
// repo): one sample per PR with the commits added after it opened. Like cycletime/history it
// is counted from the lineage ledger on each ask, so it stores nothing of its own. A PR whose
// count the forge did not say has no sample.
func (d *Daemon) followonHistory(now time.Time, repos repoSet) wire.FollowOnHistory {
	h := wire.FollowOnHistory{Hours: map[string]wire.FollowOnBucket{},
		Days: map[string]wire.FollowOnBucket{}, Now: hourStamp(now), TimeZone: zoneName()}
	firstHour, lastHour := oldestHour(now, usageHoursKept), hourStamp(now)
	firstDay, lastDay := oldestDay(now, usageDaysKept), dayStamp(now)
	since := wire.DateOf(now.AddDate(0, 0, -usageDaysKept))

	d.workMu.Lock()
	defer d.workMu.Unlock()
	for _, n := range d.costLedgerLocked().Nodes { //nolint:gocritic // rangeValCopy: a map value cannot be read by pointer
		if n.Node.Kind != lineage.KindPR || n.FollowOnCommits == nil || n.EndedAt == nil || *n.EndedAt < since ||
			n.Outcome == nil || *n.Outcome != lineage.OutcomeMerged {
			continue
		}
		repo := deref(n.Repo)
		if repo == "" {
			repo = lineage.RepoOf(n.Node)
		}
		if !repos.has(repo) {
			continue
		}
		s := wire.FollowOnSample{Commits: *n.FollowOnCommits, Repo: repo}
		at := n.EndedAt.Time()
		if hour := hourStamp(at); hour >= firstHour && hour <= lastHour {
			b := h.Hours[hour]
			b.Samples = append(b.Samples, s)
			h.Hours[hour] = b
		}
		if day := dayStamp(at); day >= firstDay && day <= lastDay {
			b := h.Days[day]
			b.Samples = append(b.Samples, s)
			h.Days[day] = b
		}
	}
	return h
}
