package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// move_session (#3717): a session goes on on another of the person's machines, with its
// unpushed work. The branch it works on goes to the folder there first, with its uncommitted
// changes, as start_session with send does (sendthere.go): receive makes the folder there
// when it is not there yet, and refuses one with work of its own. Then its record and its
// transcript go there as an export (export.go), and that machine's agents/moveIn restores
// them with the same id, in its own root and in that folder, not archived. The runtime's own
// conversation stays here, so the runtime there reads the app's record ahead of its next
// prompt (movedFrom, branchPreface). This machine then lets the session go: two machines
// never list one id.
//
// An agent that moves itself moves when its turn ends, as move_worktree does (053): a runtime
// cannot leave while it works. A session it started is stopped first when it is working, and
// carries on there when it was.

// machineMove is a move to another machine: where it goes, and who asked.
type machineMove struct {
	machine, folder string
	asker           wire.UUID
	// name is the machine as the person knows it, for the words; machine when empty.
	name string
	// tellAsker sends the outcome of a move that outlives the tool call.
	tellAsker bool
}

// label is the machine as the person knows it.
func (m machineMove) label() string {
	if m.name != "" {
		return m.name
	}
	return m.machine
}

// moveSessionTool is move_session.
func (d *Daemon) moveSessionTool(caller wire.UUID, args map[string]json.RawMessage) (answer string, err error) {
	me := d.Store.Agent(caller)
	machine := onMachine(args)
	target := me
	defer func() {
		if err != nil {
			failure := moveFailure(moveTitle(target), machine, err)
			err = failure
			if me != nil {
				d.record(caller, notice("error", "Move failed", failure.Message))
			}
		}
	}()
	if me == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is closed."}
	}
	if machine == "" {
		return "", Invalid("say which machine, by its name as list_machines gives it.")
	}
	if d.askControl.Load() == nil {
		return "", &Error{Code: wire.FailureNotSupported, Message: "this machine isn’t on a control plane, so it has no other machines."}
	}
	self := true
	if s := strings.TrimSpace(argString(args, "session")); s != "" && !strings.EqualFold(s, string(caller)) {
		t, err := d.helperTarget(caller, wire.UUID(strings.ToUpper(s)), "move")
		if err != nil {
			target = nil
			return "", movedWords(err)
		}
		target, self = t, false
	}
	if self {
		if err := d.moveSelfRefusal(caller, me); err != nil {
			return "", err
		}
	}
	if err := d.alreadyMoving(target); err != nil {
		return "", err
	}
	if !self {
		if target.PendingMove != nil {
			return "", Invalid("%s moves into another folder when its turn ends.", quotedTitle(target.Title))
		}
		if _, waiting := d.machineMoves.Load(target.ID); waiting {
			return "", Invalid("A move is already scheduled for the end of its turn.")
		}
	}
	folder, err := d.moveSessionFolder(me, machine, args)
	if err != nil {
		return "", err
	}
	b, err := d.branchToSend(target)
	if err != nil {
		_, msg := errMessage(err)
		return "", Invalid("%s", msg)
	}
	if _, err := d.readyThere(me, machine, folder); err != nil {
		code, msg := errMessage(err)
		if code == wire.FailureHostOffline {
			msg += " Start it with start_machine, then try again."
		}
		return "", &Error{Code: code, Message: msg}
	}
	return d.moveThere(caller, target, self, machine, folder, b)
}

// moveSelfRefusal is why a session cannot schedule a move at the end of this turn.
func (d *Daemon) moveSelfRefusal(caller wire.UUID, me *wire.Agent) error {
	if _, waiting := d.machineMoves.Load(caller); waiting {
		return Invalid("A move is already scheduled for the end of this turn.")
	}
	if me.PendingMove != nil {
		return Invalid("you already move into another folder when this turn ends. Call move_worktree with no arguments to take that back first.")
	}
	if w := me.EventWait; w != nil && w.Ending == nil {
		return Invalid("you are waiting for %s, and a move starts you again on the other machine rather than waiting. Call cancel_wait first.", waitLabel(w))
	}
	if me.AfterTurn != nil && *me.AfterTurn == wire.AfterTurnArchive {
		return Invalid("you asked to be archived once this turn ends. Call archive_session with no id to take that back, or do not move.")
	}
	return nil
}

