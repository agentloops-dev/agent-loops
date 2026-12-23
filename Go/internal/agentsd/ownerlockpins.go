package agentsd

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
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
	return d.writeOwnerLockPins(pins)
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

// UnpinOwnerLock forgets the pin for person. A call to that person's user connector is refused
// until a root is pinned again.
func (d *Daemon) UnpinOwnerLock(person string) error {
	d.ownerPinMu.Lock()
	defer d.ownerPinMu.Unlock()
	pins := d.readOwnerLockPins()
	if _, had := pins[person]; !had {
		return nil
	}
	delete(pins, person)
	return d.writeOwnerLockPins(pins)
}

// OwnerLockPins is the pins, by person (#10325).
func (d *Daemon) OwnerLockPins() []wire.LockFingerprint {
	d.ownerPinMu.Lock()
	defer d.ownerPinMu.Unlock()
	pins := d.readOwnerLockPins()
	out := make([]wire.LockFingerprint, 0, len(pins))
	for person, root := range pins {
		out = append(out, wire.LockFingerprint{Person: person, Root: root})
	}
	slices.SortFunc(out, func(a, b wire.LockFingerprint) int { return cmp.Compare(a.Person, b.Person) })
	return out
}

// pinGate refuses a pin change that the control plane could forge: on a connection it carries,
// only a request that a client of this machine's lock vouched for is taken, so the machine must
// hold a lock. daemon.sock is this account's own and is not checked.
func (d *Daemon) pinGate(c *Client) error {
	if !c.checked {
		return nil
	}
	if state, _ := d.heldLock(); state == nil {
		return &Error{Code: CodeNotPermitted, Message: "This machine holds no lock yet, so a request through the control plane cannot set what it trusts."}
	}
	return nil
}

// registerOwnerLockPins serves what the owner and a member do over the wire (#10325): the
// owner reads the root fingerprint of their lock and tells the member out of band; the member
// pins it, lists the pins and removes one. A call to a user connector of the owner passes only
// under the pinned root (userconnectorcall.go). No client draws this yet.
func (d *Daemon) registerOwnerLockPins() {
	On(d, wire.CallDaemonLockFingerprint, func(_ context.Context, c *Client, _ wire.Empty) (wire.LockFingerprint, error) {
		if err := d.pinGate(c); err != nil {
			return wire.LockFingerprint{}, err
		}
		state, _ := d.heldLock()
		if state == nil {
			return wire.LockFingerprint{}, &Error{Code: wire.FailureNotSupported, Message: "This machine holds no lock yet, so it has no fingerprint to tell."}
		}
		return wire.LockFingerprint{Person: state.Person, Root: state.Root.String()}, nil
	})
	On(d, wire.CallDaemonOwnerLockPin, func(_ context.Context, c *Client, p wire.LockFingerprint) (wire.Empty, error) {
		if err := d.pinGate(c); err != nil {
			return wire.Empty{}, err
		}
		if err := d.PinOwnerLock(p.Person, p.Root); err != nil {
			return wire.Empty{}, Invalid("%s", err.Error())
		}
		return wire.Empty{}, nil
	})
	On(d, wire.CallDaemonOwnerLockPins, func(_ context.Context, _ *Client, _ wire.Empty) (wire.OwnerLockPins, error) {
		return wire.OwnerLockPins{Pins: d.OwnerLockPins()}, nil
	})
	On(d, wire.CallDaemonOwnerLockUnpin, func(_ context.Context, c *Client, p wire.OwnerLockUnpin) (wire.Empty, error) {
		if err := d.pinGate(c); err != nil {
			return wire.Empty{}, err
		}
		return wire.Empty{}, d.UnpinOwnerLock(p.Person)
	})
}

func (d *Daemon) writeOwnerLockPins(pins map[string]string) error {
	b, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	// store-bounds: kind=key-value; count=64; age=until-deleted; applied=on write (refused)
	return store.WriteAtomically(d.ownerLockPinPath(), b, 0o600)
}
