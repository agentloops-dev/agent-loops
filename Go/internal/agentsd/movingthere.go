package agentsd

import (
	"sort"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The moves to another machine under way (#4641): Move to Machine… answers once the move is
// checked, and move/changed says how it goes, the branch's bytes and then the session, to
// every client. A client that connects mid-move
// finds them with agents/moves. Every move says so, whoever asked: the person, an agent's
// move_session, or an agent that moves itself when its turn ends.

// movesUnderWay are the moves under way, by session: one at a time for each.
type movesUnderWay struct {
	mu sync.Mutex
	by map[wire.UUID]*moving
}

// moving is one move under way: how it goes, and the session's title, for the words.
type moving struct {
	n       wire.MoveNotification
	title   *string
	pending bool // the transfer still needs a reply; the retry job now owns it
}

// beginMove says that the session id starts to move by order, and refuses a second move of
// it while one is under way.
func (d *Daemon) beginMove(id wire.UUID, order machineMove) (*moving, error) {
	a := d.Store.Agent(id)
	if a == nil {
		return nil, noSuchAgent()
	}
	d.moves.mu.Lock()
	if other, ok := d.moves.by[id]; ok {
		d.moves.mu.Unlock()
		return nil, Invalid("Nothing was moved: %s is moving to %s already.", quotedTitle(a.Title), other.n.MachineName)
	}
	if d.moves.by == nil {
		d.moves.by = map[wire.UUID]*moving{}
	}
	m := &moving{title: a.Title, n: wire.MoveNotification{AgentID: id, Machine: order.machine, MachineName: order.label(),
		Folder: order.folder, StartedAt: now()}}
	d.moves.by[id] = m
	n := m.n
	d.moves.mu.Unlock()
	Broadcast(d, wire.NotifyMoveChanged, n)
	return m, nil
}

// alreadyMoving refuses to move a while a move of it is under way.
func (d *Daemon) alreadyMoving(a *wire.Agent) error {
	d.moves.mu.Lock()
	defer d.moves.mu.Unlock()
	if other, ok := d.moves.by[a.ID]; ok {
		return Invalid("Nothing was moved: %s is moving to %s already.", quotedTitle(a.Title), other.n.MachineName)
	}
	return nil
}

// movingRefusal refuses new words for a while a move of it is under way (#8166): the target
// can start it at any time from agents/moveIn, so a turn here would run it on two machines.
// The words say where it goes.
func (d *Daemon) movingRefusal(a *wire.Agent) error {
	if name, ok := d.movingTo(a.ID); ok {
		return Invalid("%s is moving to %s. Send this to it there once it has arrived.", quotedTitle(a.Title), name)
	}
	return nil
}

// isMoving is whether a move of id is under way.
func (d *Daemon) isMoving(id wire.UUID) bool {
	_, ok := d.movingTo(id)
	return ok
}

// movingTo is the name of the machine that id is moving to, while a move of it is under way.
func (d *Daemon) movingTo(id wire.UUID) (string, bool) {
	d.moves.mu.Lock()
	defer d.moves.mu.Unlock()
	if m, ok := d.moves.by[id]; ok {
		return m.n.MachineName, true
	}
	return "", false
}

// moveChanged changes how m goes, and says so.
func (d *Daemon) moveChanged(m *moving, change func(*wire.MoveNotification)) {
	d.moves.mu.Lock()
	change(&m.n)
	n := m.n
	d.moves.mu.Unlock()
	Broadcast(d, wire.NotifyMoveChanged, n)
}

// endMove says that m ended: with err, why it stopped, and the session stays here.
func (d *Daemon) endMove(m *moving, err error) {
	d.moves.mu.Lock()
	if d.moves.by[m.n.AgentID] == m {
		delete(d.moves.by, m.n.AgentID)
	}
	m.n.Finished = true
	if err != nil {
		_, msg := errMessage(err)
		problem := quotedTitle(m.title) + " was not moved to " + m.n.MachineName + ": " + msg + " It stays here."
		m.n.Problem = &problem
	}
	n := m.n
	d.moves.mu.Unlock()
	Broadcast(d, wire.NotifyMoveChanged, n)
	// What was queued held while it moved (#8166): it goes here now, when it stays here.
	if err != nil {
		if a := d.Store.Agent(m.n.AgentID); a != nil && hasTurn(a) {
			d.live(a.ID).kick()
		}
	}
}

// movesUnderWay are the moves under way, the oldest first.
func (d *Daemon) movesUnderWay() []wire.MoveNotification {
	d.moves.mu.Lock()
	out := make([]wire.MoveNotification, 0, len(d.moves.by))
	for _, m := range d.moves.by {
		out = append(out, m.n)
	}
	d.moves.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}
