package agentsd

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// wireCall calls a method of d as a connection of c does, with its params as JSON.
func wireCall[R any](t *testing.T, d *Daemon, c *Client, method string, params any) (R, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.handlers[method](context.Background(), c, raw)
	var r R
	if err != nil {
		return r, err
	}
	b, _ := json.Marshal(out)
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r, nil
}

func TestAPinSetOverTheWireLetsAMembersCallThroughAndAWrongPinRefusesIt(t *testing.T) {
	m := newMemberRig(t)
	d, scope := m.r.d, m.r.scope
	own := &Client{}
	call := func() (*UserCallOutcome, error) {
		return d.callUserConnector(t.Context(), scope, "mail", "s1", "send", json.RawMessage(`{}`), m.leaderReply(t, m.leader))
	}
	// The owner reads the fingerprint of their lock; it is the lock's root.
	// The member's own machine reads its own person's lock the same way.
	mine, err := wireCall[wire.LockFingerprint](t, d, own, "daemon/lockFingerprint", wire.Empty{})
	if err != nil || mine.Person != m.r.state.Person || mine.Root != m.r.state.Root.String() {
		t.Fatalf("%+v %v", mine, err)
	}
	// Nothing pinned: the call is refused.
	if _, err := call(); err == nil {
		t.Fatal("the call went with no pin")
	}
	// A wrong pin set over the wire refuses it.
	wrong := wire.LockFingerprint{Person: "ola", Root: m.r.state.Root.String()}
	if _, err := wireCall[wire.Empty](t, d, own, "daemon/ownerLockPin", wrong); err != nil {
		t.Fatal(err)
	}
	if _, err := call(); err == nil {
		t.Fatal("the call went under the wrong pin")
	}
	// The root the owner told: the call goes.
	right := wire.LockFingerprint{Person: "ola", Root: m.root(t)}
	if _, err := wireCall[wire.Empty](t, d, own, "daemon/ownerLockPin", right); err != nil {
		t.Fatal(err)
	}
	if out, err := call(); err != nil || out.Status != wire.UserConnectorStatusOk {
		t.Fatalf("%+v %v", out, err)
	}
	pins, err := wireCall[wire.OwnerLockPins](t, d, own, "daemon/ownerLockPins", wire.Empty{})
	if err != nil || len(pins.Pins) != 1 || pins.Pins[0] != right {
		t.Fatalf("%+v %v", pins, err)
	}
	// Removing the pin refuses the call again.
	if _, err := wireCall[wire.Empty](t, d, own, "daemon/ownerLockUnpin", wire.OwnerLockUnpin{Person: "ola"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call(); err == nil {
		t.Fatal("the call went after the pin was removed")
	}
	if pins, _ := wireCall[wire.OwnerLockPins](t, d, own, "daemon/ownerLockPins", wire.Empty{}); len(pins.Pins) != 0 {
		t.Fatalf("%+v", pins)
	}
	// A fingerprint that is not 64 hex digits is refused.
	if _, err := wireCall[wire.Empty](t, d, own, "daemon/ownerLockPin", wire.LockFingerprint{Person: "ola", Root: "abc"}); err == nil {
		t.Fatal("a short fingerprint was pinned")
	}
}

func TestAPinIsNotSetThroughTheControlPlaneOnAMachineWithNoLock(t *testing.T) {
	d, _ := start(t, t.TempDir())
	checked := &Client{checked: true}
	if _, err := wireCall[wire.Empty](t, d, checked, "daemon/ownerLockPin", wire.LockFingerprint{Person: "ola", Root: "00000000000000000000000000000000000000000000000000000000000000aa"}); err == nil {
		t.Fatal("the control plane set a pin on a machine with no lock")
	}
	if len(d.OwnerLockPins()) != 0 {
		t.Fatal("a pin was kept")
	}
	if _, err := wireCall[wire.LockFingerprint](t, d, &Client{}, "daemon/lockFingerprint", wire.Empty{}); err == nil {
		t.Fatal("a machine with no lock gave a fingerprint")
	}
}
