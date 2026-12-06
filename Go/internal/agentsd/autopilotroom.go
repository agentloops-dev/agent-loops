package agentsd

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/citimings"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What autopilot/status says besides the rows (#8278): the room the folder and the machine
// allow now, an over-budget epic's spend against its estimate, and for main red the Fix main
// session and the failed run. Work ▸ Next shows them, so each waiting epic can offer the fix for
// its reason: Show places and Limits… have numbers, Raise estimate… says if a new value resumes
// the epic, and Open Fix main opens something.

// autopilotMostPlaces is how many sessions AutopilotRoom.places names at most.
const autopilotMostPlaces = 20

// autopilotRoomRead is how long autopilot/status waits for the forge's open pull requests.
const autopilotRoomRead = 5 * time.Second

// autopilotStatusFor is autopilot/status for a client: the rows, with the room and what each
// paused row's fix needs.
func (d *Daemon) autopilotStatusFor(ctx context.Context, r wire.AutopilotRequest) (wire.AutopilotStatus, error) {
	st, err := d.autopilotStatus(r)
	if err != nil || st.Mode == wire.AutopilotModeOff {
		return st, err
	}
	folder := store.FolderPath(r.Folder)
	room := d.autopilotRoomOf(ctx, folder)
	st.Room = &room
	d.autopilotFixes(folder, st.Rows)
	return st, nil
}

// autopilotRoomOf is what the folder and the machine allow now: the running sessions started by
// sessions or by Autopilot, the open pull requests and their limit, and
// the machine's capacity. An open-PR count the forge could not give in time is left out.
// The other machines' count is asked again when it is old, as for a start (#8477): a session
// archived on another machine must not stay in places until the next start asks.
func (d *Daemon) autopilotRoomOf(ctx context.Context, folder string) wire.AutopilotRoom {
	read, cancel := context.WithTimeout(ctx, autopilotRoomRead)
	defer cancel()
	open, limit := -1, 0
	var prs sync.WaitGroup
	prs.Go(func() { open, limit = d.autopilotOpenPRs(read, folder) })
	d.countProject(folder)
	running := d.runningHelpers(folder)
	d.queueMu.Lock()
	reserved := d.reservedInLocked(limitScope(folder))
	d.queueMu.Unlock()
	// Older clients expect mostWorking. Keep the old default as display metadata.
	room := wire.AutopilotRoom{
		Working: int64(len(running) + reserved), MostWorking: int64(sessionadmission.DefaultLimits().Working),
		Places: []wire.UUID{}, Capacity: d.capacityLevel(),
	}
	slices.SortStableFunc(running, func(a, b wire.Agent) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	for _, a := range running {
		if len(room.Places) == autopilotMostPlaces {
			break
		}
		room.Places = append(room.Places, a.ID)
	}
	prs.Wait()
	room.MostOpenPRs = int64(limit)
	if open >= 0 {
		n := int64(open)
		room.OpenPRs = &n
	}
	return room
}

// autopilotFixes adds to the rows what their fixes need: an over-budget epic's budget, and for
// main the Fix main session and the newest failed run.
func (d *Daemon) autopilotFixes(folder string, rows []wire.AutopilotRow) {
	var ledger []wire.LineageCostNode
	for i := range rows {
		row := &rows[i]
		if row.State != wire.AutopilotRowStatePaused {
			continue
		}
		switch {
		case row.Ref == autopilotMainRef:
			if id, ok := d.fixMainSession(folder); ok {
				row.Session = &id
			}
			if url := d.autopilotMainRun(folder); url != "" {
				row.URL = &url
			}
		case strings.HasPrefix(row.Reason, "over budget"):
			if ledger == nil {
				ledger = d.autopilotLedger()
			}
			if b, ok := autopilotBudgetOf(ledger, wire.LineageNode{Kind: lineage.KindIssue, Ref: row.Ref}); ok {
				row.Budget = &b
			}
		}
	}
}

// autopilotBudgetOf is an epic's spend against its kept estimate, as OverrunOf counts it, with
// the time at work beside it. False when it has no epic's estimate or nothing is spent.
func autopilotBudgetOf(nodes []wire.LineageCostNode, epic wire.LineageNode) (wire.AutopilotBudget, bool) {
	o, ok := lineage.OverrunOf(nodes, epic)
	if !ok {
		return wire.AutopilotBudget{}, false
	}
	b := wire.AutopilotBudget{Currency: o.Currency, Spent: o.Spent, Estimate: o.Estimate, PauseAt: autopilotOverAt}
	seconds := lineage.Rollup(nodes, epic).Total.WorkingSeconds
	for _, n := range nodes {
		if n.Node.Kind == lineage.KindIssue && n.Parent != nil && *n.Parent == epic.Ref && n.Node != epic {
			seconds += lineage.Rollup(nodes, n.Node).Total.WorkingSeconds
		}
		if n.Node == epic && n.Estimate != nil && n.Estimate.WorkingSeconds != nil {
			b.EstimateSeconds = new(*n.Estimate.WorkingSeconds)
		}
	}
	if seconds > 0 {
		b.SpentSeconds = &seconds
	}
	return b, true
}

// fixMainSession is the folder's newest session of the Fix main workflow that is not archived:
// its label fix-main (.agents/workflows/fix-main.md).
func (d *Daemon) fixMainSession(folder string) (wire.UUID, bool) {
	var best *wire.Agent
	for _, a := range d.Store.LiveAgents() {
		if a.State == wire.AgentStateArchived || folderPath(&a) != folder || !slices.ContainsFunc(a.Labels, func(l wire.SessionLabel) bool { return l.Value == "fix-main" }) {
			continue
		}
		if best == nil || a.CreatedAt > best.CreatedAt {
			best = &a
		}
	}
	if best == nil {
		return "", false
	}
	return best.ID, true
}

// autopilotMainRun is the page of main's newest failed run of the workflow Autopilot watches,
// "" when there is none in the runs read.
func (d *Daemon) autopilotMainRun(folder string) string {
	r := d.folderRepo(folder)
	if r.path == "" || !ciReads(r.forge) {
		return ""
	}
	at := nowFunc()
	runs, err := d.ciTimings().Runs(citimings.Repo{Forge: r.forge, Path: strings.ToLower(r.path)}, at.Add(-autopilotCILook), at.Add(time.Hour))
	if err != nil {
		return ""
	}
	return mainFailedRun(runs, autopilotMainFlow)
}

// mainFailedRun is the URL of the newest failed or timed-out run of workflow on the default
// branch, as mainRedSince reads them.
func mainFailedRun(runs []citimings.Run, workflow string) string {
	var best *citimings.Run
	for i := range runs {
		r := &runs[i]
		if !r.Default || r.Tag || r.Workflow != workflow || r.Event == "pull_request" || r.URL == "" {
			continue
		}
		if r.Conclusion != "failure" && r.Conclusion != "timed_out" {
			continue
		}
		if best == nil || r.Made > best.Made || (r.Made == best.Made && r.Attempt > best.Attempt) {
			best = r
		}
	}
	if best == nil {
		return ""
	}
	return best.URL
}
