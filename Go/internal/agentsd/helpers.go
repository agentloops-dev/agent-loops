package agentsd

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The sessions an agent started (028, #940), as DaemonCore+Helpers keeps them on the Swift
// host: counted against the folder's helper limits, and stopped or archived only by the
// agents above them.

const defaultHelpersNotArchived = agentsettings.DefaultMostNotArchived

// helperTotalIn is the folder's helpers.mostNotArchived, else yours, else the default.
func (d *Daemon) helperTotalIn(folder string) int64 {
	total, _ := d.helperTotalAndSource(folder)
	return total
}

func (d *Daemon) helperTotalAndSource(folder string) (int64, agentsettings.From) {
	return agentsettings.MostNotArchived(d.settingsPair(folder))
}

// helpersIn is the sessions that count in the total (helpers.mostNotArchived): every session
// not archived and not queued, oldest first, who ever started it (#8541): a person, an agent,
// Autopilot, a workflow, a lead too (#8784). Only starts by agents and automation obey the total.
// The ones its agents started on other machines count here too (#2927), and, for a folder in
// a project, those in every folder of the project here and on the other machines (#3281),
// as last counted (countProject).
func (d *Daemon) helpersIn(folder string) []wire.Agent {
	// The project's count goes first: it has each session's state as its machine says it,
	// and uniqueAgents keeps the first of each id, not thereAgents' guess (#5976).
	var out []wire.Agent
	if c, ok := d.projectCountOf(folder); ok {
		// The count can be up to projectCountFresh old: a session this machine keeps as archived
		// is left out of it (#8555), and heardThere forgets one heard archived there.
		for i := range c.helpers {
			a := &c.helpers[i]
			if !archivedHere(d.Store.Agent(a.ID)) {
				out = append(out, *a)
			}
		}
	}
	out = append(out, d.thereAgents(folder)...)
	project := projectOfFolder(folder)
	projects := projectsOfFolders{folder: project}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.State != wire.AgentStateArchived && a.State != wire.AgentStateQueued &&
			(a.PredecessorID == nil || d.allowanceFirstTurnAccepted(&a) || !d.allowanceDispatchBlocked(&a)) &&
			inLimitScope(folder, project, projects, &a) {
			out = append(out, a)
		}
	}
	return sortedByAge(uniqueAgents(out))
}

// archivedHere says this machine's store keeps a as archived: a session moved here, or one the
// count heard of before its archive.
func archivedHere(a *wire.Agent) bool {
	return a != nil && a.State == wire.AgentStateArchived
}

// uniqueAgents is as, each id once: a session this machine's agent started on another
// machine is in thereAgents and in the project's count both.
func uniqueAgents(as []wire.Agent) []wire.Agent {
	seen := map[wire.UUID]int{}
	var out []wire.Agent
	for _, a := range as { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		id := logicalChild(&a)
		if i, ok := seen[id]; ok {
			if allowanceReplacementCount(&a) > allowanceReplacementCount(&out[i]) {
				out[i] = a
			}
			continue
		}
		seen[id] = len(out)
		out = append(out, a)
	}
	return out
}

