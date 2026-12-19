package hostsetup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/execfile"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// DefaultRuntimes are the runtimes installed when none is named and machine/setupWork
// leaves the list out: Claude and Codex, from the Node toolsets the control plane carries.
// A remote machine otherwise installs each runtime that is working on this Mac (#8247).
var DefaultRuntimes = []string{"claude", "codex"}

// Options is one run of the installer.
type Options struct {
	// Join is the host code (agents-control:…) the control plane made for this machine.
	Join string
	// Name is this machine's name; the host's name and AGENTS_MACHINE.
	Name string
	// Home is the machine user's home; the host lives in <Home>/.agents-server.
	Home string
	// Runtimes to install; DefaultRuntimes when empty.
	Runtimes []string
	// Projects are the folders on this machine whose set-up script runs.
	Projects []string
	// FromPool is a catch-up on a machine a warm pool made: AGENTS_FROM_POOL=1.
	FromPool bool
	// Executable is the running program, which becomes the host when none is installed.
	Executable string
	// Smoke runs step 8 after the others pass: one short session on this machine.
	Smoke bool
	// ControlOnly is a machine with the control role alone (#7314): the host joins with roles
	// ["control"] and takes no agent work, so steps 5 to 8 have nothing to do.
	ControlOnly bool
	// NoRuntimes is a machine whose environment runs no sessions (#8086): the host joins and
	// starts, and step 5 installs no runtime, with no sign-in or smoke after it.
	NoRuntimes bool
}

// Deps are what the installer does outside itself, so a test can stand in for each.
type Deps struct {
	// StartHost starts the host with its root and name, as a systemd user service or detached.
	StartHost func(binary, root, name string) (how string, err error)
	// Call makes one call on the running host's socket and returns its result.
	Call func(method string, params any) (json.RawMessage, error)
	// Running says whether a host holds the root.
	Running func(root string) bool
	// Poll is how often a wait looks again.
	Poll time.Duration
	// JoinWait and RuntimeWait bound the waits for the host to join and a runtime to install.
	JoinWait, RuntimeWait time.Duration
	// ScriptTimeout bounds one project's script.
	ScriptTimeout time.Duration
	// SmokeWait bounds all attempts to get an answer and a finished turn.
	SmokeWait  time.Duration
	retryDelay time.Duration
	personWait time.Duration
	// RootFolder is where the first boot keeps root.sh and its result (RootFolder when empty);
	// RootWait bounds the wait for that result (RootWait when zero).
	RootFolder string
	RootWait   time.Duration
	// KeyWait is how long step 7 is running, for a client to write a key it has, before it
	// says it needs the person.
	KeyWait time.Duration
	Out     io.Writer
}

func (d *Deps) defaults() {
	if d.Poll == 0 {
		d.Poll = time.Second
	}
	if d.JoinWait == 0 {
		d.JoinWait = controllink.JoinRetryWindow
	}
	if d.RuntimeWait == 0 {
		d.RuntimeWait = 10 * time.Minute
	}
	if d.ScriptTimeout == 0 {
		d.ScriptTimeout = ScriptTimeout
	}
	if d.RootFolder == "" {
		d.RootFolder = RootFolder
	}
	if d.RootWait == 0 {
		d.RootWait = RootWait
	}
	if d.KeyWait == 0 {
		d.KeyWait = 15 * time.Second
	}
	if d.SmokeWait == 0 {
		d.SmokeWait = SmokeTimeout
	}
	if d.retryDelay == 0 {
		d.retryDelay = time.Second
	}
	if d.personWait == 0 {
		d.personWait = 24 * time.Hour
	}
	if d.Out == nil {
		d.Out = io.Discard
	}
}

// Layout is where the host is on this machine.
type Layout struct{ Dir, Bin, Root, Logs string }

