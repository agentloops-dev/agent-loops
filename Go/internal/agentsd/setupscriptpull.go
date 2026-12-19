package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func setupApprovalID(r *wire.LockRecord) string {
	return machinelock.ContentHash(machinelock.RecordData(*r))
}

func (d *Daemon) storeSetupScript(ctx context.Context, delivery *wire.SetupDeliver) error {
	ask := d.askControl.Load()
	if ask == nil {
		return Invalid("This machine is offline. Connect it to store setup.sh.")
	}
	signer, err := d.machineSigner()
	if err != nil {
		return err
	}
	signed, err := machinelock.SignSetupDelivery(signer, *delivery)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	_, err = (*ask)(ctx, wire.CallMachineStoreSetupScript.Name, signed)
	var refusal *controllink.AskError
	if errors.As(err, &refusal) {
		return &Error{Code: refusal.Code, Message: refusal.Message}
	}
	return err
}

// publishSetupScript also migrates an approval kept before the store existed.
// It sends the saved approved bytes, which may differ from the file on disk.
func (d *Daemon) publishSetupScript(ctx context.Context) error {
	d.setupPublishMu.Lock()
	defer d.setupPublishMu.Unlock()
	d.setupScriptsMu.Lock()
	kept, err := d.readApprovedSetup()
	d.setupScriptsMu.Unlock()
	if err != nil {
		return err
	}
	script := kept.Scripts["setup"]
	r, ok := script.Approvals[machinelock.ScopeMade]
	text := script.Text
	if kept.MadeRemoved != nil {
		r, ok, text = *kept.MadeRemoved, true, ""
	}
	if !ok || d.setupPublished == setupApprovalID(&r) {
		return nil
	}
	state, _ := d.heldLock()
	if state == nil {
		return notInLock("Your set-up waits for this machine to join your lock.")
	}
	if _, err := machinelock.CheckRecord(state, r); err != nil {
		return nil // A replaced lock cannot publish old approvals.
	}
	if err := d.storeSetupScript(ctx, &wire.SetupDeliver{Script: "setup", Text: text, Approval: r}); err != nil {
		return err
	}
	d.setupPublished = setupApprovalID(&r)
	return nil
}

func (d *Daemon) watchSetupScripts() {
	ctx := d.hostCtx()
	pause := time.Second
	var rejected string
	for ctx.Err() == nil {
		if ask := d.askControl.Load(); ask != nil && d.controlHas(wire.CapMachineSetupScript1) {
			publish := d.publishSetupScript(ctx)
			pull := d.pullSetupScript(ctx, *ask, &rejected)
			if publish == nil && pull == nil {
				pause = setupWorkEvery
			} else {
				pause = min(2*pause, 30*time.Second)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (d *Daemon) pullSetupScript(ctx context.Context, ask askControl, rejected *string) error {
	state, pinned := d.heldLock()
	if !pinned || state == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	raw, err := ask(ctx, wire.CallMachineSetupScript.Name, wire.MachineSetupScriptRead{})
	if err != nil {
		return err
	}
	var result wire.MachineSetupScriptResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if result.Delivery == nil {
		return nil
	}
	p := result.Delivery.Setup
	id := setupApprovalID(&p.Approval) + scriptHash(p.Text)
	if id == *rejected {
		return nil
	}
	sender, err := machinelock.CheckSetupSender(state, *result.Delivery)
	if err != nil {
		err = notInLock("The machine that signed setup.sh is not in your lock.")
	} else {
		err = d.keepSetupDelivery(p, sender.ID, true, func(made bool) error {
			_, err := d.checkSetupApproval(p.Script, p.Text, &p.Approval, made, true)
			return err
		})
	}
	if err != nil {
		if failureCode(err) == wire.FailureNotInLock || failureCode(err) == CodeInvalidParams && !errors.Is(err, errSetupRuns) {
			*rejected = id
			hostsetup.MoreReports(d.hostCtx(), d.Store.Loc.Root).Say(wire.MachineSetupStepIDUser,
				wire.MachineSetupStateFailed, "", "This setup.sh is not one this machine can trust.")
		} else if !errors.Is(err, errSetupRuns) {
			log.Printf("set-up: could not keep setup.sh: %v", err)
		}
		return err
	}
	if result.ID != nil {
		_, err = ask(ctx, wire.CallMachineSetupScript.Name, wire.MachineSetupScriptRead{Accepted: result.ID})
	}
	return err
}
