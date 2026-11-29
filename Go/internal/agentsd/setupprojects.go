package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A pool machine gets the pool's projects itself (#6890): it asks the control plane which
// folders, and which of the person's machines have them, and pulls each at its last commit
// with the steps of bring_back (bringthere.go). The control plane cannot pull or push one: a
// machine that holds its person's lock takes folders/sendPack only as another machine of the
// lock signed it (lockcheck.go), and this one is in the lock.
//
// When a person claims it, this host runs steps 6 to 8 of its set-up (#6896), as the control
// plane says in machine/setupWork.

const (
	// setupProjectsPatience is how long a get waits for a machine that has the folder. It is
	// less than the control plane's limit for a pool machine's set-up (poolJoinGiveUp, 30
	// min), so the step fails with the reason.
	setupProjectsPatience = 20 * time.Minute
	// setupProjectsEvery is how often it looks again for that machine.
	setupProjectsEvery = 5 * time.Second
	// setupWorkEvery is how often a pool machine asks if it was claimed, until it is ready.
	setupWorkEvery = 5 * time.Second
	// setupUserEvery is how soon the projects step asks again while it waits for Your set-up
	// (#7416): soon, as a machine with no setup.sh waits only for the sender's answer. Each ask
	// after waits twice as long, up to setupUserMost (#7546): a setup.sh runs for up to 10 minutes.
	setupUserEvery = time.Second
	setupUserMost  = 15 * time.Second
)

// setupUserFailedEvery is how often the projects step asks again while Your set-up has failed
// (#7546), when it does not run again here: a run here wakes it at once. A test sets it shorter.
var setupUserFailedEvery = 10 * time.Minute

// setupInstallerGone is how long no installer has asked setup/projects before the host takes a
// made machine's steps 6 to 8 as its own (#7559): the installer asks once a second while it waits
// for Your set-up, and a host that starts waits as long for an installer that still runs.
const setupInstallerGone = time.Minute

// setupUserSettle is how long after setup.sh began or ended here the projects step still asks
// as it does while Your set-up runs: the control plane can say the last run's end until this
// host's report of the new one reaches it.
const setupUserSettle = time.Minute

type machineSetupBook struct {
	poolGetMu sync.Mutex
	// setupGet is the get under way, or ended and not yet said; nil for none.
	setupGet *wire.MachineSetupProjects
	// setupRuns says this host runs steps of its own set-up now.
	setupRuns atomic.Bool
	// poolHome is the folder the projects go in; "" is the home folder. A test sets it.
	poolHome string
	// projectsAskedAt is when the installer last asked setup/projects, or this host began to
	// forward its set-up's reports (#7559), in Unix nanoseconds.
	projectsAskedAt atomic.Int64
	// installerPatience is setupInstallerGone; a test sets it shorter.
	installerPatience time.Duration
}

// installerGone says no installer waits for this machine's projects (#7559): none asked
// setup/projects for setupInstallerGone, as after a reboot while Your set-up had failed.
func (d *Daemon) installerGone() bool {
	patience := d.installerPatience
	if patience == 0 {
		patience = setupInstallerGone
	}
	return time.Since(time.Unix(0, d.projectsAskedAt.Load())) >= patience
}

func (d *Daemon) poolFolder(name string) (string, error) {
	home := d.poolHome
	if home == "" {
		home = "~"
	}
	return receiveFolder(home + "/" + name)
}

// setupProjects is setup/projects: it starts a get when none is under way, and says how it
// stands. An end is said once; the next call begins again.
func (d *Daemon) setupProjects() wire.MachineSetupProjects {
	d.projectsAskedAt.Store(time.Now().UnixNano())
	d.poolGetMu.Lock()
	defer d.poolGetMu.Unlock()
	if d.setupGet == nil {
		get := &wire.MachineSetupProjects{Folders: []string{}}
		d.setupGet = get
		d.goJob("set-up projects", func() {
			done := d.getSetupProjects(d.hostCtx(), setupProjectsPatience, setupProjectsEvery, func(detail string) {
				d.poolGetMu.Lock()
				defer d.poolGetMu.Unlock()
				get.Pool, get.Detail = true, &detail
			})
			d.poolGetMu.Lock()
			defer d.poolGetMu.Unlock()
			done.Finished = true
			*get = done
		})
	}
	out := *d.setupGet
	if out.Finished {
		d.setupGet = nil
	}
	return out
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
	return work, json.Unmarshal(raw, &work)
}

