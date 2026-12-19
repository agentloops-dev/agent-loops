package agentsd

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What a host does with the agents the last one left working (DaemonCore+Recovery): each
// is said to have stopped with the daemon, and then picked back up, most recent first and
// two at a time, with words that say what happened, unless picking it up has taken the
// daemon down three times in a row: before the picked-up turn began, which clears the count
// (#8435).

const pickUpsBeforeLeavingAlone = 3

// importedNote is RuntimeNote.imported.
const importedNote = "This agent was made under another Dragon Rider set-up and copied here, so it is shown but never run here: its conversation and its folder belong to that set-up."

// refuseToRun is DaemonCore.refuseToRun: an agent copied in from another set-up is never run.
func (d *Daemon) refuseToRun(a *wire.Agent) error {
	if err := handoffRefusal(a); err != nil {
		return err
	}
	if a.PredecessorID != nil {
		if !d.allowanceFirstTurnAccepted(a) {
			return Invalid("Check the earlier session before sending more work to this replacement.")
		}
	}
	if a.MadeInRoot != nil && *a.MadeInRoot != d.Store.RootID {
		return &Error{Code: wire.FailureImportedAgent, Message: importedNote}
	}
	return nil
}

type recoveryState struct {
	resumeMu    sync.Mutex
	interrupted map[wire.UUID]wire.AgentState
	resuming    map[wire.UUID]bool
	// cutOff is the agents this host's clean stop cut off in a turn, with their state
	// before (#1605).
	cutOff map[wire.UUID]wire.AgentState
	// stoppedAt and the recovery lists are saved together under resumeMu.
	stoppedAt *wire.Date
}

// noteCutOff saves the recovery entry before the turn saves daemonGone. launchd can
// kill the host before Shutdown finishes waiting for other jobs (#8255).
func (d *Daemon) noteCutOff(id wire.UUID, was wire.AgentState) {
	switch was { //nolint:exhaustive // the default takes the other values
	case wire.AgentStateStarting, wire.AgentStateRunning, wire.AgentStateWaitingOnUser:
	case wire.AgentStateFinished:
		// A wake can start a new turn while the saved state still says Finished.
		was = wire.AgentStateRunning
	default:
		return
	}
	d.resumeMu.Lock()
	defer d.resumeMu.Unlock()
	if d.cutOff == nil {
		d.cutOff = map[wire.UUID]wire.AgentState{}
	}
	d.cutOff[id] = was
	d.saveCleanStopLocked()
}

// leftAgent is an agent the last host left working, and the state it was in.
type leftAgent struct {
	a   wire.Agent
	was wire.AgentState
	// ended is whether the last host already wrote it stopped with the daemon (a clean stop).
	ended bool
}

func pickUps(a *wire.Agent) int64 {
	if a.RestartPickUps == nil {
		return 0
	}
	return *a.RestartPickUps
}

func mayBePickedUp(a *wire.Agent) bool {
	return stoppedWithTheDaemon(a) && pickUps(a) < pickUpsBeforeLeavingAlone
}

// recover is DaemonCore.recover's part for agents: called before any client connects.
func (d *Daemon) recover() {
	d.resumeMu.Lock()
	d.interrupted, d.resuming, d.cutOff = map[wire.UUID]wire.AgentState{}, map[wire.UUID]bool{}, map[wire.UUID]wire.AgentState{}
	d.resumeMu.Unlock()
	// Parent notices a cut-off turn took (#7538): cleared, or told again with the next turn.
	d.recoverNotices()
	left := d.recoverLeftWorking()
	// Those a clean stop cut off in a turn, which it wrote stopped with the daemon (#1605).
	alive := d.readAlive()
	if alive != nil {
		for id, was := range alive.CutOff {
			a := d.Store.Agent(id)
			if a == nil || (a.PredecessorID != nil && !d.allowanceFirstTurnAccepted(a)) || !stoppedWithTheDaemon(a) {
				continue
			}
			left = append(left, leftAgent{a: *a, was: was, ended: true})
		}
	}
	sort.SliceStable(left, func(i, j int) bool { return left[i].a.LastActivityAt > left[j].a.LastActivityAt })
	for _, l := range left { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if l.a.PredecessorID == nil || d.allowanceFirstTurnAccepted(&l.a) {
			d.recoverStopLeftAgent(&l)
		}
	}
	// Those a start before this one told why they stopped, and died before it picked them up
	// (#4917): picked up now, with nothing said again.
	if alive != nil {
		d.recoverPickUpAgain(alive)
	}
}

