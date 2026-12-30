package agentsd

import "github.com/agentloops-dev/agent-loops/Go/wire"

// workRefusal is why no turn starts here now: this machine's environment runs no sessions.
// Nil otherwise. The folder is for later rules.
func (d *Daemon) workRefusal(_ string) error {
	return d.sessionEnvironmentRefusal()
}

// holdsForWork is sendNextQueued's hold while workRefusal refuses the turn: what is queued
// waits, and the chat is told once.
func (d *Daemon) holdsForWork(l *live) bool {
	a := d.Store.Agent(l.id)
	if a == nil {
		return false
	}
	note := ""
	if err := d.workRefusal(folderPath(a)); err != nil {
		note = "What you sent is waiting. " + rpcMessage(err)
	}
	d.orgMu.Lock()
	if d.workHeld == nil {
		d.workHeld = map[wire.UUID]string{}
	}
	was := d.workHeld[l.id]
	if note == "" {
		delete(d.workHeld, l.id)
	} else {
		d.workHeld[l.id] = note
	}
	d.orgMu.Unlock()
	if note != "" && note != was {
		d.record(l.id, runtimeNote(note))
	}
	return note != ""
}