// moveSessionFolder is the folder a move goes into on the machine: the one asked for, or
// else the project's folder there. It must be an absolute path.
func (d *Daemon) moveSessionFolder(me *wire.Agent, machine string, args map[string]json.RawMessage) (string, error) {
	folder := strings.TrimSpace(argString(args, "folder"))
	if folder == "" {
		there, err := d.projectFolderOn(me, machine)
		if err != nil {
			return "", movedWords(err)
		}
		folder = there
	}
	if !strings.HasPrefix(folder, "/") {
		return "", Invalid("the folder on %s is an absolute path, such as /home/me/project, not %s.", machine, folder)
	}
	return filepath.Clean(folder), nil
}

// moveThere schedules a self-move or moves a helper to another machine.
func (d *Daemon) moveThere(caller wire.UUID, target *wire.Agent, self bool, machine, folder string, b sendingBranch) (string, error) {
	order := machineMove{machine: machine, folder: folder, asker: caller}
	if self {
		order.tellAsker = true
		d.machineMoves.Store(caller, order)
		d.record(caller, runtimeNote("Moves to "+machine+", into "+folder+", when this turn ends."))
		return fmt.Sprintf("You move to %s when this turn ends: %s, with its uncommitted changes, goes to %s there, and you carry on there with this conversation. "+
			"End your turn now, without waiting.", machine, b.branch, folder), nil
	}
	m, err := d.beginMove(target.ID, order)
	if err != nil {
		return "", err
	}
	l := d.live(target.ID)
	l.mu.Lock()
	working := inFlight(target.State) || l.running || l.inTurn
	l.mu.Unlock()
	if working {
		d.stopHelper(target)
	}
	err = d.carryMove(m, order, working)
	if m.pending {
		return "The move to " + order.label() + " is still being checked. The session waits until the result is known.", nil
	}
	if err != nil {
		return "", err
	}
	carries := "It waits there for its next prompt."
	if working {
		carries = "It was working, so it carries on there."
	}
	return fmt.Sprintf("Moved %s to %s, in %s, with %s and its uncommitted changes (id %s). %s list_sessions, read_session, message_session, wait_for_event on agent.ended, "+
		"stop_session and archive_session reach it there by its id; the person sees it under %s.",
		quotedTitle(target.Title), machine, folder, b.branch, target.ID, carries, machine), nil
}

// movedWords is a refusal from a step start_session shares, in move_session's words.
func movedWords(err error) error {
	e, ok := err.(*Error)
	if !ok {
		return err
	}
	msg := strings.Replace(e.Message, "You can only stop or archive sessions", "You can only move yourself, or stop, archive or move sessions", 1)
	return &Error{Code: e.Code, Message: msg, Data: e.Data}
}

// afterTurnMachineMove makes the move an agent asked for in the turn that has just ended:
// when it finished. Any other ending, such as the person stopping it, takes the move back.
func (d *Daemon) afterTurnMachineMove(id wire.UUID, s wire.AgentState) {
	v, ok := d.machineMoves.LoadAndDelete(id)
	if !ok {
		return
	}
	order := v.(machineMove)
	a := d.Store.Agent(id)
	if a == nil {
		return
	}
	if s != wire.AgentStateFinished {
		err := moveFailure(a.Title, order.label(), Invalid("The turn did not finish."))
		d.record(id, notice("error", "Move failed", err.Message))
		return
	}
	d.goAfterTurn("move "+string(id)+" to "+order.machine, func() {
		m, err := d.beginMove(id, order)
		if err != nil {
			failure := moveFailure(a.Title, order.label(), err)
			d.record(id, notice("error", "Move failed", failure.Message))
			d.tellMoveAsker(order.asker, failure.Message)
			return
		}
		_ = d.carryMove(m, order, true)
	})
}

// carryMove makes the move m began, and says how it ended.
func (d *Daemon) carryMove(m *moving, order machineMove, carry bool) error {
	err := d.moveSteps(m, order, carry)
	if m.pending {
		return nil
	}
	d.endMove(m, err)
	return err
}

