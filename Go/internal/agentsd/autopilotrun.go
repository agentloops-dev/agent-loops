package agentsd

import (
	"context"
	"log"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Autopilot's loop (#5899, #10152). While a folder's mode is not off, the daemon reads forge/next
// and starts one lane a run for the top ready issue that has no session, at or above the minimum
// priority and with any one of the folder's labels, within the folder's helper limits and the
// machine's capacity (autopilotlanes.go). It starts no lead: there are no epics (#10152). Each
// issue that waits says why in autopilot/status (autopilotNote). While main has been red too
// long, it starts nothing (#5902).

var (
	// autopilotEvery is the longest between two runs; autopilotLeast the shortest.
	autopilotEvery = 10 * time.Minute
	autopilotLeast = time.Minute
)

// autopilotWakes are the events that start a run (forge changes are the poll's).
var autopilotWakes = map[string]bool{
	"forge.changed": true, "agent.ended": true, "machine.ok": true, "pr.merged": true,
}

// These are the Reason of a row that waits, in the words of AutopilotRow.reason.
const (
	autopilotLimitRunning = "limit running"
	autopilotOnHold       = "on hold"
	autopilotMainRedWait  = "main red"
	autopilotOneARun      = "one lane a run"
	autopilotNoPriority   = "no priority"
)

// startAutopilot runs the loop until the daemon stops: on an event of autopilotWakes and every
// autopilotEvery, never twice within autopilotLeast. newWith makes d.autopilotKick (#8858).
func (d *Daemon) startAutopilot() {
	d.goLoop("autopilot", func(ctx context.Context) {
		tick := time.NewTicker(autopilotEvery)
		defer tick.Stop()
		last := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-d.autopilotKick:
			}
			if wait := autopilotLeast - time.Since(last); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			last = time.Now()
			d.autopilotRun(ctx)
		}
	})
}

// autopilotHear wakes the loop for an event of autopilotWakes.
func (d *Daemon) autopilotHear(e *wire.Event) {
	if d.autopilotKick == nil || !autopilotWakes[e.Name] {
		return
	}
	select {
	case d.autopilotKick <- struct{}{}:
	default:
	}
}

// autopilotRun is one run: each folder whose mode is not off.
func (d *Daemon) autopilotRun(ctx context.Context) {
	for _, p := range d.Store.Folders() {
		mode := autopilotModeOf(&p)
		if mode == wire.AutopilotModeOff || ctx.Err() != nil {
			continue
		}
		folder := store.FolderPath(p.Folder)
		d.autopilotMainCheck(folder)
		d.autopilotLanes(ctx, folder, mode, autopilotLabelsOf(&p))
	}
}

// autopilotMainCheck pauses the folder when its main has been red too long (#5902), and resumes
// it when main is green. The lanes read the paused row it writes.
func (d *Daemon) autopilotMainCheck(folder string) {
	since, red := d.autopilotMainRed(folder)
	if red {
		d.autopilotPause(folder, autopilotMainRef, autopilotMainWords(since))
	} else if d.autopilotRowState(folder, autopilotMainRef) == wire.AutopilotRowStatePaused {
		_, err := d.autopilotClearPause(folder, autopilotMainRef)
		if err != nil {
			log.Printf("autopilot: %s: %v", folder, err)
		}
	}
}

// autopilotNoPriorityRank is the rank of an issue with no priority. It is under the lowest
// priority, and Autopilot never starts it, whatever the minimum (#10209).
var autopilotNoPriorityRank = itemPriorityRank(&wire.ForgeItem{})

// autopilotAllows says the mode lets an issue of this priority rank start. An issue with no
// priority never starts (#10209).
func autopilotAllows(mode wire.AutopilotMode, priorityRank int) bool {
	return mode != wire.AutopilotModeOff && priorityRank != autopilotNoPriorityRank &&
		priorityRank <= itemPriorityRank(&wire.ForgeItem{Priority: new(string(mode))})
}

// autopilotRoom is what the folder and the machine allow.
type autopilotRoom struct {
	limit    bool // the helper limits have no place for a lane
	capacity wire.CapacityLevel
	mainRed  bool // main has been red for too long (#5902)
}

// wait is why the room has no place for a start: main's pause, the helper limits or the machine's capacity; "" when it has one.
func (r autopilotRoom) wait() string {
	switch {
	case r.mainRed:
		return autopilotMainRedWait
	case r.limit:
		return autopilotLimitRunning
	case r.capacity == wire.CapacityLevelNear:
		return "capacity near"
	case r.capacity == wire.CapacityLevelFull:
		return "capacity full"
	}
	return ""
}

// autopilotRepair writes the started row of each live lane that Autopilot started and whose row
// says nothing of it (#8113, the model's RepairRow). startFor saves the session before
// autopilotNote writes the row: a crash between them leaves the lane running with no started row
// and no autopilot.started event, and no later run picks its issue again, because the session
// takes it. The note raises the event once, as the row was not started.
func (d *Daemon) autopilotRepair(folder string) {
	m, err := d.autopilotFile.Read()
	if err != nil {
		return
	}
	noted := map[string]bool{}
	for _, r := range m[folder].Rows {
		if r.State == wire.AutopilotRowStateStarted && r.Session != nil {
			noted[string(*r.Session)] = true
		}
	}
	for _, a := range d.Store.LiveAgentsIn(folder) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if !isAutopilotLane(&a) || noted[string(a.ID)] {
			continue
		}
		ref := autopilotLaneRef(&a)
		if ref == "" {
			continue
		}
		id := a.ID
		row := wire.AutopilotRow{Ref: ref, Kind: wire.AutopilotRowKindLane, State: wire.AutopilotRowStateStarted, Session: &id}
		if err := d.autopilotNote(folder, row); err != nil {
			log.Printf("autopilot: %s: %v", folder, err)
		}
	}
}

// autopilotLaneRef is the ref of the issue a lane works on, as its row names it; "" for none.
func autopilotLaneRef(a *wire.Agent) string {
	for i := range a.WorksOn {
		ref := &a.WorksOn[i]
		if ref.Ref.Key.ItemKind == "issue" {
			return refNode(&ref.Ref).Ref
		}
	}
	return ""
}