// noSetupWork says err is from a control plane that has no machine/setupWork.
func noSetupWork(err error) bool {
	var refused *controllink.AskError
	return errors.As(err, &refused) && refused.Code == CodeMethodNotFound
}

// getSetupProjects gets every project of the machine's pool. A project that cannot be got
// does not stop the others.
func (d *Daemon) getSetupProjects(ctx context.Context, patience, every time.Duration, say func(string)) wire.MachineSetupProjects {
	out := wire.MachineSetupProjects{Folders: []string{}}
	problem := func(words string) wire.MachineSetupProjects {
		out.Problem = &words
		return out
	}
	// Your set-up first, so that a project's script can use what it installed (#7416): the
	// control plane says to wait while setup.sh is on its way or runs. The step begins after.
	work, err := d.waitForUserSetup(ctx, every)
	if err == nil && ctx.Err() != nil {
		return problem("The set-up stopped while it waited for Your set-up.")
	}
	say("Looking for projects")
	deadline := time.Now().Add(patience)
	pause := func() bool {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(every):
			return true
		}
	}
	for err != nil && !noSetupWork(err) && pause() {
		work, err = d.askSetupWork(ctx)
	}
	switch {
	case noSetupWork(err):
		return out
	case err != nil:
		return problem("The control plane did not say which projects to get: " + err.Error())
	}
	out.Pool = work.Pool
	var problems, notes []string
	for i := range work.Projects {
		name := filepath.Base(work.Projects[i].Path)
		folder, err := d.poolFolder(name)
		if err != nil {
			_, why := errMessage(err)
			problems = append(problems, name+": "+why)
			continue
		}
		say("Getting " + name)
		err = d.getOrWait(ctx, &work, i, folder, say, pause)
		why := ""
		if err != nil {
			_, why = errMessage(err)
		}
		switch {
		case err == nil:
			out.Folders = append(out.Folders, folder)
		case work.Claimed && isDir(filepath.Join(folder, ".git")):
			// The pool's own copy is here: a claim does not wait for a newer one.
			out.Folders = append(out.Folders, folder)
			notes = append(notes, name+" is as the pool got it ("+why+")")
		default:
			problems = append(problems, name+": "+why)
		}
	}
	if len(notes) > 0 {
		detail := strings.Join(notes, "; ")
		out.Detail = &detail
	}
	if len(problems) > 0 {
		return problem(strings.Join(problems, "\n"))
	}
	return out
}

// waitForUserSetup asks machine/setupWork until it says neither waitUser nor userFailed, or ctx
// ends. While Your set-up is on its way or runs, it asks again less often each time, from 1 s
// to 15 s (#7546). While it has failed, the projects do not start (gate 1 of #7151, section 1):
// the host asks again only when setup.sh begins or ends here (Run Again, Send Set-up), or after
// setupUserFailedEvery.
func (d *Daemon) waitForUserSetup(ctx context.Context, every time.Duration) (wire.MachineSetupWork, error) {
	first := min(every, setupUserEvery)
	most := setupUserMost
	if every < setupUserEvery {
		most = every
	}
	pause := first
	var changed time.Time
	for {
		again := d.userSetupChanges()
		work, err := d.askSetupWork(ctx)
		if err != nil || ctx.Err() != nil {
			return work, err
		}
		failed := work.UserFailed != nil && *work.UserFailed
		var wake <-chan time.Time
		switch {
		case failed && !d.userSetupRunning() && time.Since(changed) >= setupUserSettle:
			wake, pause = time.After(setupUserFailedEvery), first
		case failed || work.WaitUser != nil && *work.WaitUser:
			wake, pause = time.After(pause), min(2*pause, most)
		default:
			return work, nil
		}
		select {
		case <-ctx.Done():
			return work, nil
		case <-again:
			changed, pause = time.Now(), first
		case <-wake:
		}
	}
}

