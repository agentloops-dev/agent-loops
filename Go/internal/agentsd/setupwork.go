package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const setupWorkEvery = 5 * time.Second

type machineSetupBook struct {
	setupRuns atomic.Bool
	setupWake chan struct{}
}

func (d *Daemon) wakeSetupWork() {
	select {
	case d.setupWake <- struct{}{}:
	default:
	}
}

func (d *Daemon) askSetupWork(ctx context.Context) (wire.MachineSetupWork, error) {
	var work wire.MachineSetupWork
	ask := d.askControl.Load()
	if ask == nil {
		return work, errors.New("this machine is not connected to the control plane")
	}
	ctx, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	raw, err := (*ask)(ctx, wire.CallMachineSetupWork.Name, wire.Empty{})
	if err != nil {
		return work, err
	}
	err = json.Unmarshal(raw, &work)
	return work, err
}

// noSetupWork says err is from a control plane that has no machine/setupWork.
func noSetupWork(err error) bool {
	var refused *controllink.AskError
	return errors.As(err, &refused) && refused.Code == CodeMethodNotFound
}

// continueSetup asks what the machine's set-up has left, and runs it. It says false when
// nothing is left to ask for: no pool made the machine and nothing waits, or it is ready.
func (d *Daemon) continueSetup(ctx context.Context) bool {
	work, err := d.askSetupWork(ctx)
	if err != nil {
		return !noSetupWork(err)
	}
	if work.Retry != nil {
		d.retrySetupStep(&work)
		return true
	}
	if work.Done {
		return false
	}
	if work.From == nil || d.setupRuns.Swap(true) {
		return true
	}
	from := *work.From
	d.goJob("set-up steps", func() {
		defer d.setupRuns.Store(false)
		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("set-up: no home folder: %v", err)
			return
		}
		// A machine that no pool made has the steps its installer did not run (#7559).
		o := d.setupOptions(home, &work)
		deps := hostsetup.Deps{Call: d.callOwn}
		if err := hostsetup.Continue(d.hostCtx(), &o, &deps, d.Store.Loc.Root, from); err != nil {
			log.Printf("set-up: from %s: %v", from, err)
		}
	})
	return true
}

// retrySetupStep runs the step supplied by the control plane. Your set-up can run
// while the installer waits for it, so it has its own lock.
func (d *Daemon) retrySetupStep(work *wire.MachineSetupWork) {
	step := *work.Retry
	if work.RetryAt != nil {
		if err := hostsetup.WakeScheduledRetry(d.Store.Loc.Root, step, *work.RetryAt); err != nil {
			log.Printf("set-up: wake %s: %v", step, err)
		}
	}
	if step == wire.MachineSetupStepIDUser {
		if d.controlHas(wire.CapMachineSetupScript1) {
			d.userSetupMu.Lock()
			had, err := d.readUserSetup()
			d.userSetupMu.Unlock()
			if err == nil && had.Text == "" {
				return // The script poll takes an approval when it is available.
			}
		}
		if err := d.runUserSetupAgain(); err != nil && !errors.Is(err, errSetupRuns) {
			rep := hostsetup.MoreReports(d.hostCtx(), d.Store.Loc.Root)
			rep.Say(step, wire.MachineSetupStateRunning, "Trying setup.sh again", "")
			rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		}
		return
	}
	if err := hostsetup.RequestSignInYield(d.Store.Loc.Root, step); err != nil {
		log.Printf("set-up: make room for retry of %s: %v", step, err)
	}
	if d.setupRuns.Swap(true) {
		return
	}
	d.goJob("retry set-up step", func() {
		defer d.setupRuns.Store(false)
		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("set-up: no home folder: %v", err)
			return
		}
		o := d.setupOptions(home, work)
		deps := hostsetup.Deps{Call: d.callOwn, RootFolder: rootSetupFolder}
		if err := hostsetup.RetryStep(d.hostCtx(), &o, &deps, d.Store.Loc.Root, step); err != nil {
			log.Printf("set-up: retry %s: %v", step, err)
		}
	})
}

func (d *Daemon) setupOptions(home string, work *wire.MachineSetupWork) hostsetup.Options {
	o := hostsetup.Options{Name: d.ownName(), Home: home, FromPool: work.Claimed, Smoke: !work.Pool || work.Claimed}
	return o
}

// ownConn is the connection of a call this host makes of itself: nothing is written to it.
type ownConn struct{}

func (ownConn) Write(string) error { return nil }
func (ownConn) In() <-chan string  { return nil }
func (ownConn) Close()             {}
func (ownConn) Device() string     { return "" }

// callOwn is one call of this host's own methods, as its installer makes on daemon.sock.
func (d *Daemon) callOwn(method string, params any) (json.RawMessage, error) {
	h := d.handlers[method]
	if h == nil {
		return nil, Invalid("there is no method %s", method)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	out, err := h(d.hostCtx(), &Client{ID: nextClient.Add(1), Role: RoleControl, conn: ownConn{}, d: d}, raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
