package hostsetup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// RetryStep runs one step in the host. The installer lock also covers a manual install
// that is still running. In that case the request stays on the control plane.
func RetryStep(ctx context.Context, opts *Options, deps *Deps, root string, step wire.MachineSetupStepID) error {
	o, d := *opts, *deps // RetryStep fills in both for itself.
	lock, err := lockInstaller(root)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := readSetupState(root)
	if err != nil {
		return err
	}
	if saved := state.Installer; saved != nil {
		o.Runtimes = saved.Runtimes
		o.ControlOnly = saved.ControlOnly
		o.Smoke = o.Smoke && (saved.Smoke || o.FromPool)
		if !o.FromPool {
			o.Projects = saved.Projects
		}
	}
	d.defaults()
	rep := moreReports(ctx, root)
	previous := state.Steps[step]
	running := wire.MachineSetupReport{Step: step, State: wire.MachineSetupStateRunning, Detail: new("Trying again"), Attempt: new(max(1, setupAttempt(previous.Attempt)) + 1)}
	if step == wire.MachineSetupStepIDCompare {
		running.Code = previous.Code
		if running.Code == nil && state.Installer != nil && state.Installer.Digits != "" {
			running.Code = &state.Installer.Digits
		}
		previous.Code = running.Code
	}
	rep.say(&running)
	if err := retryStep(ctx, &o, &d, rep, &previous, step); err != nil {
		if errors.Is(err, errSignInYielded) {
			return nil
		}
		// Root and sign-in can already have reported a more specific failure.
		if state, readErr := readSetupState(root); readErr == nil && state.Steps[step].State != wire.MachineSetupStateFailed {
			rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		}
		return err
	}
	return nil
}

func retryStep(ctx context.Context, o *Options, d *Deps, rep *Reporter, previous *queuedReport, step wire.MachineSetupStepID) error {
	say := func(string, ...any) {}
	switch step {
	case wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects,
		wire.MachineSetupStepIDSignIn, wire.MachineSetupStepIDSmoke:
		if o.ControlOnly {
			rep.Say(step, wire.MachineSetupStateDone, controlOnlyStep, "")
			return nil
		}
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
		wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRoot, wire.MachineSetupStepIDUser:
		// These steps run on a control-only machine too.
	}
	if !o.Smoke && (step == wire.MachineSetupStepIDSignIn || step == wire.MachineSetupStepIDSmoke) {
		rep.Say(step, wire.MachineSetupStateDone, "Skipped by the installer options", "")
		return nil
	}
	switch step {
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin:
		// Only the registered host takes this request. Check that it still answers
		// the control plane without provisioning a second machine or replacing its key.
		rep.Say(step, wire.MachineSetupStateDone, "The machine has joined", "")
	case wire.MachineSetupStepIDInstall:
		// Only the joined host takes this request. The installed program is already running.
		rep.Say(step, wire.MachineSetupStateDone, "The host is installed and has joined", "")
	case wire.MachineSetupStepIDCompare:
		digits := ""
		if previous.Code != nil {
			digits = *previous.Code
		}
		rep.Compared("Checking the digits from this machine's join code", digits)
	case wire.MachineSetupStepIDRoot:
		if _, err := os.Stat(filepath.Join(d.RootFolder, "root.sh")); err != nil {
			return fmt.Errorf("root.sh is not available: %w", err)
		}
		return RootAgain(ctx, d, rep.root)
	case wire.MachineSetupStepIDRuntimes:
		return installRuntimes(ctx, o, d, rep, say)
	case wire.MachineSetupStepIDProjects:
		_, err := prepareProjects(ctx, o, d, filepath.Join(rep.root, "logs"), rep, say)
		return err
	case wire.MachineSetupStepIDSignIn:
		return SignIn(ctx, o, d, rep, say)
	case wire.MachineSetupStepIDSmoke:
		return Smoke(ctx, o, d, rep, say)
	case wire.MachineSetupStepIDUser:
		return fmt.Errorf("the host cannot run set-up step %s again", step)
	default:
		return fmt.Errorf("the host cannot run set-up step %s again", step)
	}
	return nil
}