// getOrWait gets work's project i into folder. It waits for a source, but not on a claim that
// has the pool's copy.
func (d *Daemon) getOrWait(ctx context.Context, work *wire.MachineSetupWork, i int, folder string, say func(string), pause func() bool) error {
	for {
		wait, err := d.getSetupProject(work.Projects[i], folder, work.Claimed, say)
		if err == nil || !wait || work.Claimed && isDir(filepath.Join(folder, ".git")) || !pause() {
			return err
		}
		_, why := errMessage(err)
		say("Waiting for " + filepath.Base(folder) + ": " + why)
		// Which machines are online changes while this waits.
		if again, err := d.askSetupWork(ctx); err == nil && len(again.Projects) == len(work.Projects) {
			*work = again
		}
	}
}

// getSetupProject gets one project into folder from the first of its sources that gives it.
// wait says that the error can go away without a change: a source is offline, or this
// machine is not in its lock yet.
func (d *Daemon) getSetupProject(p wire.MachineSetupProject, folder string, claimed bool, say func(string)) (wait bool, err error) {
	if len(p.Sources) == 0 {
		return false, Invalid("no machine of yours has %s in a project", p.Path)
	}
	for _, s := range p.Sources {
		if !s.Online {
			if err == nil {
				wait, err = true, Invalid("%s is offline", s.Name)
			}
			continue
		}
		got := d.getFolderFrom(string(s.Machine), p, folder, claimed, say)
		if got == nil {
			return false, nil
		}
		code, msg := errMessage(got)
		wait = wait || code == wire.FailureHostOffline || code == wire.FailureNotInLock
		err = Invalid("%s: %s", s.Name, msg)
	}
	return wait, err
}

// getFolderFrom brings the branch that p's folder on machine is on into folder here, at its
// last commit: never with uncommitted changes. With keepChanges it leaves a folder that has
// changes as it is, also those a Send to ‹machine›… put there: they are newer.
func (d *Daemon) getFolderFrom(machine string, p wire.MachineSetupProject, folder string, keepChanges bool, say func(string)) error {
	state, err := d.receiveState(wire.ReceiveStateRequest{Folder: folder})
	if err != nil {
		return err
	}
	if state.Repository && keepChanges {
		if changed, _, err := changes(folder); err != nil || changed {
			return err
		}
	}
	receive, err := d.packedThere(machine, p.Path, folder, state, say)
	if err != nil {
		return err
	}
	if _, err := d.receiveInto(receive, keepChanges); err != nil {
		if errors.Is(err, errFolderChanged) {
			return nil
		}
		return err
	}
	// The project id that the source joined, when the last commit does not name it: else the
	// machine is not in that project's picker.
	if p.Project != nil && *p.Project != "" && projectOfFolder(folder) != *p.Project {
		if _, err := d.addFolderOf(store.FolderURL(folder), false, *p.Project); err != nil {
			return err
		}
		if now, err := worktreeFingerprint(folder); err == nil {
			// store-bounds: not a store: a one-line mark in the repository's git folder, written again each time.
			if err := os.WriteFile(sentMark(folder), []byte(now+"\n"), 0o600); err != nil {
				log.Printf("set-up: could not mark %s as sent: %v", folder, err)
			}
		}
	}
	return nil
}

// packedThere has machine pack the branch that its folder at path is on, less what folder, as
// state says it is, has or gets from its origin (#7119), reads it here, and is the receive
// that puts it in folder. say, when not nil, hears how the origin's part goes.
func (d *Daemon) packedThere(machine, path, folder string, state wire.ReceiveState, say func(string)) (receive wire.ReceiveRequest, err error) {
	there := store.PathURL(path)
	var sent wire.MachineFolderSent
	if err := d.askSend(personSending, wire.MachineFolderSend{Host: machine, Facts: &wire.SendFactsRequest{Folder: there}}, &sent); err != nil {
		return receive, err
	}
	if sent.Facts == nil {
		return receive, Invalid("the control plane's answer could not be read")
	}
	branch := ""
	if sent.Facts.Current != nil {
		branch = *sent.Facts.Current
	} else if len(sent.Facts.Branches) > 0 {
		branch = sent.Facts.Branches[0]
	}
	if branch == "" {
		return receive, Invalid("%s has no commit", path)
	}
	origin, heads := sent.Facts.Origin, state.Heads
	var seed *wire.UUID
	if origin != nil && !state.OwnChanges {
		// An older source says its origin as it is.
		clean := withoutCredential(*origin)
		origin = &clean
		var got []string
		if got, seed = d.seedHere(folder, clean, say); seed != nil {
			heads = append(slices.Clone(heads), got...)
			defer func() {
				if err != nil {
					d.dropSeed(*seed)
				}
			}()
		}
	}
	pack := wire.SendPackRequest{Folder: there, Branches: []string{branch}, LeavingOut: heads}
	sent = wire.MachineFolderSent{}
	if err := d.askSend(personSending, wire.MachineFolderSend{Host: machine, Pack: &pack}, &sent); err != nil {
		return receive, err
	}
	if sent.Pack == nil {
		return receive, Invalid("the control plane's answer could not be read")
	}
	receive = wire.ReceiveRequest{Folder: folder, Branches: sent.Pack.Commits, Checkout: branch, Origin: origin, Seed: seed}
	if sent.Pack.Bundle != nil {
		id := store.NewUUID()
		if err := d.readThere(personSending, machine, *sent.Pack.Bundle, id, nil); err != nil {
			d.dropUpload(id)
			return receive, err
		}
		receive.Bundle = &id
	}
	return receive, nil
}