// LayoutOf is the host's folders under home, as install.sh makes them.
func LayoutOf(home string) Layout {
	d := filepath.Join(home, ".agents-server")
	return Layout{Dir: d, Bin: filepath.Join(d, "bin"), Root: filepath.Join(d, "root"), Logs: filepath.Join(d, "root", "logs")}
}

// Joined says whether a host of this install has joined a control plane.
func (l Layout) Joined() bool { return l.joined() }

func (l Layout) joined() bool {
	_, err := os.Stat(filepath.Join(l.Root, "control-host.json"))
	return err == nil
}

// Run does steps 3 to 6, with Root set-up after 4 when the first boot runs root.sh, then 8 when o.Smoke, and says each. It returns the first step's error of those that
// failed, or nil when all four are done. A step that failed does not stop the one beside it
// (5 and 6 run together), but steps 5 and 6 do not start when 3 or 4 failed.
func Run(ctx context.Context, opts *Options, deps *Deps) error {
	o, d := *opts, *deps // Run fills in both for itself.
	d.defaults()
	l := LayoutOf(o.Home)
	if o.Name == "" {
		o.Name, _ = os.Hostname()
	}
	rep, err := NewReporter(l.Root)
	if err != nil {
		return err
	}
	lock, err := lockInstaller(l.Root)
	if err != nil {
		return fmt.Errorf("could not start the installer: %w", err)
	}
	defer lock.Close()
	rep.ctx = ctx
	digits := ""
	if code, err := controllink.ParseCode(o.Join); err == nil {
		digits = code.Digits()
	}
	saved := &installCheckpoint{Name: o.Name, Digits: digits, Runtimes: o.Runtimes,
		Projects: o.Projects, Smoke: o.Smoke, ControlOnly: o.ControlOnly, NoRuntimes: o.NoRuntimes}
	if err := keepInstaller(l.Root, saved); err != nil {
		return err
	}
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Checking this machine", "")
	detail, err := installAgents(ctx, &o, &d, l, rep)
	if err != nil {
		rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateFailed, "", err.Error())
		err = fmt.Errorf("install: %w", err)
	} else {
		rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateDone, detail, "")
		fmt.Fprintf(d.Out, "Install Agents: %s\n", detail)
		state, stateErr := readSetupState(l.Root)
		if stateErr != nil {
			return stateErr
		}
		done := func(step wire.MachineSetupStepID) bool {
			return step == wire.MachineSetupStepIDSmoke && state.Steps[step].State == wire.MachineSetupStateDone
		}
		err = runAfterInstall(ctx, &o, &d, l, rep, winningJoinDigits(l.Root, digits), done, false)
	}
	if errors.Is(err, errSignInYielded) {
		err = nil // The host takes the queued retry once the lock is free.
	}
	if ctx.Err() == nil {
		saved.Finished = l.joined() || !waitingForJoinRefresh(l.Root)
		return errors.Join(err, keepInstaller(l.Root, saved))
	}
	return err
}

func waitingForJoinRefresh(root string) bool {
	_, err := os.Stat(filepath.Join(root, controllink.JoinRefreshFile))
	return err == nil
}

func winningJoinDigits(root, original string) string {
	digits, err := os.ReadFile(filepath.Join(root, controllink.JoinDigitsFile))
	if err == nil && len(digits) == len(original) && len(digits) > 0 {
		return string(digits)
	}
	return original
}

