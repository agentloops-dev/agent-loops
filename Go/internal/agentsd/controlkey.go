package agentsd

import (
	"path/filepath"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// controlKeyState is the control key of the control plane this machine joined, which a
// control plane's move here checks (controlreceive.go). orgMu also guards the suspension
// and the turns it holds (usersuspend.go).
type controlKeyState struct {
	orgMu sync.Mutex
	// orgKey is the control key this machine trusts; nil when it has no control plane.
	orgKey []byte
	// workHeld is the line each agent's waiting turn was given (holdsForWork), so it is
	// said once.
	workHeld map[wire.UUID]string
}

// SetControlKey is the control key of the control plane this machine joined.
func (d *Daemon) SetControlKey(key []byte) {
	d.orgMu.Lock()
	d.orgKey = append([]byte(nil), key...)
	d.orgMu.Unlock()
}

// ControlKeyRotated is the control plane's new key (#997).
func (d *Daemon) ControlKeyRotated(key []byte) { d.SetControlKey(key) }

// orgPath is a file in this machine's store folder.
func (d *Daemon) orgPath(name string) string { return filepath.Join(d.Store.Loc.Root, name) }