// recoverLeftWorking stops each agent made under another set-up, and is each other agent
// that the store says was starting, running or waiting on the person.
func (d *Daemon) recoverLeftWorking() []leftAgent {
	var left []leftAgent
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: the body changes its own copy
		// Made under another set-up and copied here: shown, never run (stampOrImport).
		if a.State != wire.AgentStateArchived && a.MadeInRoot != nil && *a.MadeInRoot != d.Store.RootID &&
			(a.EndedReason == nil || *a.EndedReason != wire.EndedReasonImported) {
			d.change(a.ID, func(a *wire.Agent) {
				a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonImported)
				a.EventWait, a.PendingMove, a.ArchiveRequest, a.AfterTurn = nil, nil, nil, nil
				a.ArchiveWhy = nil
			})
			d.record(a.ID, runtimeNote(importedNote))
			continue
		}
		switch a.State {
		case wire.AgentStateStarting, wire.AgentStateRunning, wire.AgentStateWaitingOnUser:
			left = append(left, leftAgent{a: a, was: a.State})
		case wire.AgentStateFinished, wire.AgentStateStopped, wire.AgentStateArchived, wire.AgentStateQueued:
			// Nothing to do for these.
		}
	}
	return left
}

// recoverStopLeftAgent says why an agent left working stopped, marks it stopped with the
// daemon (when the last host did not), and puts it on the list to pick up when it may be.
func (d *Daemon) recoverStopLeftAgent(l *leftAgent) {
	a := l.a
	if l.was == wire.AgentStateWaitingOnUser && !waitedOnEvent(&a) {
		d.record(a.ID, runtimeNote(questionWentUnanswered))
	}
	d.record(a.ID, runtimeNote("This agent was working when the daemon stopped, so it stopped too."))
	if n := pickUps(&a); n >= pickUpsBeforeLeavingAlone {
		d.record(a.ID, runtimeNote(fmt.Sprintf("Not picked back up: the app stopped %d times in a row while picking this conversation up, so picking it up may be what stops it. Send it a message to pick it up yourself.", n)))
	}
	after := d.Store.Agent(a.ID)
	if !l.ended {
		after = d.change(a.ID, func(a *wire.Agent) {
			a.State, a.EndedReason, a.ArchivedReason = wire.AgentStateStopped, reason(wire.EndedReasonDaemonGone), nil
		})
		d.record(a.ID, stateChanged(wire.AgentStateStopped, reason(wire.EndedReasonDaemonGone)))
	}
	if after != nil && mayBePickedUp(after) && after.Purpose == nil {
		d.resumeMu.Lock()
		d.interrupted[a.ID] = l.was
		d.resumeMu.Unlock()
	}
}

// recoverPickUpAgain puts on the list to pick up each agent that the last start said it
// would pick up, when it still may be and is not on the list.
func (d *Daemon) recoverPickUpAgain(alive *daemonAlive) {
	for id, was := range alive.PickUp {
		a := d.Store.Agent(id)
		if a == nil || (a.PredecessorID != nil && !d.allowanceFirstTurnAccepted(a)) || !stoppedWithTheDaemon(a) || !mayBePickedUp(a) || a.Purpose != nil {
			continue
		}
		d.resumeMu.Lock()
		if _, already := d.interrupted[id]; !already {
			d.interrupted[id] = was
		}
		d.resumeMu.Unlock()
	}
}

func stoppedWithTheDaemon(a *wire.Agent) bool {
	return a.State == wire.AgentStateStopped && a.EndedReason != nil && *a.EndedReason == wire.EndedReasonDaemonGone
}

