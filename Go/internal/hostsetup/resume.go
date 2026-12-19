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

// The checkpoint has only what the installer needs after the host joins. The join
// credential stays in its existing one-time hand-off file.
type installCheckpoint struct {
	Finished    bool     `json:"finished,omitempty"`
	Name        string   `json:"name"`
	Digits      string   `json:"digits,omitempty"`
	Runtimes    []string `json:"runtimes,omitempty"`
	Projects    []string `json:"projects,omitempty"`
	Smoke       bool     `json:"smoke,omitempty"`
	ControlOnly bool     `json:"controlOnly,omitempty"`
	NoRuntimes  bool     `json:"noRuntimes,omitempty"`
}

func lockInstaller(root string) (*os.File, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	// store-bounds: not a store: empty advisory lock file.
	lock, err := os.OpenFile(filepath.Join(root, "setup-installer.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func keepInstaller(root string, saved *installCheckpoint) error {
	return withReportLock(root, func() error {
		state, err := readSetupState(root)
		if err != nil {
			return err
		}
		state.Installer = saved
		return saveSetupState(root, state)
	})
}

// ResumeInstaller restarts the interrupted steps once the installed host is up.
// It returns busy when the original installer still holds the run lock.
func ResumeInstaller(ctx context.Context, root, home string, in *Deps) (busy bool, err error) {
	deps := *in // ResumeInstaller fills it in for itself.
	layout := Layout{Root: root, Logs: filepath.Join(root, "logs")}
	if _, err := os.Stat(filepath.Join(root, setupStateFile)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	lock, err := lockInstaller(root)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	state, err := readSetupState(root)
	if err != nil || state.Installer == nil || state.Installer.Finished {
		return false, err
	}
	if !layout.joined() {
		return true, nil
	}
	data, err := os.ReadFile(filepath.Join(root, ReportsFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	recoverSetupState(state.Steps, data)
	saved := state.Installer
	o := Options{Name: saved.Name, Home: home, Runtimes: saved.Runtimes, Projects: saved.Projects,
		Smoke: saved.Smoke, ControlOnly: saved.ControlOnly, NoRuntimes: saved.NoRuntimes}
	deps.defaults()
	reporter := moreReports(ctx, root)
	done := func(step wire.MachineSetupStepID) bool {
		return state.Steps[step].State == wire.MachineSetupStateDone
	}
	if !done(wire.MachineSetupStepIDInstall) {
		reporter.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone, "The host is installed and has joined", "")
	}
	projects := state.Steps[wire.MachineSetupStepIDProjects]
	err = runAfterInstall(ctx, &o, &deps, layout, reporter, winningJoinDigits(root, saved.Digits), done, projects.FromPool != nil && *projects.FromPool)
	if errors.Is(err, errSignInYielded) {
		err = nil
	}
	if ctx.Err() == nil {
		saved.Finished = true
		if keepErr := keepInstaller(root, saved); keepErr != nil {
			err = errors.Join(err, fmt.Errorf("finishing the set-up checkpoint: %w", keepErr))
		}
	}
	return false, err
}