// seedHere is seedThere for a folder of this machine that it gets itself.
func (d *Daemon) seedHere(folder, origin string, say func(string)) ([]string, *wire.UUID) {
	remote, ok := seedOrigin(origin)
	if !ok {
		return nil, nil
	}
	var said func(done int64)
	if say != nil {
		said = func(done int64) {
			say(fmt.Sprintf("Getting %s from its origin: %d MB", filepath.Base(folder), done/1_000_000))
		}
	}
	return d.waitSeed(wire.ReceiveSeedRequest{Seed: store.NewUUID(), Folder: folder, Origin: remote.url}, said, d.receiveSeed)
}

// continueSetup asks what the machine's set-up has left, and runs it. It says false when
// nothing is left to ask for: no pool made the machine and nothing waits, or it is ready.
func (d *Daemon) continueSetup(ctx context.Context) bool {
	work, err := d.askSetupWork(ctx)
	if err != nil {
		return !noSetupWork(err)
	}
	if work.Retry != nil {
		d.retrySetupStep(work)
		return true
	}
	made := !work.Pool && work.From != nil
	if made && !d.installerGone() {
		// Its installer may still wait for the projects: it gets them, or it is gone soon.
		return true
	}
	if !made && (!work.Pool || work.Done) {
		return !work.Done
	}
	if !made && !work.Claimed || work.From == nil || d.setupRuns.Swap(true) {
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
		o := d.setupOptions(home, work)
		deps := hostsetup.Deps{Call: d.callOwn}
		if err := hostsetup.Continue(d.hostCtx(), o, deps, d.Store.Loc.Root, from); err != nil {
			log.Printf("set-up: from %s: %v", from, err)
		}
	})
	return true
}

// retrySetupStep runs the step supplied by the control plane. Your set-up can run
// while the installer waits for it, so it has its own lock.
func (d *Daemon) retrySetupStep(work wire.MachineSetupWork) {
	step := *work.Retry
	if step == wire.MachineSetupStepIDUser {
		if err := d.runUserSetupAgain(); err != nil && !errors.Is(err, errSetupRuns) {
			rep := hostsetup.MoreReports(d.hostCtx(), d.Store.Loc.Root)
			rep.Say(step, wire.MachineSetupStateRunning, "Trying setup.sh again", "")
			rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		}
		return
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
		o.Smoke = !work.Pool || work.Claimed
		deps := hostsetup.Deps{Call: d.callOwn, RootFolder: rootSetupFolder}
		if err := hostsetup.RetryStep(d.hostCtx(), o, deps, d.Store.Loc.Root, step); err != nil {
			log.Printf("set-up: retry %s: %v", step, err)
		}
	})
}

func (d *Daemon) setupOptions(home string, work wire.MachineSetupWork) hostsetup.Options {
	o := hostsetup.Options{Name: d.ownName(), Home: home, FromPool: work.Claimed}
	for _, p := range work.Projects {
		if folder, err := d.poolFolder(filepath.Base(p.Path)); err == nil && isDir(folder) {
			o.Projects = append(o.Projects, folder)
		}
	}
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

func (d *Daemon) registerSetupProjects() {
	On(d, wire.CallSetupProjects, func(context.Context, *Client, wire.Empty) (wire.MachineSetupProjects, error) {
		return d.setupProjects(), nil
	})
}