func runAfterInstall(ctx context.Context, o *Options, d *Deps, l Layout, rep *Reporter, digits string, done func(wire.MachineSetupStepID) bool, projectsFromPool bool) error {
	var outMu sync.Mutex
	say := func(format string, a ...any) {
		outMu.Lock()
		defer outMu.Unlock()
		fmt.Fprintf(d.Out, format+"\n", a...)
	}
	failed := func(step wire.MachineSetupStepID, err error) error {
		rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		say("%s: %v", step, err)
		return fmt.Errorf("%s: %w", step, err)
	}
	if !done(wire.MachineSetupStepIDCompare) {
		if digits != "" {
			rep.Compared("This machine shows "+digits, digits)
		} else {
			rep.Compared("Joined with the code the control plane made for this machine", "")
		}
	}
	if o.ControlOnly {
		for _, step := range []wire.MachineSetupStepID{wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDProjects} {
			rep.Say(step, wire.MachineSetupStateDone, controlOnlyStep, "")
		}
		say("%s", controlOnlyStep)
		return nil
	}
	if !done(wire.MachineSetupStepIDRoot) {
		if err := rootSetup(ctx, d, l, rep); err != nil {
			say("%s: %v", wire.MachineSetupStepIDRoot, err)
			return fmt.Errorf("%s: %w", wire.MachineSetupStepIDRoot, err)
		}
	}
	pool, first := runtimesAndProjects(ctx, o, d, l.Logs, rep, say, failed, done, projectsFromPool)
	if first != nil || !o.Smoke || pool || o.NoRuntimes {
		return first
	}
	if !done(wire.MachineSetupStepIDSignIn) {
		if err := SignIn(ctx, o, d, rep, say); err != nil {
			return err
		}
	}
	if done(wire.MachineSetupStepIDSmoke) {
		return nil
	}
	return Smoke(ctx, o, d, rep, say)
}

// runtimesAndProjects runs the two independent parts of set-up together.
func runtimesAndProjects(ctx context.Context, o *Options, d *Deps, logs string, rep *Reporter, say func(string, ...any),
	failed func(wire.MachineSetupStepID, error) error, done func(wire.MachineSetupStepID) bool, projectsFromPool bool) (bool, error) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	pool := false
	keep := func(err error) {
		mu.Lock()
		if first == nil {
			first = err
		}
		mu.Unlock()
	}
	mine := *o // Step 6 adds folders while step 5 reads the options.
	wg.Add(2)
	go func() {
		defer wg.Done()
		if done(wire.MachineSetupStepIDRuntimes) {
			return
		}
		if o.NoRuntimes {
			rep.Say(wire.MachineSetupStepIDRuntimes, wire.MachineSetupStateDone, noRuntimesStep, "")
			say("%s", noRuntimesStep)
			return
		}
		if err := installRuntimes(ctx, o, d, rep, say); err != nil {
			keep(failed(wire.MachineSetupStepIDRuntimes, err))
		}
	}()
	go func() {
		defer wg.Done()
		if done(wire.MachineSetupStepIDProjects) {
			pool = projectsFromPool
			return
		}
		var err error
		if pool, err = prepareProjects(ctx, &mine, d, logs, rep, say); err != nil {
			keep(failed(wire.MachineSetupStepIDProjects, err))
		}
	}()
	wg.Wait()
	o.Projects = mine.Projects
	return pool, first
}

// controlOnlyStep is what steps 5 and 6 say on a control-only machine.
const controlOnlyStep = "None: this machine runs the control plane and no agents"

// noRuntimesStep is what step 5 says on a machine whose environment runs no sessions.
const noRuntimesStep = "None: sessions do not run in this machine's environment"