// moveSteps are the steps of a move: the branch, then the session.
func (d *Daemon) moveSteps(m *moving, order machineMove, carry bool) error {
	id := m.n.AgentID
	a := d.Store.Agent(id)
	if a == nil {
		return noSuchAgent()
	}
	asker := d.Store.Agent(order.asker)
	if asker == nil {
		asker = a
	}
	b, err := d.branchToSend(a)
	if err != nil {
		return err
	}
	if b.heads, err = d.readyThere(asker, order.machine, order.folder); err != nil {
		return err
	}
	if _, err := d.packThere(asker, order.machine,
		wire.SendPackRequest{Folder: store.PathURL(b.path), Branches: []string{b.branch}, LeavingOut: b.heads, IncludeChanges: true},
		wire.ReceiveRequest{Folder: order.folder, Checkout: b.branch, Origin: b.origin, SessionOnly: new(true)}, func(done, total int64) {
			d.moveChanged(m, func(n *wire.MoveNotification) { n.Sent, n.Total = done, total })
		}); err != nil {
		return err
	}
	d.moveChanged(m, func(n *wire.MoveNotification) { n.BranchSent = true })
	// Its runtime goes now, so nothing more is said here; the record is what it says then.
	d.releaseRuntime(id)
	d.dropLeases(id, "holderStopped")
	d.endWait(id, "stopped", true)
	a = d.Store.Agent(id)
	if a == nil {
		return noSuchAgent()
	}
	up, err := d.exportForMove(asker, order.machine, a)
	if err != nil {
		return err
	}
	from := wire.StartedFrom{Machine: d.ownName(), Who: d.agentWho(asker.ID)}
	if asker.ID != id {
		from.Agent = asker.ID
	}
	in := wire.SessionMoveIn{Upload: up, Folder: order.folder, From: from, CarryOn: &carry}
	mark := pendingMachineMove{Machine: order.machine, Name: order.label(), Folder: order.folder, Asker: order.asker, TellAsker: order.tellAsker, Upload: up}
	if err := d.saveMachineMove(id, &mark); err != nil {
		return err
	}
	moveErr := d.askSend(asker, &wire.MachineFolderSend{Host: order.machine, MoveIn: &in}, nil)
	mark.Arrived = moveErr == nil
	done, err := d.resolveMachineMove(a, &mark)
	if !done {
		m.pending = true
		m.tellAsker = order.tellAsker || order.asker != id
		mark.TellAsker = m.tellAsker
		if moveErr != nil {
			mark.FailureCode, mark.FailureReason = errMessage(moveErr)
		}
		if saveErr := d.saveMachineMove(id, &mark); saveErr != nil {
			log.Printf("move_session: could not update the move of %s: %v", id, saveErr)
		}
		d.retryMachineMove(m, a, &mark)
		return err
	}
	if !mark.Arrived && moveErr != nil {
		return moveErr
	}
	return err
}

// exportForMove writes a's record and transcript as an export and sends it to machine; it is
// the upload's id there.
func (d *Daemon) exportForMove(asker *wire.Agent, machine string, a *wire.Agent) (wire.UUID, error) {
	sweepTransfers(d.outgoingFolder())
	if err := os.MkdirAll(d.outgoingFolder(), 0o700); err != nil {
		return "", err
	}
	file := store.NewUUID()
	path, _ := d.outgoingFile(file)
	defer os.Remove(path)
	m := backupManifest{Format: backupFormat, RootID: d.Store.RootID, Machine: macName(), MadeAt: wire.DateOf(nowFunc().UTC())}
	if err := d.writeBackupArchive(path, &m, []wire.Agent{*a}, false); err != nil {
		return "", err
	}
	return d.uploadThere(asker, machine, file, nil)
}

// letGo forgets a session that another machine now has: as a delete does, with nothing
// erased, since what the runtime keeps here is not the session's any more, and its worktree
// left as it is.
func (d *Daemon) letGo(a *wire.Agent) error {
	d.forgetLive(a.ID)
	d.agentMu.Lock()
	err := d.Store.Delete(a.ID)
	d.agentMu.Unlock()
	BroadcastIn(d, projectOfFolder(folderPath(a)), wire.NotifyAgentRemoved, wire.AgentRemovedNotification{AgentID: a.ID})
	d.takeActor(a.ID)
	d.folderChanged(folderPath(a))
	return err
}

func (d *Daemon) registerMoveIn() {
	On(d, wire.CallAgentsMoveIn, func(_ context.Context, _ *Client, r wire.SessionMoveIn) (wire.Empty, error) {
		return wire.Empty{}, d.moveIn(r)
	})
	On(d, wire.CallAgentsMoveResolve, func(_ context.Context, _ *Client, r wire.SessionMoveResolve) (wire.SessionMoveResolved, error) {
		return d.moveResolve(r)
	})
	On(d, wire.CallAgentsMoveToMachine, func(_ context.Context, _ *Client, r wire.MoveToMachineRequest) (wire.MoveToMachineAnswer, error) {
		return d.personMovesToMachine(r)
	})
	On(d, wire.CallAgentsMoves, func(_ context.Context, _ *Client, _ wire.Empty) ([]wire.MoveNotification, error) {
		return d.movesUnderWay(), nil
	})
}

