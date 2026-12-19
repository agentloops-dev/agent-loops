package agentsd

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
)

type githubIssueWalker interface {
	WalkRepoIssues(ctx context.Context, repo string, visit func(number int, state, body string, labels []string, hasParent bool)) error
}

func (d *Daemon) sweepOrphanIssues() {
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Minute)
	defer cancel()
	scope := (githubForge{d: d}).scopeOf(d.folderPaths())
	if scope.Empty() {
		return
	}
	gh, err := d.forgeGitHubKept()
	if err != nil {
		return
	}
	walker, ok := gh.(githubIssueWalker)
	if !ok {
		return
	}
	for _, name := range scope.repos {
		if ctx.Err() != nil {
			log.Printf("orphan issue sweep: %v before %s", ctx.Err(), name)
			return
		}
		repo := forgeRepo{"github", name}
		err := d.sweepRepoOrphans(ctx, walker, repo, func(number int) {
			log.Printf("orphan issue sweep: %s matches no lane", repo.issue(number).Ref)
		})
		if err != nil {
			log.Printf("orphan issue sweep: incomplete scan of %s: %v", name, err)
		}
	}
}

func (d *Daemon) sweepRepoOrphans(ctx context.Context, gh githubIssueWalker, repo forgeRepo, report func(number int)) error {
	_, lanes := d.issuePlanningDocs(repo, d.lineage())
	return gh.WalkRepoIssues(ctx, repo.path, func(number int, state, body string, labels []string, hasParent bool) {
		issue := issueLaneInput{repo: repo, state: state, labels: labels, hasParent: &hasParent}
		if !d.laneFilters.issueHasLane(&issue, body, lanes) {
			report(number)
		}
	})
}

func (c *laneFilterCache) issueHasLane(issue *issueLaneInput, body string, lanes []lineage.Snapshot) bool {
	for i := range lanes {
		lane := &lanes[i]
		if match, _ := c.matchIssueLane(issue, *lane); match {
			return true
		}
	}
	for line := range strings.Lines(body) {
		raw, ok := strings.CutPrefix(strings.TrimSpace(line), "Lane:")
		if !ok {
			continue
		}
		ref, err := issuePlanningRef(strings.TrimSpace(raw), lineage.KindLane)
		if err == nil && slices.ContainsFunc(lanes, func(lane lineage.Snapshot) bool { return lane.Ref == ref }) {
			return true
		}
	}
	return false
}