// Continue runs the set-up from step from (root, projects, sign-in or smoke) to the end, inside the
// host: on a machine that a person claimed from a warm pool (#6896), or after Try Again on a
// failed Root set-up (#7159). root is the host's root.
func Continue(ctx context.Context, opts *Options, deps *Deps, root string, from wire.MachineSetupStepID) (err error) {
	o, d := *opts, *deps // Continue fills in both for itself.
	lock, err := lockInstaller(root)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	defer func() {
		if errors.Is(err, errSignInYielded) {
			err = nil
		}
	}()
	d.defaults()
	if state, err := readSetupState(root); err == nil && state.Installer != nil && state.Installer.NoRuntimes {
		o.NoRuntimes = true
	}
	if o.NoRuntimes && (from == wire.MachineSetupStepIDSignIn || from == wire.MachineSetupStepIDSmoke) {
		// No runtime to sign in to, nor a session to check with.
		return nil
	}
	rep := moreReports(ctx, root)
	say := func(string, ...any) {}
	switch from {
	case wire.MachineSetupStepIDRoot:
		// Try Again on a failed Root set-up (#7159): root.sh's result read again, then 5 and 6
		// and the rest.
		if d.Running == nil {
			// Inside the host: it is running.
			d.Running = func(string) bool { return true }
		}
		if err := rootSetup(ctx, &d, Layout{Root: root}, rep); err != nil {
			return err
		}
		failed := func(step wire.MachineSetupStepID, err error) error {
			rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
			return fmt.Errorf("%s: %w", step, err)
		}
		if _, err := runtimesAndProjects(ctx, &o, &d, filepath.Join(root, "logs"), rep, say, failed, func(wire.MachineSetupStepID) bool { return false }, false); err != nil {
			return err
		}
		if !o.Smoke || o.NoRuntimes {
			return nil
		}
		if err := SignIn(ctx, &o, &d, rep, say); err != nil {
			return err
		}
		return Smoke(ctx, &o, &d, rep, say)
	case wire.MachineSetupStepIDProjects:
		if _, err := prepareProjects(ctx, &o, &d, filepath.Join(root, "logs"), rep, say); err != nil {
			rep.Say(wire.MachineSetupStepIDProjects, wire.MachineSetupStateFailed, "", err.Error())
			return err
		}
		if o.NoRuntimes {
			return nil
		}
		fallthrough
	case wire.MachineSetupStepIDSignIn:
		if err := SignIn(ctx, &o, &d, rep, say); err != nil {
			return err
		}
		fallthrough
	case wire.MachineSetupStepIDSmoke:
		return Smoke(ctx, &o, &d, rep, say)
	case wire.MachineSetupStepIDCreate, wire.MachineSetupStepIDJoin, wire.MachineSetupStepIDInstall,
		wire.MachineSetupStepIDCompare, wire.MachineSetupStepIDRuntimes, wire.MachineSetupStepIDUser:
		// Set-up does not go on from these.
	}
	return fmt.Errorf("set-up does not go on from step %s", from)
}

// installAgents is step 3. The host is this program's own copy, placed in ~/.agents-server/bin
// at its checksum, and started with the code, unless it is running and has joined already.
func installAgents(ctx context.Context, o *Options, d *Deps, l Layout, rep *Reporter) (string, error) {
	if l.joined() && d.Running(l.Root) {
		return "Agents is installed and running here already", nil
	}
	code, err := controllink.ParseCode(o.Join)
	if err != nil && !l.joined() {
		return "", fmt.Errorf("that is not a host code: %v", err)
	}
	if err := os.MkdirAll(l.Bin, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		return "", err
	}
	sum, err := placeBinary(o.Executable, l)
	if err != nil {
		return "", fmt.Errorf("could not put the host in place: %w", err)
	}
	if !l.joined() {
		if o.ControlOnly {
			// Before the code: the host enrols with the control role alone (#7314).
			if err := controllink.MarkControlOnly(l.Root); err != nil {
				return "", err
			}
		}
		// The host enrols with this code when it starts; a code it was refused is replaced.
		_ = os.Remove(filepath.Join(l.Root, "control-join-ask"))
		// store-bounds: not a store: a one-time hand-off of the join code to the host, which reads it when it starts
		if err := os.WriteFile(filepath.Join(l.Root, "control-join-code"), []byte(strings.TrimSpace(o.Join)), 0o600); err != nil {
			return "", err
		}
	}
	how := "already running"
	if !d.Running(l.Root) {
		rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Starting the host", "")
		if how, err = d.StartHost(filepath.Join(l.Bin, "current"), l.Root, o.Name); err != nil {
			return "", fmt.Errorf("the host did not start: %w", err)
		}
	}
	rep.Say(wire.MachineSetupStepIDInstall, wire.MachineSetupStateRunning, "Waiting for the host to join the control plane", "")
	deadline := time.Now().Add(d.JoinWait)
	for !l.joined() {
		if expired, err := os.ReadFile(filepath.Join(l.Root, controllink.JoinExpiryFile)); err == nil && code != nil && string(expired) == code.ID() {
			return "", errors.New("the join code expired before this machine could join. Get a new code and run its install command here")
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("the host started but has not joined yet; its log is %s", filepath.Join(l.Root, "daemon.log"))
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(d.Poll):
		}
	}
	return fmt.Sprintf("Host %s, %s, joined the control plane", sum[:8], how), nil
}