func (d *Daemon) resumingNow() []wire.UUID {
	d.resumeMu.Lock()
	defer d.resumeMu.Unlock()
	out := make([]wire.UUID, 0, len(d.resuming))
	for id := range d.resuming {
		out = append(out, id)
	}
	return out
}

// waitedOnEvent is whether the agent was waiting on an event or a lease's line (#8436):
// its wait is open, or ended over the restart (a deadline that passed while the app was
// down) with the prompt that says so still queued. Such a session asked nothing, whatever
// its state said.
func waitedOnEvent(a *wire.Agent) bool {
	w := a.EventWait
	if w == nil {
		return false
	}
	if w.Ending == nil {
		return true
	}
	for _, p := range a.QueuedPrompts {
		if w.ResumePromptID != nil && p.ID == *w.ResumePromptID {
			return true
		}
	}
	return false
}

// wordsAboutTheRestart is what a picked-up agent is told first. a is the agent now, after
// resumeEventWaits: a wait open over the restart is still there.
func wordsAboutTheRestart(was wire.AgentState, a *wire.Agent) string {
	if was == wire.AgentStateStarting {
		return "(The app restarted before this conversation had begun, so nothing you were asked has reached you until now. There is no history above this — start the work from here.)"
	}
	if a != nil && waitedOnEvent(a) {
		return wordsAboutTheRestartInAWait(a.EventWait)
	}
	if was == wire.AgentStateWaitingOnUser {
		return "(The app restarted while you were waiting for an answer, so the turn you were in the middle of was cut off and the question you had asked went with it. Everything above is still yours. Ask it again if you still need it; otherwise carry on from where you left off, checking what you had actually finished rather than assuming the last thing you tried worked.)"
	}
	return "(The app restarted while you were working, so the turn you were in the middle of was cut off. Everything above is still yours. Carry on from where you left off, checking what you had actually finished rather than assuming the last thing you tried worked.)"
}

// wordsAboutTheRestartInAWait is the restart's words for an agent that was waiting on an
// event or a lease (#8436): it asked no question; it is told if what it waits on was caught
// up after the restart, and to check the state and wait again when it needs to.
func wordsAboutTheRestartInAWait(w *wire.EventWait) string {
	words := "(The app restarted while you were waiting for " + waitLabel(w) + ", so the turn you were in the middle of was cut off. You had asked no question, so there is nothing to ask again."
	names := make([]string, 0, len(w.Patterns))
	var missing []string
	for _, p := range w.Patterns {
		names = append(names, p.Name)
		if !caughtUpAfterRestart(p.Name) {
			missing = append(missing, p.Name)
		}
	}
	switch {
	case len(names) == 0:
	case len(missing) == 0:
		words += " What you wait on was caught up after the restart: " + strings.Join(names, ", ") + "."
	default:
		words += " Events while the app was down may be missing: " + strings.Join(missing, ", ") + "."
	}
	if w.Ending == nil {
		words += " The wait is still open: you are started again when it happens."
	} else {
		words += " The wait has ended: the next message says how."
	}
	return words + " Check the state of what you were waiting for now (for example the branch, the PR or the lease) and wait again with wait_for_event if you still need to; otherwise carry on from where you left off.)"
}

// PickUpAfterRestart picks the interrupted agents back up, once the host serves: every one
// said to be resuming at once, then two at a time, most recent first.
func (d *Daemon) PickUpAfterRestart() {
	// A host that its control plane forgot picks nobody up (#4985): they stay on the
	// list for a start that is a member again.
	if d.notAMember() {
		log.Printf("not a member: %d interrupted agents are not picked up", d.interruptedCount())
		return
	}
	d.resumeMu.Lock()
	var ids []wire.UUID
	for id := range d.interrupted {
		ids = append(ids, id)
		d.resuming[id] = true
	}
	d.resumeMu.Unlock()
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := d.Store.Agent(ids[i]), d.Store.Agent(ids[j])
		return a != nil && b != nil && a.LastActivityAt > b.LastActivityAt
	})
	for _, id := range ids {
		BroadcastIn(d, d.projectOfAgent(id), wire.NotifyAgentResuming, wire.ResumingNotification{AgentID: id, IsResuming: true})
	}
	lanes := make(chan struct{}, 2)
	d.goJob("pick up", func() {
		var wg sync.WaitGroup
		for _, id := range ids {
			lanes <- struct{}{}
			wg.Add(1)
			d.goJob("pick up "+string(id), func() {
				defer func() { <-lanes; wg.Done() }()
				d.pickUp(id)
				d.leaveTheQueue(id)
			})
		}
		wg.Wait()
	})
}

