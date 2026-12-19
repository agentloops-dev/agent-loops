package agentsd

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// One mark per session, in its own directory. It is written before moveIn and
// stays there until the source removes its record or the target rules out arrival.
type pendingMachineMove struct {
	Machine       string
	Name          string
	Folder        string
	Asker         wire.UUID
	Upload        wire.UUID
	Arrived       bool
	TellAsker     bool
	FailureCode   int
	FailureReason string
}

func (d *Daemon) machineMovePath(id wire.UUID) string {
	return filepath.Join(d.Store.Loc.Agent(string(id)), "machine-move.json")
}

func (d *Daemon) saveMachineMove(id wire.UUID, mark *pendingMachineMove) error {
	data, err := json.Marshal(mark)
	if err != nil {
		return err
	}
	if len(data) > 64<<10 {
		return Invalid("The move record is larger than 64 KiB.")
	}
	// store-bounds: kind=key-value; count=1 per agent; size=64KiB; age=until-deleted; applied=refused on write, cleared when the move ends
	return store.WriteAtomically(d.machineMovePath(id), data, 0o600)
}

// recoverMachineMoves restores the prompt guard before startup can pick up any turns.
func (d *Daemon) recoverMachineMoves() {
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		raw, err := os.ReadFile(d.machineMovePath(a.ID))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var mark pendingMachineMove
		if err == nil {
			err = json.Unmarshal(raw, &mark)
		}
		if err != nil || mark.Machine == "" || mark.Upload == "" {
			_, _ = d.beginMove(a.ID, machineMove{machine: "another machine"})
			log.Printf("move_session: could not read the move mark for %s: %v", a.ID, err)
			continue
		}
		m, err := d.beginMove(a.ID, machineMove{machine: mark.Machine, name: mark.Name, folder: mark.Folder, asker: mark.Asker, tellAsker: mark.TellAsker})
		if err != nil {
			log.Printf("move_session: could not recover the move of %s: %v", a.ID, err)
			continue
		}
		d.moveChanged(m, func(n *wire.MoveNotification) { n.BranchSent = true })
		d.retryMachineMove(m, &a, &mark)
	}
}

func (d *Daemon) retryMachineMove(m *moving, a *wire.Agent, mark *pendingMachineMove) {
	d.goJob("resolve move of "+string(a.ID), func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-d.ctx.Done():
				return
			case <-tick.C:
				done, err := d.resolveMachineMove(a, mark)
				if done {
					d.endMove(m, err)
					return
				}
			}
		}
	})
}

// resolveMachineMove can finish only after the target owns the record or has
// discarded the upload. A failed check leaves the mark and the prompt guard intact.
func (d *Daemon) resolveMachineMove(a *wire.Agent, mark *pendingMachineMove) (done bool, err error) {
	asker := d.Store.Agent(mark.Asker)
	if asker == nil {
		asker = a
	}
	if !mark.Arrived {
		check := wire.SessionMoveResolve{AgentID: a.ID, Upload: mark.Upload}
		var out wire.MachineFolderSent
		if err := d.askSend(asker, &wire.MachineFolderSend{Host: mark.Machine, MoveResolve: &check}, &out); err != nil {
			return false, err
		}
		if out.MoveResolve == nil || out.MoveResolve.Arrived == nil {
			return false, Invalid("The target did not confirm the result of the move.")
		}
		mark.Arrived = *out.MoveResolve.Arrived
	}
	if !mark.Arrived {
		if err := os.Remove(d.machineMovePath(a.ID)); err != nil {
			return false, err
		}
		if mark.FailureReason != "" {
			return true, &Error{Code: mark.FailureCode, Message: mark.FailureReason}
		}
		return true, Invalid("The target did not receive the session.")
	}
	// Keep the positive result until deletion finishes, even if the target goes
	// offline after replying. Delete removes the mark with the agent directory.
	if err := d.saveMachineMove(a.ID, mark); err != nil {
		return false, err
	}
	if asker.ID != a.ID {
		title := ""
		if a.Title != nil {
			title = *a.Title
		}
		d.noteStartedThere(startedThere{Machine: mark.Machine, Session: a.ID, Starter: asker.ID, Folder: folderPath(asker), There: mark.Folder, Title: title, At: now()})
	}
	if err := d.letGo(a); err != nil {
		log.Printf("move_session: could not remove the source record for %s: %v", a.ID, err)
		return false, err
	}
	return true, nil
}

// moveResolve and moveIn use the same lock. If the check runs first, a delayed
// moveIn has no export to restore. The sender finished uploading before moveIn.
func (d *Daemon) moveResolve(r wire.SessionMoveResolve) (wire.SessionMoveResolved, error) {
	path, err := d.incomingFile(r.Upload)
	if err != nil {
		return wire.SessionMoveResolved{}, err
	}
	if r.AgentID == "" {
		return wire.SessionMoveResolved{}, Invalid("Give the session ID.")
	}
	d.moveArrivalMu.Lock()
	defer d.moveArrivalMu.Unlock()
	if d.Store.Agent(r.AgentID) != nil {
		return wire.SessionMoveResolved{Arrived: new(true)}, nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return wire.SessionMoveResolved{}, err
	}
	return wire.SessionMoveResolved{Arrived: new(false)}, nil
}