// helperQueue is HelperLimit.queue: the queued in folder, or in every folder here of its
// project, the highest priority first, then first in first (#5848). This machine starts only its own.
func (d *Daemon) helperQueue(folder string) []wire.Agent {
	var out []wire.Agent
	project := projectOfFolder(folder)
	projects := projectsOfFolders{folder: project}
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.State == wire.AgentStateQueued && inLimitScope(folder, project, projects, &a) {
			out = append(out, a)
		}
	}
	// The highest priority first (#5848), then the oldest.
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := priorityRank(&out[i]), priorityRank(&out[j]); ri != rj {
			return ri < rj
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// queuedCount is how many wait in folder's queue: this machine's, and, for a project, those
// queued on its other machines, as last counted.
func (d *Daemon) queuedCount(folder string) int {
	n := len(d.helperQueue(folder))
	if c, ok := d.projectCountOf(folder); ok {
		n += len(c.queued)
	}
	return n
}

// helperRunning is HelperLimit.isRunning: holding a running place, which only a turn does.
// A session in wait_for_event holds none (#4377): it uses no compute and no allowance.
func helperRunning(a *wire.Agent) bool {
	if a.State == wire.AgentStateArchived || a.ArchiveRequest != nil && a.ArchiveRequest.Requested != nil {
		return false
	}
	return inFlight(a.State)
}

// helperBusy is a helper in a turn or in wait_for_event: one that archive_session does not
// archive at once, as its wait would end unseen.
func helperBusy(a *wire.Agent) bool {
	if a.State == wire.AgentStateArchived || a.ArchiveRequest != nil && a.ArchiveRequest.Requested != nil {
		return false
	}
	return inFlight(a.State) || a.EventWait != nil && a.EventWait.Ending == nil
}

func (d *Daemon) runningHelpers(folder string) []wire.Agent {
	var out []wire.Agent
	for _, a := range d.helpersIn(folder) { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if helperRunning(&a) {
			out = append(out, a)
		}
	}
	return out
}

// helperPlaces is "1 running, 2 of 5 not archived", and the queue once there is one;
// for a project, and what its count could not reach. Only the total is a limit (#8542).
// Where project admission governs,
// it is the project's working, total and pending starts instead (#8082).
func (d *Daemon) helperPlaces(folder string) string {
	if s, ok := d.projectPlaces(folder); ok {
		return s
	}
	notArchived := d.helperTotalIn(folder)
	s := fmt.Sprintf("%d running, %d of %d not archived", len(d.runningHelpers(folder)), len(d.helpersIn(folder)), notArchived)
	if q := d.queuedCount(folder); q > 0 {
		s += fmt.Sprintf(", %d queued", q)
	}
	return s + d.countedHereWords(folder)
}

// starters is the chain of agents above one: who started it, who started that, and on. A
// session a workflow started on manage_workflows run counts the session that ran it (#1730).
func (d *Daemon) starters(a *wire.Agent) []wire.UUID {
	var chain []wire.UUID
	seen := map[wire.UUID]bool{a.ID: true}
	above := func(a *wire.Agent) *wire.UUID {
		if a.StartedByAgent != nil {
			return a.StartedByAgent
		}
		return d.ranBy(a)
	}
	next := above(a)
	for next != nil && !seen[*next] {
		seen[*next] = true
		chain = append(chain, *next)
		if s := d.Store.Agent(*next); s != nil {
			next = above(s)
		} else {
			next = nil
		}
	}
	return chain
}

// helperTarget is the session an agent may stop or archive: one it, or one below it, started.
func (d *Daemon) helperTarget(caller, target wire.UUID, verb string) (*wire.Agent, error) {
	if d.Store.Agent(caller) == nil {
		return nil, &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was changed."}
	}
	t := d.Store.Agent(target)
	if t == nil {
		return nil, &Error{Code: CodeNoSuchAgent, Message: "Nothing changed: there is no agent with that id."}
	}
	if t.ID == caller {
		if verb == "request" {
			return nil, &Error{Code: wire.FailureNotYours, Message: "Nothing changed: to ask to be archived yourself, call archive_session with no id."}
		}
		return nil, &Error{Code: wire.FailureNotYours, Message: "Nothing changed: an agent cannot " + verb + " itself."}
	}
	mine := false
	for _, s := range d.starters(t) {
		mine = mine || s == caller
	}
	if !mine {
		whose := "that is one of the person's own sessions"
		if t.StartedByAgent != nil {
			whose = "another agent started that one"
		} else if t.StartedByWorkflow != nil {
			whose = "a workflow started that one, and you did not run it"
		}
		return nil, &Error{Code: wire.FailureNotYours, Message: "Nothing changed: " + whose +
			". You can only stop or archive sessions you started (also with manage_workflows run) and the sessions they started."}
	}
	if t.State == wire.AgentStateArchived && verb != "request" {
		return nil, &Error{Code: wire.FailureNotYours, Message: "Nothing changed: " + quotedTitle(t.Title) + " is already archived."}
	}
	return t, nil
}

// cancelHelperStart is stop_session and archive_session on a start that waits for a place
// (#8344): it has no session yet, so either takes it off the queue at once, with no
// approval, as there is nothing to keep. ok is false when target is no pending start, or
// when it started meanwhile: the caller then acts on the session.
func (d *Daemon) cancelHelperStart(caller, target wire.UUID) (said string, ok bool, err error) {
	if d.Store.Agent(target) != nil {
		return "", false, nil
	}
	start := d.findAdmissionStart(target)
	if start == nil {
		return "", false, nil
	}
	if d.Store.Agent(caller) == nil {
		return "", true, &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was changed."}
	}
	row := start.compatibilityRow()
	if !slices.Contains(d.starters(&row), caller) {
		return "", true, &Error{Code: wire.FailureNotYours, Message: "Nothing changed: you did not start " + quotedTitle(row.Title) +
			", nor did a session you started. You can only stop or archive sessions you started and the sessions they started."}
	}
	if err := d.cancelAdmissionStart(target, ""); err != nil {
		if d.Store.Agent(target) != nil {
			return "", false, nil // it started while this was asked
		}
		return "", true, err
	}
	folder := folderPath(&row)
	return "Cancelled the start of " + quotedTitle(row.Title) + ": it had not started, so it holds no place now. " +
		scopeTitle(folder) + " now has " + d.helperPlaces(folder) + ".", true, nil
}

func quotedTitle(t *string) string {
	if t == nil {
		return "“Untitled”"
	}
	return "“" + *t + "”"
}

// stopSession is stop_session: a helper stopped, freeing its running place.
func (d *Daemon) stopSession(caller wire.UUID, args map[string]json.RawMessage) (string, error) {
	id := wire.UUID(strings.ToUpper(strings.TrimSpace(argString(args, "id"))))
	if s := d.thereNamed(caller, string(id)); s != nil && d.Store.Agent(id) == nil {
		return d.thereOp(caller, s, "stop")
	}
	if said, ok, err := d.cancelHelperStart(caller, id); ok {
		return said, err
	}
	t, err := d.helperTarget(caller, id, "stop")
	if err != nil {
		return "", err
	}
	name, folder := quotedTitle(t.Title), folderPath(t)
	if t.State == wire.AgentStateQueued {
		d.change(t.ID, func(a *wire.Agent) {
			a.State, a.EndedReason = wire.AgentStateStopped, reason(wire.EndedReasonCancelled)
		})
		d.record(t.ID, stateChanged(wire.AgentStateStopped, reason(wire.EndedReasonCancelled)))
		d.agentEnded(t.ID)
		return "Took " + name + " off the queue; it will not start. " + scopeTitle(folder) + " now has " + d.helperPlaces(folder) + ".", nil
	}
	if !d.stopHelper(t) {
		return name + " had already stopped; nothing changed.", nil
	}
	d.checkQueueSoon(folder)
	return "Stopped " + name + ", freeing its running place; it keeps its other place until it is archived. " + scopeTitle(folder) + " now has " +
		d.helperPlaces(folder) + ".", nil
}

// stopHelper stops a session that is running, and waits a moment for its turn to end;
// false when it had already stopped.
func (d *Daemon) stopHelper(t *wire.Agent) bool {
	l := d.live(t.ID)
	l.mu.Lock()
	busy := l.running || l.inTurn
	l.mu.Unlock()
	if !inFlight(t.State) && !busy && (t.EventWait == nil || t.EventWait.Ending != nil) {
		return false
	}
	l.cancel()
	d.dropLeases(t.ID, "holderStopped")
	d.endWait(t.ID, "stopped", false)
	waitFor := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.running && !l.inTurn
	}
	for i := 0; i < 100 && !waitFor(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// requestArchiveHelper is archive_session with a helper's id: archived now when agents may
// archive it and it is not running, else it waits for the person's approval.
func (d *Daemon) requestArchiveHelper(caller, target wire.UUID, why *string) (string, error) {
	if s := d.thereNamed(caller, string(target)); s != nil && d.Store.Agent(target) == nil {
		reply, err := d.callThere(caller, s, wire.SessionCall{Op: "archive", Reason: why}, 0)
		return reply.Said, err
	}
	if said, ok, err := d.cancelHelperStart(caller, target); ok {
		return said, err
	}
	t, err := d.helperTarget(caller, target, "request")
	if err != nil {
		return "", err
	}
	name := quotedTitle(t.Title)
	if t.State == wire.AgentStateArchived {
		return name + " is already archived.", nil
	}
	folder := folderPath(t)
	may := d.agentsMayArchive(folder)
	if may && !helperBusy(t) {
		d.sayArchiveWhy(t.ID, why)
		if err := d.archiveBy(t.ID, wire.AgentArchivedReasonByAgent); err != nil {
			return "", err
		}
		return "Archived " + name + ", freeing its place; the person can unarchive it. " + scopeTitle(folder) + " now has " + d.helperPlaces(folder) + ".", nil
	}
	if r := t.ArchiveRequest; r != nil && r.Requested != nil {
		return name + " already waits for the person to approve archiving it; nothing changed.", nil
	} else if r != nil && r.WhenTurnEnds != nil {
		return name + " is already set to wait for approval when its turn ends; nothing changed.", nil
	}
	working := inFlight(t.State)
	d.requestArchive(t.ID, why)
	if working {
		if may {
			return name + " will be archived when its turn ends, if it ends done or with nothing to do; otherwise the person approves it. " +
				"Its running place frees then.", nil
		}
		return name + " will wait for the person to approve archiving it when its turn ends, freeing its running place then.", nil
	}
	return name + " now waits for the person to approve archiving it, which frees its running place; it keeps its other place until it is archived. " +
		scopeTitle(folder) + " now has " + d.helperPlaces(folder) + ".", nil
}

// markHelperLimits shows the folder's own total, helpers.mostNotArchived in its
// .agents/folder.json (#10659), not folder.json's old running/notArchived/queued, and the
// total in force and where it comes from, as admission reads it.
func (d *Daemon) markHelperLimits(s *wire.FolderSummary) {
	folder := store.FolderPath(s.Folder.Folder)
	var own wire.HelperSettings
	if h := d.folderSettings(folder).Helpers; h != nil {
		own = *h
	}
	if l := s.Folder.HelperLimits; l != nil || own != (wire.HelperSettings{}) {
		limits := wire.HelperLimits{}
		if l != nil {
			limits = *l
		}
		limits.Running, limits.NotArchived, limits.Queued = nil, own.MostNotArchived, nil
		s.Folder.HelperLimits = &limits
	}
	total, from := d.helperTotalAndSource(folder)
	f := string(from)
	s.EffectiveHelperTotal, s.HelperTotalFrom = &total, &f
}