// personMovesToMachine is agents/moveToMachine (#3790): Move to Machine… in a client. The
// person asked, so no card asks them again; the session itself asks the control plane, as
// it does for its own move. A running turn stops first, and carries on there. It answers
// once the move is checked, and moves in the background (#4641): a large branch takes
// minutes, and the client is free the whole time.
func (d *Daemon) personMovesToMachine(r wire.MoveToMachineRequest) (answer wire.MoveToMachineAnswer, err error) {
	a := d.Store.Agent(r.AgentID)
	machine := strings.TrimSpace(r.Machine)
	name := machine
	if r.MachineName != nil && strings.TrimSpace(*r.MachineName) != "" {
		name = strings.TrimSpace(*r.MachineName)
	}
	defer func() {
		if err != nil {
			err = moveFailure(moveTitle(a), name, err)
		}
	}()
	if a == nil {
		return wire.MoveToMachineAnswer{}, &Error{Code: CodeNoSuchAgent, Message: "That conversation is closed."}
	}
	if machine == "" {
		return wire.MoveToMachineAnswer{}, Invalid("say which machine.")
	}
	if d.askControl.Load() == nil {
		return wire.MoveToMachineAnswer{}, &Error{Code: wire.FailureNotSupported, Message: "this machine isn’t on a control plane, so it has no other machines."}
	}
	if d.isThisMachine(machine) {
		return wire.MoveToMachineAnswer{}, Invalid("the session is on %s already.", d.serverName())
	}
	switch {
	case a.State == wire.AgentStateArchived:
		return wire.MoveToMachineAnswer{}, Invalid("%s is archived. Unarchive it first.", quotedTitle(a.Title))
	case a.PendingMove != nil:
		return wire.MoveToMachineAnswer{}, Invalid("%s moves into another folder when its turn ends.", quotedTitle(a.Title))
	}
	if _, waiting := d.machineMoves.Load(a.ID); waiting {
		return wire.MoveToMachineAnswer{}, Invalid("%s already moves to another machine when its turn ends.", quotedTitle(a.Title))
	}
	if err := d.alreadyMoving(a); err != nil {
		return wire.MoveToMachineAnswer{}, err
	}
	folder := ""
	if r.Folder != nil {
		folder = strings.TrimSpace(*r.Folder)
	}
	if folder == "" {
		// The project's one folder there; else the person gives it, in the sheet.
		there, err := d.projectFolderOn(a, machine)
		if err != nil {
			return wire.MoveToMachineAnswer{}, Invalid("this project has no one folder on %s. Give the folder there, as an absolute path.", name)
		}
		folder = there
	}
	if !strings.HasPrefix(folder, "/") {
		return wire.MoveToMachineAnswer{}, Invalid("the folder on %s is an absolute path, such as /home/me/project, not %s.", name, folder)
	}
	folder = filepath.Clean(folder)
	if _, err := d.branchToSend(a); err != nil {
		_, msg := errMessage(err)
		return wire.MoveToMachineAnswer{}, Invalid("%s", msg)
	}
	// Asked before the turn stops, so a move that can't be made stops nothing (#855).
	if _, err := d.readyThere(a, machine, folder); err != nil {
		code, msg := errMessage(err)
		return wire.MoveToMachineAnswer{}, &Error{Code: code, Message: msg}
	}
	order := machineMove{machine: machine, folder: folder, asker: a.ID, name: name}
	m, err := d.beginMove(a.ID, order)
	if err != nil {
		return wire.MoveToMachineAnswer{}, err
	}
	l := d.live(a.ID)
	l.mu.Lock()
	working := inFlight(a.State) || l.running || l.inTurn
	l.mu.Unlock()
	if !d.goAfterTurn("move "+string(a.ID)+" to "+name, func() {
		if working {
			d.stopHelper(a)
		}
		_ = d.carryMove(m, order, working) // endMove says how it ended, on the row
	}) {
		d.endMove(m, &Error{Code: wire.FailureNotSupported, Message: "this machine is shutting down."})
		return wire.MoveToMachineAnswer{}, &Error{Code: wire.FailureNotSupported, Message: "this machine is shutting down."}
	}
	return wire.MoveToMachineAnswer{Folder: folder, CarriesOn: working}, nil
}