// placeBinary copies the program to bin/agentsd-<sha256> and points bin/current at it, unless
// current is that copy already. It returns the checksum.
func placeBinary(exe string, l Layout) (string, error) {
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	target := "agentsd-" + sum
	if cur, err := os.Readlink(filepath.Join(l.Bin, "current")); err == nil && cur == target {
		if _, err := os.Stat(filepath.Join(l.Bin, target)); err == nil {
			return sum, nil
		}
	}
	tmp := filepath.Join(l.Bin, target+".tmp")
	// store-bounds: not a store: an install of the host's program
	if err := execfile.Write(tmp, data, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Join(l.Bin, target)); err != nil {
		return "", err
	}
	link := filepath.Join(l.Bin, "current.tmp")
	_ = os.Remove(link)
	if err := os.Symlink(target, link); err != nil {
		return "", err
	}
	return sum, os.Rename(link, filepath.Join(l.Bin, "current"))
}

// runtimeIDs is the list step 5 installs and step 7 signs in. A named list is kept. With
// none, the control plane's machine/setupWork list is used, including an empty list. Claude
// and Codex are the list when that call fails or the field is absent (#8247). A problem in
// that answer is an error: the machine must not install the default when a Mac of the
// person is online but did not answer with its runtimes (#9560).
func runtimeIDs(o *Options, d *Deps) ([]string, error) {
	if len(o.Runtimes) > 0 {
		out := make([]string, len(o.Runtimes))
		copy(out, o.Runtimes)
		return out, nil
	}
	if d.Call != nil {
		raw, err := d.Call(wire.CallSetupPullWork.Name, wire.Empty{})
		if err == nil {
			var work wire.MachineSetupWork
			if json.Unmarshal(raw, &work) == nil {
				if work.RuntimesProblem != nil && *work.RuntimesProblem != "" {
					return nil, errors.New(*work.RuntimesProblem)
				}
				if work.Runtimes != nil {
					out := make([]string, len(work.Runtimes))
					copy(out, work.Runtimes)
					return out, nil
				}
			}
		}
	}
	out := make([]string, len(DefaultRuntimes))
	copy(out, DefaultRuntimes)
	return out, nil
}

