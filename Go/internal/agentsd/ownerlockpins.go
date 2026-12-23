package agentsd

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
)

// Owner lock pins (#10307, specs/10129-connector-levels, "Recipient and call authorisation").
// A project member's machine holds only its own person's lock, so it cannot check another
// owner's grant. The member pins the root fingerprint of the owner's lock after the owner tells
// them (out of band: the control plane's word is not the trust). The machine then reads the
// owner's lock chain from the control plane and takes it only when its root is the pinned one.
// A pin is for one person; a lock that grows keeps its root, so the pin stays true.

const (
	ownerLockPinFile = "owner-lock-pins.json"
	ownerLockPinMost = 64
)

func (d *Daemon) ownerLockPinPath() string { return filepath.Join(d.Store.Loc.Root, ownerLockPinFile) }

// readOwnerLockPins is person to the lock's root fingerprint (hex).
func (d *Daemon) readOwnerLockPins() map[string]string {
	pins := map[string]string{}
	if b, err := os.ReadFile(d.ownerLockPinPath()); err == nil {
		_ = json.Unmarshal(b, &pins)
	}
	return pins
}

// PinOwnerLock keeps root, the hex fingerprint of person's lock root, as the one to trust for that
// person. Pinning another root for the same person replaces it: the member chose it.
func (d *Daemon) PinOwnerLock(person, root string) error {
	raw, err := hex.DecodeString(root)
	if err != nil || len(raw) != len(machinelock.Hash{}) || person == "" {
		return errors.New("give the person and the lock's root fingerprint (64 hex digits)")
	}
	d.ownerPinMu.Lock()
	defer d.ownerPinMu.Unlock()
	pins := d.readOwnerLockPins()
	if _, had := pins[person]; !had && len(pins) >= ownerLockPinMost {
		return errors.New("too many owner locks are pinned")
	}
	pins[person] = hex.EncodeToString(raw)
	b, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=64; size=200B an entry; age=until-deleted; applied=on write (PinOwnerLock refuses a 65th person)
	return store.WriteAtomically(d.ownerLockPinPath(), b, 0o600)
}

func (d *Daemon) ownerLockPin(person string) (machinelock.Hash, bool) {
	var root machinelock.Hash
	d.ownerPinMu.Lock()
	defer d.ownerPinMu.Unlock()
	raw, err := hex.DecodeString(d.readOwnerLockPins()[person])
	if err != nil || len(raw) != len(root) {
		return root, false
	}
	copy(root[:], raw)
	return root, true
}
