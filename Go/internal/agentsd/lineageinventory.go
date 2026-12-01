package agentsd

import (
	"context"
	"errors"
	"log"
	"maps"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	lineageInventoryEvery       = time.Hour
	lineageInventoryRetry       = 15 * time.Minute
	lineageInventoryPageGap     = 5 * time.Second // At most 12 page requests in any minute per daemon.
	lineageInventoryPageTimeout = 30 * time.Second
)

type lineageInventorySchedule struct {
	due     time.Time
	backoff time.Duration
}

func (s *lineageInventorySchedule) finished(now time.Time, err error) {
	if err == nil {
		*s = lineageInventorySchedule{due: now.Add(lineageInventoryEvery)}
		return
	}
	s.backoff = min(lineageInventoryEvery, max(lineageInventoryRetry, 2*s.backoff))
	s.due = now.Add(s.backoff)
}

type githubLineageInventory struct {
	nextRequest time.Time
}

func (d *Daemon) pollGitHubLineageInventory(ctx context.Context) {
	timer := time.NewTimer(lineagePollEvery)
	defer timer.Stop()
	schedule := map[string]lineageInventorySchedule{}
	var inventory githubLineageInventory
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		d.scanDueGitHubInventories(ctx, schedule, &inventory)
		timer.Reset(max(time.Minute, time.Until(inventory.nextRequest)))
	}
}

func (d *Daemon) scanDueGitHubInventories(ctx context.Context, schedule map[string]lineageInventorySchedule, inventory *githubLineageInventory) {
	scope := (githubForge{d: d}).scopeOf(d.folderPaths())
	maps.DeleteFunc(schedule, func(repo string, _ lineageInventorySchedule) bool { return scope.folderOf[repo] == "" })
	var snapshots []lineage.Snapshot
	for _, repo := range scope.repos {
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		entry := schedule[repo]
		if now.Before(entry.due) {
			continue
		}
		if snapshots == nil {
			snapshots = d.lineage().Snapshots()
		}
		source := wire.ForgeSource{Source: "github:" + strings.ToLower(repo), Forge: "github", Kinds: []string{lineage.KindIssue, lineage.KindPR}}
		err := d.reconcileLineageInventory(ctx, source, snapshots, now, inventory)
		entry.finished(time.Now(), err)
		schedule[repo] = entry
		if err != nil && ctx.Err() == nil {
			log.Printf("lineage GitHub inventory: %s: %v", repo, err)
		}
		var limited *githubmcp.GitHubError
		if errors.As(err, &limited) && limited.Kind == githubmcp.RateLimited {
			// The other GitHub repositories share this connection's allowance.
			return
		}
	}
}

func (i *githubLineageInventory) wait(ctx context.Context) error {
	if delay := time.Until(i.nextRequest); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

func (i *githubLineageInventory) pageFinished(err error) {
	delay := lineageInventoryPageGap
	var limited *githubmcp.GitHubError
	if errors.As(err, &limited) && limited.Kind == githubmcp.RateLimited {
		delay = max(delay, time.Duration(limited.RetryAfterMs)*time.Millisecond)
	}
	i.nextRequest = time.Now().Add(delay)
}
