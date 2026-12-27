package agentsd

import (
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A message for an archived session unarchives it and starts a turn with the message
// (#9436): the person's words from its chat (agents/prompt), and a session's with
// message_session, here or from another machine.

// promptUnarchiving is agents/prompt: prompt, after words for an archived session took it
// out of the archive. What would refuse the words refuses them first, so a refusal leaves
// the session archived; a send that came already does not unarchive it again.
func (d *Daemon) promptUnarchiving(r *wire.PromptRequest) error {
	a := d.Store.Agent(r.AgentID)
	if a == nil || a.State != wire.AgentStateArchived || d.sentAlready(r.SendID) {
		return d.prompt(r)
	}
	for _, refusal := range []func(*wire.Agent) error{d.refuseToRun, d.movingRefusal, func(a *wire.Agent) error { return d.workRefusal(folderPath(a)) }} {
		if err := refusal(a); err != nil {
			return err
		}
	}
	if err := d.needsSignIn(a.RuntimeID); err != nil {
		d.raiseSignInCard(a.ID, a.RuntimeID)
		return err
	}
	if err := d.unarchiveForMessage(a.ID); err != nil {
		return err
	}
	return d.prompt(r)
}

// unarchiveForMessage is the unarchive that a message for an archived session does
// (#9436): the person's words from its chat, or a session's with message_session. A
// worktree that the archive's sweep removed is made again from its branch first, as
// Recreate does. A refusal (no place in the folder, a folder or a branch that is gone)
// leaves the session archived, and the sender gets the reason. From anything but
// archived, nothing. It holds sweepMu, so the sweep of that archive either ended before
// this or finds the session not archived and keeps the worktree.
func (d *Daemon) unarchiveForMessage(id wire.UUID) error {
	d.sweepMu.Lock()
	defer d.sweepMu.Unlock()
	a := d.Store.Agent(id)
	if a == nil {
		return noSuchAgent()
	}
	if a.State != wire.AgentStateArchived {
		return nil
	}
	if cwd := store.FolderPath(a.Cwd); !isDir(cwd) {
		if a.Worktree == nil || a.Worktree.Branch == nil {
			return &Error{Code: wire.FailureFolderGone, Message: cwd + " is not there any more."}
		}
		if _, err := d.recreateWorktree(id); err != nil {
			return err
		}
	}
	return d.unarchive(id)
}
