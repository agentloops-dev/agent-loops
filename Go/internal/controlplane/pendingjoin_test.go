package controlplane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestPendingManualJoinRejectsPriorCodeAcrossCopies(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	mem := store.NewMemory()
	private := controllink.NewPrivateKey()
	a := startPlane(t, mem, private)
	b := startPlane(t, mem, private)
	owner := a.s.localOwner()
	first, setup, err := a.s.beginPendingJoin(ctx, owner, true, false, controllink.CodeLifetime)
	must(t, err)
	old, err := controllink.ParseCode(first.Text)
	must(t, err)
	// Copy A can have read the old code before B rotates the setup.
	stale, err := a.s.codes.Stored(ctx, old.ID(), true)
	must(t, err)
	_, err = a.s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		st.PendingJoin.CodeExpiry = time.Now().Add(-time.Second)
		return nil
	})
	must(t, err)
	if _, err := b.s.retryPendingJoin(ctx, setup, "another-person"); err == nil {
		t.Fatal("another person could retry the manual join")
	}
	retry, err := b.s.retryPendingJoin(ctx, setup, owner)
	must(t, err)
	if deref(retry.Attempt) != 2 || deref(retry.State) != wire.MachineSetupStateNeedsYou ||
		retry.Code.Text == first.Text || !strings.Contains(deref(retry.Code.Command), retry.Code.Text) {
		t.Fatal("Retry did not return a fresh command")
	}
	public, err := controllink.PublicKey(controllink.NewPrivateKey())
	must(t, err)
	if err := a.s.claimPendingJoin(ctx, stale.PendingSetup, old.ID(), public); err == nil {
		t.Fatal("a copy admitted the old code after rotation")
	}
	again, err := b.s.retryPendingJoin(ctx, setup, owner)
	must(t, err)
	if again.Code.Text != retry.Code.Text {
		t.Fatal("retry after a lost reply minted another code")
	}
	code, err := controllink.ParseCode(retry.Code.Text)
	must(t, err)
	member, err := controllink.Enroll(ctx, t.TempDir(), code, controllink.NewPrivateKey(),
		controllink.MachineHello{Name: new("manual-linux"), Platform: "linux"})
	must(t, err)
	if member.Host != setup || b.s.ownerOf(setup) != owner {
		t.Fatal("the manual command changed the setup ID or owner")
	}
}

func TestPreparedJoinRequiresItsGuestAndWorkspace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	first, setup, err := p.s.beginPendingJoin(ctx, p.s.localOwner(), false, true, controllink.CodeLifetime)
	must(t, err)
	base, err := controllink.ParseCode(first.Text)
	must(t, err)
	p.s.keepJoinWait(providers.JoinWait{Host: setup, Provider: "do-1", Workspace: "12345"})
	guest := controllink.NewPrivateKey()
	pub, err := controllink.PublicKey(guest)
	must(t, err)
	other, err := controllink.PublicKey(controllink.NewPrivateKey())
	must(t, err)
	if _, err := p.s.guestPendingJoin(ctx, setup, "54321", 0, pub); err == nil {
		t.Fatal("a different workspace registered")
	}
	if pendingJoinOverSocket(t, base, setup, "12345", 0, guest) != "registered" {
		t.Fatal("the guest did not register")
	}
	if _, err := p.s.guestPendingJoin(ctx, setup, "12345", 0, other); err == nil {
		t.Fatal("a second key replaced the guest key")
	}
	_, err = p.s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		pending := st.PendingJoin
		pending.Attempt, pending.Marked, pending.CodeID = 2, true, ""
		pending.DeliveryDeadline = time.Now().Add(time.Minute)
		return nil
	})
	must(t, err)
	if _, err := p.s.guestPendingJoin(ctx, setup, "12345", 1, nil); err == nil {
		t.Fatal("the previous generation could fetch a code")
	}
	raw := pendingJoinOverSocket(t, base, setup, "12345", 2, guest)
	again, err := p.s.guestPendingJoin(ctx, setup, "12345", 2, nil)
	must(t, err)
	if raw == "" || deref(again) != raw {
		t.Fatal("the guest did not recover the same code after a lost reply")
	}
	code, err := controllink.ParseCode(raw)
	must(t, err)
	if code.ID() == base.ID() {
		t.Fatal("the guest received the first code again")
	}
	if err := p.s.claimPendingJoin(ctx, setup, code.ID(), other); err == nil {
		t.Fatal("another key claimed the replacement")
	}
	hello := controllink.MachineHello{Name: new("provider-linux"), Platform: "linux"}
	if _, err := controllink.Enroll(ctx, t.TempDir(), code, guest, hello); err == nil {
		t.Fatal("the code by itself gained admission")
	}
	member, err := controllink.EnrollPreparedAs(ctx, t.TempDir(), code, guest, hello, nil)
	must(t, err)
	if member.Host != setup || p.s.madeWorkspace(ctx, setup).Workspace != "12345" {
		t.Fatal("the replacement lost its original workspace binding")
	}
}

func pendingJoinOverSocket(t *testing.T, initial *controllink.Code, setup, workspace string, attempt int64, guest []byte) string {
	t.Helper()
	id := controllink.PendingJoinIdentity(setup, attempt)
	credentials := controllink.Credentials{Identity: id, Kind: "host", ControlKey: initial.ControlKey}
	var bootstrap []byte
	if attempt == 0 {
		key, err := controllink.PublicKey(guest)
		must(t, err)
		credentials.PublicKey, bootstrap = key, initial.Secret
	}
	key, err := controllink.PendingJoinKey(guest, initial.ControlKey, bootstrap, id)
	must(t, err)
	credentials.Key = key
	link, _, err := controllink.Join(t.Context(), initial.URL, initial.Pin, credentials)
	must(t, err)
	defer link.Close()
	data, err := json.Marshal(workspace)
	must(t, err)
	must(t, link.Write(t.Context(), string(data)))
	answer, err := link.Read(t.Context())
	must(t, err)
	var result string
	must(t, json.Unmarshal([]byte(answer), &result))
	return result
}