// installRuntimes is step 5: each runtime through the host's own runtimes/install, which
// installs from the pinned toolsets, all at once, until each says it is available.
func installRuntimes(ctx context.Context, o *Options, d *Deps, rep *Reporter, say func(string, ...any)) error {
	ids, err := runtimeIDs(o, d)
	if err != nil {
		return err
	}
	step := wire.MachineSetupStepIDRuntimes
	if len(ids) == 0 {
		rep.Say(step, wire.MachineSetupStateDone, "No runtimes to install", "")
		say("Install runtimes: none")
		return nil
	}
	rep.Say(step, wire.MachineSetupStateRunning, "Installing "+strings.Join(ids, ", "), "")
	versions := map[string]string{}
	var mu sync.Mutex
	progress := map[string]string{}
	type retryNotice struct {
		at     time.Time
		detail string
	}
	retries := map[string]retryNotice{}
	line := func() string {
		var parts []string
		for _, id := range ids {
			if v, ok := versions[id]; ok {
				parts = append(parts, id+" "+v)
			} else if p := progress[id]; p != "" {
				parts = append(parts, id+": "+p)
			} else {
				parts = append(parts, id)
			}
		}
		return strings.Join(parts, " · ")
	}
	reportProgress := func() {
		var next retryNotice
		for _, id := range ids {
			if retry, ok := retries[id]; ok && (next.at.IsZero() || retry.at.Before(next.at)) {
				next = retry
			}
		}
		if !next.at.IsZero() {
			rep.retry(step, next.at, next.detail)
		} else {
			rep.Say(step, wire.MachineSetupStateRunning, line(), "")
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			version, err := installRuntimeWithRetry(ctx, d, id, rep.retryWake(step), func(p string) {
				mu.Lock()
				defer mu.Unlock()
				delete(retries, id)
				progress[id] = p
				reportProgress()
			}, func(next time.Time, detail string) {
				mu.Lock()
				defer mu.Unlock()
				retries[id] = retryNotice{next, detail}
				reportProgress()
				say("Install runtimes (%s): %s", id, detail)
			})
			mu.Lock()
			defer mu.Unlock()
			delete(retries, id)
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", id, err)
				return
			}
			versions[id] = version
			reportProgress()
		}()
	}
	wg.Wait()
	var problems, installed []string
	for i, err := range errs {
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			installed = append(installed, ids[i]+" "+versions[ids[i]])
		}
	}
	if len(installed) == 0 {
		// No runtime to run a session with: the set-up stops here (#8307).
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	detail := runtimesDetail(line(), installed, problems, otherRuntimes(d, ids))
	rep.ranRuntimes(detail, len(problems) > 0)
	say("Install runtimes: %s", detail)
	return nil
}

// runtimesDetail is step 5's done line: the installed runtimes, or a warning that names the
// ones that did not install (#8307), then every other runtime the host knows (#8553).
func runtimesDetail(line string, installed, problems, others []string) string {
	if len(problems) > 0 {
		// Some runtimes are ready: the set-up goes on with them, with a warning that names the
		// others and why (#8307).
		line = runtimesWarning(installed, problems)
		if len(others) > 0 {
			return line + ". Others: " + strings.Join(others, " · ")
		}
		return line
	}
	if len(others) > 0 {
		return line + " · " + strings.Join(others, " · ")
	}
	return line
}

// otherRuntimes names each runtime the host knows that step 5 did not install, with its
// version, or "not installed" (#8553): the machine page shows every runtime, not only the
// ones set-up installs. It is empty when the host does not answer.
func otherRuntimes(d *Deps, installed []string) []string {
	if d.Call == nil {
		return nil
	}
	raw, err := d.Call(wire.CallRuntimesList.Name, wire.Empty{})
	if err != nil {
		return nil
	}
	var all []wire.RuntimeStatus
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	var out []string
	for i := range all {
		r := &all[i]
		if r.Runtime.ID == "" || slices.Contains(installed, r.Runtime.ID) {
			continue
		}
		a := r.Availability
		switch {
		case r.Version != nil && *r.Version != "":
			out = append(out, r.Runtime.ID+" "+*r.Version)
		case a.Available != nil || a.NeedsSignIn != nil || a.Failed != nil:
			out = append(out, r.Runtime.ID+" installed")
		default:
			out = append(out, r.Runtime.ID+" not installed")
		}
	}
	return out
}

// runtimesWarning is the runtimes step's detail when some runtimes installed and some did not.
func runtimesWarning(installed, problems []string) string {
	return fmt.Sprintf("This machine runs fewer runtimes. Not installed: %s. Installed: %s",
		strings.Join(problems, "; "), strings.Join(installed, " · "))
}

// installRuntimeWithRetry asks for only the runtime that failed.
func installRuntimeWithRetry(ctx context.Context, d *Deps, id string, wake func(time.Time) bool, progress func(string), report func(time.Time, string)) (string, error) {
	retry := setupRetry{wake: wake}
	for {
		attemptCtx, cancel := retry.attemptContext(ctx)
		version, err := installRuntime(attemptCtx, d, id, progress)
		cancel()
		if err == nil {
			return version, nil
		}
		if err := retry.wait(ctx, err, d.retryDelay, report); err != nil {
			return "", err
		}
		progress("Installing again")
	}
}