func (d *Daemon) interruptedCount() int {
	d.resumeMu.Lock()
	defer d.resumeMu.Unlock()
	return len(d.interrupted)
}

func (d *Daemon) leaveTheQueue(id wire.UUID) {
	d.resumeMu.Lock()
	was := d.resuming[id]
	delete(d.resuming, id)
	d.resumeMu.Unlock()
	if was {
		BroadcastIn(d, d.projectOfAgent(id), wire.NotifyAgentResuming, wire.ResumingNotification{AgentID: id, IsResuming: false})
	}
}

// pickUp sends the restart words first in the agent's queue, as the person's, so what
// they queued goes with them; the count is written before the words go.
//
// The agent stays on alive.json's list until the turn has begun or the attempt has ended,
// so a host that dies first leaves it for the next start (#4917).
func (d *Daemon) pickUp(id wire.UUID) {
	d.resumeMu.Lock()
	was, ok := d.interrupted[id]
	d.resumeMu.Unlock()
	defer d.pickedUp(id)
	a := d.Store.Agent(id)
	if !ok || a == nil || !mayBePickedUp(a) {
		return
	}
	// A lane whose pull request landed or closed while the host was down is left (#4985).
	if why, ended := d.prEnded(a); ended {
		d.record(id, runtimeNote("Not picked back up: "+why+". Send it a message to pick it up yourself."))
		return
	}
	d.change(id, func(a *wire.Agent) {
		n := pickUps(a) + 1
		a.RestartPickUps = &n
	})
	if err := d.needsSignIn(a.RuntimeID); err != nil {
		why := err.Error()
		if e, ok := err.(*Error); ok {
			why = e.Message
		}
		d.record(id, runtimeNote("Could not pick this agent back up: "+why+" Send it a message to pick it up yourself."))
		return
	}
	l := d.live(id)
	if was == wire.AgentStateStarting && len(a.QueuedPrompts) > 0 {
		l.kick()
	} else if err := d.enqueue(id, wire.QueuedPrompt{ID: store.NewUUID(), Text: wordsAboutTheRestart(was, a), QueuedAt: now(),
		From: wire.PromptOriginPerson}, true); err != nil {
		d.record(id, runtimeNote("Could not pick this agent back up: "+err.Error()+" Send it a message to pick it up yourself."))
		return
	}
	// Two at a time: this lane is free once the turn has begun, or the attempt has ended.
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		l.mu.Lock()
		begun, running := l.session != nil && l.inTurn, l.running
		l.mu.Unlock()
		if begun || !running {
			return
		}
	}
}

// pickedUp takes an agent off the list to pick up, and off alive.json's, unless the host is
// going: the next start still needs the entry in that case.
func (d *Daemon) pickedUp(id wire.UUID) {
	if d.going() {
		return
	}
	d.resumeMu.Lock()
	defer d.resumeMu.Unlock()
	if d.stoppedAt != nil {
		return
	}
	delete(d.interrupted, id)
	d.saveAliveLocked(now())
}

// clearPickUps is a clean shutdown's: no agent was cut off by it.
func (d *Daemon) clearPickUps() {
	list := d.Store.Agents()
	for i := range list {
		a := &list[i]
		if a.RestartPickUps != nil && *a.RestartPickUps != 0 {
			d.agentMu.Lock()
			if b := d.Store.Agent(a.ID); b != nil {
				b.RestartPickUps = nil
				if err := d.Store.Save(*b); err != nil {
					log.Printf("recovery: could not save %s: %v", b.ID, err)
				}
			}
			d.agentMu.Unlock()
		}
	}
}
