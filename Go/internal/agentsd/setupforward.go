package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// setupForwardEvery is how often the host looks for a step the installer has said.
const setupForwardEvery = 2 * time.Second

// StartSetupReports sends each step `agentsd install --join` says (setup-reports.jsonl in the
// root, #5356) to the control plane as machine/setupStep. The installer starts this host, so
// what it said before the host had joined is sent when the host has.
func (d *Daemon) StartSetupReports() {
	d.resumeUserSetup()
	d.goJob("resume installer", d.resumeInstaller)
	d.goJob("setup reports", func() {
		d.forwardSetupReports(d.ctx, filepath.Join(d.Store.Loc.Root, hostsetup.ReportsFile), setupForwardEvery)
	})
}

func (d *Daemon) resumeInstaller() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("setup: could not find the home folder: %v", err)
		return
	}
	for {
		if !d.setupRuns.Swap(true) {
			busy, err := hostsetup.ResumeInstaller(d.hostCtx(), d.Store.Loc.Root, home, hostsetup.Deps{Call: d.callOwn, Running: func(string) bool { return true }})
			d.setupRuns.Store(false)
			if err != nil {
				log.Printf("setup: interrupted installer: %v", err)
			}
			if !busy {
				return
			}
		}
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(setupForwardEvery):
		}
	}
}

// forwardSetupReports tails file until ctx ends.
func (d *Daemon) forwardSetupReports(ctx context.Context, file string, every time.Duration) {
	prelude := false
	var retryAt time.Time
	var backoff time.Duration
	watch, next := true, time.Time{}
	// An installer that still runs asks setup/projects within setupInstallerGone (#7559).
	d.projectsAskedAt.Store(time.Now().UnixNano())
	again := d.userSetupChanges()
	for {
		pause := every
		if remaining := time.Until(retryAt); remaining > 0 {
			pause = remaining
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
			// Your set-up began or ended here (Run Again, Send Set-up): a machine whose installer
			// is gone has the steps after it to run (#7559).
			again, watch, next = d.userSetupChanges(), true, time.Time{}
		case <-time.After(pause):
		}
		ask := d.askControl.Load()
		if ask == nil {
			continue
		}
		if time.Now().Before(retryAt) {
			continue
		}
		batch, err := hostsetup.ReadReportBatch(file)
		if err != nil {
			continue
		}
		if batch.Offset < len(batch.Data) {
			watch = true
		}
		prelude = prelude || batch.Offset > 0
		offset, started, refusal := forwardSetupReportLines(ctx, *ask, batch.Data, batch.Offset, prelude, d.controlHas(wire.CapMachineSetupAttempt1))
		prelude = started
		if err := batch.Accept(file, offset); err != nil {
			log.Printf("setup: how far the reports were sent could not be kept: %v", err)
		}
		if offset > batch.Offset || refusal == nil {
			backoff = 0
		}
		if refusal != nil {
			backoff = min(30*time.Second, max(time.Second, 2*backoff))
			retryAt = time.Now().Add(backoff)
			log.Printf("setup: report delivery will retry in %s: %v", backoff, refusal)
		}
		// Acknowledged steps can affect what the control plane asks the host to do.
		if watch && offset == len(batch.Data) && time.Now().After(next) {
			watch = d.continueSetup(ctx)
			next = time.Now().Add(setupWorkEvery)
		}
	}
}

// forwardSetupReportLines sends each whole line after offset, stopping at the
// first refusal. That line stays in the queue until it is accepted.
func forwardSetupReportLines(ctx context.Context, ask askControl, data []byte, offset int, prelude, attempts bool) (int, bool, error) {
	for {
		rest := data[offset:]
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			return offset, prelude, nil
		}
		var report wire.MachineSetupReport
		if json.Unmarshal(rest[:end], &report) != nil {
			log.Printf("setup: skipping invalid report at offset %d", offset)
			offset += end + 1
			continue
		}
		if !prelude && report.Step != wire.MachineSetupStepIDUser && report.Step != wire.MachineSetupStepIDRoot {
			// A pasted installer also joins before it can send its first report.
			for _, step := range []wire.MachineSetupStepID{wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin} {
				if _, err := ask(ctx, wire.CallMachineSetupStep.Name, wire.MachineSetupReport{Step: step, State: wire.MachineSetupStateDone}); err != nil {
					return offset, prelude, err
				}
			}
			prelude = true
		}
		if !attempts {
			report.Attempt = nil
			if report.State == wire.MachineSetupStateWaiting && report.Detail != nil &&
				strings.HasPrefix(*report.Detail, "Trying again in ") {
				report.State = wire.MachineSetupStateRunning
			}
		}
		if _, err := ask(ctx, wire.CallMachineSetupStep.Name, report); err != nil {
			return offset, prelude, err
		}
		offset += end + 1
	}
}
