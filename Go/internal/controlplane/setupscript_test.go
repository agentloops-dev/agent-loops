package controlplane

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestStoredSetupScriptSurvivesTheSenderDisconnect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMemory()
	p := startPlane(t, st, controllink.NewPrivateKey())
	_, mac := p.client("Mac")
	signer := lockKey(t)
	signOnto(t, mac, signer, wire.LockBody{Kind: wire.LockEntryKindRoot, Key: machinelock.PublicKey(signer)})
	sender, target, other := p.host("sender"), p.host("target"), p.host("other")
	add := func(h *fakeHost) {
		key, err := controllink.PublicKey(h.private)
		must(t, err)
		signOnto(t, mac, signer, wire.LockBody{Kind: wire.LockEntryKindAddMachine, Key: key, SealingKey: key, ID: new(h.member.Host)})
	}
	add(sender)
	add(other)
	var lock wire.Lock
	must(t, json.Unmarshal(call(t, mac, "", "lock/get", nil), &lock))
	state, err := machinelock.Check(lock.Entries)
	must(t, err)
	const text = "echo installed\n"
	script := func(scope string, seq int64, content []byte) wire.SetupDeliver {
		r, err := machinelock.SignRecord(signer, state, machinelock.KindSetupScript, "setup", scope, seq, content)
		must(t, err)
		return wire.SetupDeliver{Script: "setup", Text: text, Approval: r}
	}
	content, err := json.Marshal(wire.SetupScriptApproval{Hash: machinelock.ContentHash([]byte(text)), Size: int64(len(text))})
	must(t, err)
	made := script(machinelock.ScopeMade, 1, content)
	send := script(machinelock.ScopeOf(target.member.Host), 2, content)
	key, err := machinelock.MachineSigner(sender.private)
	must(t, err)
	compare := func(host string) {
		t.Helper()
		_, err := p.s.changeMachineSetup(ctx, host, true, func(s *storedSetup) error {
			s.Expect = "123456"
			step := s.step(wire.MachineSetupStepIDCompare)
			step.State, step.Ended = wire.MachineSetupStateDone, new(time.Now())
			return nil
		})
		must(t, err)
	}
	// Without an approval, setupWork allows projects and does not add Your set-up.
	compare(other.member.Host)
	work, err := p.s.setupWork(ctx, other.member.Host)
	must(t, err)
	withoutScript, _, err := p.s.readMachineSetup(ctx, other.member.Host)
	must(t, err)
	if deref(work.WaitUser) || withoutScript.step(wire.MachineSetupStepIDUser) != nil {
		t.Fatalf("machine with no setup.sh has to wait: %+v", work)
	}
	for _, delivery := range []wire.SetupDeliver{made, send} {
		signed, err := machinelock.SignSetupDelivery(key, delivery)
		must(t, err)
		_, err = sender.uplink.Ask(ctx, wire.CallMachineStoreSetupScript.Name, signed)
		must(t, err)
	}
	sender.stop()
	if _, err := target.uplink.Ask(ctx, wire.CallMachineSetupScript.Name, wire.MachineSetupScriptRead{}); err == nil {
		t.Fatal("a machine outside the lock received setup.sh")
	}
	add(target)
	pull := func(h *fakeHost, accepted *string) wire.MachineSetupScriptResult {
		t.Helper()
		raw, err := h.uplink.Ask(ctx, wire.CallMachineSetupScript.Name, wire.MachineSetupScriptRead{Accepted: accepted})
		must(t, err)
		var got wire.MachineSetupScriptResult
		must(t, json.Unmarshal(raw, &got))
		return got
	}
	if got := pull(other, nil); got.Delivery != nil {
		t.Fatal("a different machine received the pending send")
	}
	got := pull(target, nil)
	if got.Delivery == nil || got.ID == nil || got.Delivery.Setup.Text != text || got.Delivery.Setup.Approval.Scope != send.Approval.Scope {
		t.Fatalf("pending setup.sh: %+v", got)
	}
	pull(target, got.ID)
	pull(target, got.ID)
	if got := pull(target, nil); got.Delivery != nil {
		t.Fatal("an acknowledged send was offered again")
	}

	// An installer that showed its join digits must wait for Your set-up.
	compare(target.member.Host)
	work, err = p.s.setupWork(ctx, target.member.Host)
	must(t, err)
	if work.WaitUser == nil || !*work.WaitUser {
		t.Fatalf("projects can start before setup.sh: %+v", work)
	}
	got = pull(target, nil)
	if got.Delivery == nil || got.Delivery.Setup.Made == nil || !*got.Delivery.Setup.Made || got.ID != nil || got.Delivery.Setup.Text != text {
		t.Fatalf("approved setup.sh: %+v", got)
	}
	stored, _, err := p.s.readMachineSetup(ctx, target.member.Host)
	must(t, err)
	user := stored.index(wire.MachineSetupStepIDUser)
	if user < 0 || user >= stored.index(wire.MachineSetupStepIDProjects) || stored.Steps[user].State != wire.MachineSetupStateNeedsYou {
		t.Fatalf("Your set-up should precede Pull projects while delivery is pending: %+v", stored.Steps)
	}
	report := wire.MachineSetupReport{
		Step: wire.MachineSetupStepIDUser, State: wire.MachineSetupStateFailed,
		Hash: new(machinelock.ContentHash([]byte(text))), Error: new("setup.sh exited with status 1"),
	}
	must(t, p.s.setupStep(ctx, target.member.Host, report))
	work, err = p.s.setupWork(ctx, target.member.Host)
	must(t, err)
	if !deref(work.UserFailed) || work.From != nil {
		t.Fatalf("projects can start after setup.sh failed: %+v", work)
	}
}

func TestStoredSetupSendLimitAndExpiry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMemory()
	now := time.Now()
	for i := range setupSendsMost {
		host := string(rune('a' + i))
		slot := setupSendSlot{ID: host, Expires: now.Add(setupSendAge)}
		must(t, reserveSetupSend(ctx, st, "sam", host, slot, now))
	}
	slot := setupSendSlot{ID: "new", Expires: now.Add(2 * setupSendAge)}
	if err := reserveSetupSend(ctx, st, "sam", "new", slot, now); err == nil {
		t.Fatal("accepted a 101st pending send")
	}
	must(t, reserveSetupSend(ctx, st, "sam", "new", slot, now.Add(setupSendAge)))
}