// installRuntime asks the host to install one runtime and waits until it says it is
// available, or why not. It returns the version, "" when the runtime does not say.
func installRuntime(ctx context.Context, d *Deps, id string, progress func(string)) (string, error) {
	status := func(method string, params any) (wire.RuntimeStatus, error) {
		raw, err := d.Call(method, params)
		if err != nil {
			return wire.RuntimeStatus{}, err
		}
		var s wire.RuntimeStatus
		err = json.Unmarshal(raw, &s)
		return s, err
	}
	s, err := status(wire.CallRuntimesInstall.Name, wire.RuntimeRequest{RuntimeID: id})
	if err != nil {
		return "", err
	}
	deadline := time.Now().Add(d.RuntimeWait)
	for {
		a := s.Availability
		switch {
		case a.Available != nil || a.NeedsSignIn != nil:
			// Installed; signing in is step 7.
			if s.Version != nil {
				return *s.Version, nil
			}
			return "installed", nil
		case a.InstallFailed != nil:
			return "", fmt.Errorf("%s", a.InstallFailed.Reason)
		case a.Failed != nil:
			return "", errors.New("it did not start after it was installed")
		case a.Installing != nil && a.Installing.Progress != nil:
			progress(*a.Installing.Progress)
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("it was not installed in %s", d.RuntimeWait)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(d.Poll):
		}
		raw, err := d.Call(wire.CallRuntimesList.Name, wire.Empty{})
		if err != nil {
			return "", err
		}
		var all []wire.RuntimeStatus
		if err := json.Unmarshal(raw, &all); err != nil {
			return "", err
		}
		for i := range all {
			if all[i].Runtime.ID == id {
				s = all[i]
			}
		}
	}
}

// prepareProjects pulls the repositories before running their local setup scripts.
func prepareProjects(ctx context.Context, o *Options, d *Deps, logs string, rep *Reporter, say func(string, ...any)) (bool, error) {
	step := wire.MachineSetupStepIDProjects
	work, err := waitForPullWork(ctx, d)
	pool := work.Pool && !work.Claimed
	if err != nil {
		return pool, err
	}
	folders, problems := pullProjects(ctx, o, d, rep, &work)
	o.Projects = append(o.Projects, folders...)
	if len(o.Projects) == 0 && len(problems) == 0 {
		rep.projectsDone("No projects to prepare", pool)
		say("Pull projects: none")
		return pool, nil
	}
	rep.Say(step, wire.MachineSetupStateRunning, fmt.Sprintf("0 of %d projects", len(o.Projects)), "")
	ran := 0
	for i, project := range o.Projects {
		name := filepath.Base(project)
		if info, err := os.Stat(project); err != nil || !info.IsDir() {
			problems = append(problems, name+": the folder is not on this machine")
			continue
		}
		output, closeLog := OpenScriptLog(logs, project)
		had, err := RunScript(ctx, project, o.Name, o.FromPool, d.ScriptTimeout, output, func(line string) {
			rep.Say(step, wire.MachineSetupStateRunning, fmt.Sprintf("%s (%d of %d): %s", name, i+1, len(o.Projects), line), "")
		})
		closeLog()
		switch {
		case err != nil:
			problems = append(problems, name+": "+err.Error())
		case had:
			ran++
		}
	}
	if len(problems) > 0 {
		return pool, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	text := fmt.Sprintf("%d projects ready", len(o.Projects))
	if len(o.Projects) == 1 {
		text = filepath.Base(o.Projects[0]) + " ready"
	}
	if ran > 0 {
		text += fmt.Sprintf(", %d set-up scripts ran", ran)
	}
	rep.projectsDone(text, pool)
	say("Pull projects: %s", text)
	return pool, nil
}