// arrival is a session moving in: what agents/moveIn asked, and the id restored.
type arrival struct {
	in wire.SessionMoveIn
	id wire.UUID
}

// moveIn is agents/moveIn: the session in the uploaded export goes on here, in r.Folder.
func (d *Daemon) moveIn(r wire.SessionMoveIn) error { //nolint:gocritic // hugeParam: the body changes its own copy
	d.moveArrivalMu.Lock()
	defer d.moveArrivalMu.Unlock()
	path, err := d.incomingFile(r.Upload)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	if err := d.wholeUploads(path); err != nil {
		return err
	}
	folder := filepath.Clean(r.Folder)
	if !filepath.IsAbs(folder) {
		return Invalid("%s is not an absolute path.", r.Folder)
	}
	if fi, err := os.Stat(folder); err != nil || !fi.IsDir() {
		return noSuchFolder(shortPath(folder) + " is not a folder on this machine. Send its branch first.")
	}
	if why := d.capacityHold(); why != "" {
		return &Error{Code: wire.FailureCapacity, Message: why}
	}
	m, err := readExportManifest(path)
	if err != nil {
		return err
	}
	if m.Agents != 1 {
		return Invalid("A move brings one session, not %d.", m.Agents)
	}
	r.Folder = folder
	in := &arrival{in: r}
	res, err := d.restoreArchive(path, m.RootID, m.MadeAt, false, false, "", in)
	if errors.Is(err, sessionadmission.ErrTotal) || errors.Is(err, sessionadmission.ErrWorking) {
		return &Error{Code: wire.FailureCapacity, Message: err.Error()}
	}
	if err != nil {
		return err
	}
	if res.Restored != 1 || in.id == "" {
		return &Error{Code: wire.FailureFolderInTheWay, Message: "This machine has that session already, or once deleted it."}
	}
	id := in.id
	from := r.From.Machine
	if from == "" {
		from = "another machine"
	}
	d.record(id, runtimeNote("Moved here from "+from+", into "+folder+"."))
	d.leadMovedHere(id)
	if r.From.Agent != "" && r.From.Agent != id {
		d.noteStartedHere(id, r.From)
	}
	d.folderChanged(folder)
	if r.CarryOn == nil || !*r.CarryOn {
		return nil
	}
	preface := "You have moved to this machine, " + d.ownName() + ", from " + from + ": you now work in " + folder
	if branch, err := git(folder, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && branch != "" && branch != "HEAD" {
		preface += ", on the branch " + branch
	}
	preface += ", with the work you had there."
	if a := d.Store.Agent(id); a != nil && len(a.QueuedPrompts) > 0 {
		d.change(id, func(a *wire.Agent) {
			if len(a.QueuedPrompts) == 0 {
				return
			}
			q := &a.QueuedPrompts[0]
			p := preface
			if q.Preface != nil {
				p += "\n\n" + *q.Preface
			}
			q.Preface = &p
		})
		d.live(id).kick()
		return nil
	}
	return d.enqueue(id, wire.QueuedPrompt{ID: store.NewUUID(), Text: preface + " " + carryOn, QueuedAt: now(), From: wire.PromptOriginApp}, false)
}

// arrive is restoreAgent's change to a record moving in: this machine's own, in the folder
// it goes on in, with nothing of the set-up it left.
func (d *Daemon) arrive(a *wire.Agent, in *arrival) {
	folder := in.in.Folder
	a.Cwd, a.Worktree = store.FolderURL(folder), nil
	a.StartingPoint = movedStartingPoint(a.StartingPoint, folder)
	root := d.Store.RootID
	a.MadeInRoot = &root
	a.McpServers, a.RuntimeSessionID, a.AccountID = nil, nil, nil
	from := in.in.From.Machine
	if from == "" {
		from = "another machine"
	}
	a.MovedFrom = &wire.SessionMovedFrom{Machine: from, At: now()}
	if inFlight(a.State) {
		end := wire.EndedReasonEndTurn
		a.State, a.EndedReason = wire.AgentStateFinished, &end
	}
	a.EventWait, a.PendingMove, a.ArchiveRequest, a.AfterTurn = nil, nil, nil, nil
	a.ArchiveWhy = nil
	in.id = a.ID
}
